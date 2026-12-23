// three.js globe for workspace connectivity. Loaded lazily (dynamic import)
// so three.js only ships to users who open the Globe view.
//
// Usability rules this follows:
//  - renders on demand; the frame loop only runs while something is moving
//    and pauses when the tab or element is hidden
//  - no auto-rotate or packet motion under prefers-reduced-motion
//  - device pixel ratio capped at 2
//  - ambient-only motion (auto-rotate, packets) is capped at ~30fps;
//    direct interaction renders at full rate
//  - HTML label positions are only pushed when the camera has moved
//  - marker/packet geometries are shared, and a data refresh that doesn't
//    change topology or status swaps data in place instead of rebuilding
//  - every GPU resource is disposed in dispose()

import * as THREE from 'three'
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js'
import { geoEquirectangular, geoGraticule10, geoPath } from 'd3'
import { feature } from 'topojson-client'
import type { Topology, GeometryCollection } from 'topojson-specification'
import { severityOf, statusColor, type LinkStatus } from '@/utils/status'
import type { GlobeLink, GlobeNode } from './globeModel'

export type GlobePick =
  | { kind: 'node'; node: GlobeNode }
  | { kind: 'link'; link: GlobeLink }

export interface GlobeSceneEvents {
  onHover?: (pick: GlobePick | null, clientX: number, clientY: number) => void
  onSelect?: (pick: GlobePick | null) => void
  /** Called every rendered frame with screen positions for HTML labels */
  onLabels?: (labels: { id: number; x: number; y: number; visible: boolean }[]) => void
}

const R = 1
const MARKER_ALT = 0.006
/** Minimum ms between frames when only ambient motion is running (~30fps) */
const AMBIENT_FRAME_MS = 33

export function latLonToVec(lat: number, lon: number, radius = R): THREE.Vector3 {
  const phi = THREE.MathUtils.degToRad(90 - lat)
  const theta = THREE.MathUtils.degToRad(lon + 180)
  return new THREE.Vector3(
    -radius * Math.sin(phi) * Math.cos(theta),
    radius * Math.cos(phi),
    radius * Math.sin(phi) * Math.sin(theta),
  )
}

function cssVar(name: string, fallback: string): string {
  const v = getComputedStyle(document.documentElement).getPropertyValue(name).trim()
  return v || fallback
}

/** Great-circle arc lifted off the surface, higher for longer hops */
function arcCurve(a: THREE.Vector3, b: THREE.Vector3): THREE.CubicBezierCurve3 {
  const angle = a.angleTo(b)
  const lift = R + 0.06 + angle * 0.22
  const mid1 = a.clone().lerp(b, 0.25).normalize().multiplyScalar(lift)
  const mid2 = a.clone().lerp(b, 0.75).normalize().multiplyScalar(lift)
  return new THREE.CubicBezierCurve3(a, mid1, mid2, b)
}

interface ArcObj {
  link: GlobeLink
  curve: THREE.CubicBezierCurve3
  /** Packet speed in curve-parameter units per second (precomputed) */
  speed: number
  tube: THREE.Mesh<THREE.TubeGeometry, THREE.MeshBasicMaterial>
  hit: THREE.Mesh<THREE.TubeGeometry, THREE.MeshBasicMaterial>
  packets: { mesh: THREE.Mesh; forward: boolean; offset: number }[]
}

interface NodeObj {
  node: GlobeNode
  pos: THREE.Vector3
  dot: THREE.Mesh<THREE.SphereGeometry, THREE.MeshBasicMaterial>
  ring: THREE.Mesh<THREE.RingGeometry, THREE.MeshBasicMaterial>
}

export class GlobeScene {
  private renderer: THREE.WebGLRenderer
  private scene = new THREE.Scene()
  private camera: THREE.PerspectiveCamera
  private controls: OrbitControls
  private raycaster = new THREE.Raycaster()
  private pointer = new THREE.Vector2()
  private globe: THREE.Mesh<THREE.SphereGeometry, THREE.MeshBasicMaterial>
  private glow: THREE.Mesh<THREE.SphereGeometry, THREE.ShaderMaterial>
  private texture: THREE.CanvasTexture
  private textureCanvas = document.createElement('canvas')
  private landGeo: GeoJSON.FeatureCollection | GeoJSON.Feature | null = null
  private content = new THREE.Group()
  private arcs: ArcObj[] = []
  private nodes: NodeObj[] = []
  private hovered: GlobePick | null = null
  private selectedId: string | null = null
  private frame = 0
  private needsRender = true
  private running = false
  private visible = true
  private reducedMotion: boolean
  private lastTick = 0
  private focusAnim: { from: THREE.Vector3; to: THREE.Vector3; t: number } | null = null
  private resizeObs: ResizeObserver
  private intersectObs: IntersectionObserver
  private downAt: { x: number; y: number } | null = null
  private width = 0
  private height = 0
  private interacting = false
  private lastRender = 0
  private lastCamKey = ''
  private dataKey = ''
  private pendingPointer: { x: number; y: number } | null = null
  private pointerFrame = 0
  private globeSphere = new THREE.Sphere(new THREE.Vector3(), R)
  // Geometries shared by every marker / packet (flagged so clearContent keeps them)
  private sharedGeo = {
    dot: new THREE.SphereGeometry(0.014, 16, 12),
    ring: new THREE.RingGeometry(0.022, 0.03, 32),
    packet: new THREE.SphereGeometry(0.0055, 10, 8),
    packetIssue: new THREE.SphereGeometry(0.0075, 10, 8),
  }

  constructor(private container: HTMLElement, private events: GlobeSceneEvents = {}) {
    this.reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches

    this.renderer = new THREE.WebGLRenderer({ antialias: true, alpha: true })
    this.renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
    this.renderer.setClearColor(0x000000, 0)
    container.appendChild(this.renderer.domElement)
    this.renderer.domElement.style.display = 'block'
    this.renderer.domElement.style.touchAction = 'none'

    this.camera = new THREE.PerspectiveCamera(40, 1, 0.1, 100)
    this.camera.position.copy(latLonToVec(30, -40, 3.6))

    this.controls = new OrbitControls(this.camera, this.renderer.domElement)
    this.controls.enableDamping = true
    this.controls.dampingFactor = 0.08
    this.controls.enablePan = false
    this.controls.minDistance = 1.35
    this.controls.maxDistance = 4.5
    this.controls.rotateSpeed = 0.5
    this.controls.zoomSpeed = 0.6
    this.controls.autoRotate = !this.reducedMotion
    this.controls.autoRotateSpeed = 0.35
    this.controls.addEventListener('change', () => this.invalidate())
    this.controls.addEventListener('start', () => {
      this.controls.autoRotate = false
      this.focusAnim = null
      this.interacting = true
    })
    this.controls.addEventListener('end', () => {
      this.interacting = false
    })
    for (const g of Object.values(this.sharedGeo)) g.userData.shared = true

    // Globe surface: equirectangular canvas texture drawn from land polygons
    this.textureCanvas.width = 2048
    this.textureCanvas.height = 1024
    this.texture = new THREE.CanvasTexture(this.textureCanvas)
    this.texture.colorSpace = THREE.SRGBColorSpace
    this.texture.anisotropy = Math.min(4, this.renderer.capabilities.getMaxAnisotropy())
    this.globe = new THREE.Mesh(
      new THREE.SphereGeometry(R, 96, 64),
      new THREE.MeshBasicMaterial({ map: this.texture }),
    )
    this.scene.add(this.globe)

    // Soft rim glow so the globe reads against the panel background
    this.glow = new THREE.Mesh(
      new THREE.SphereGeometry(R * 1.14, 64, 48),
      new THREE.ShaderMaterial({
        uniforms: { glowColor: { value: new THREE.Color() } },
        vertexShader: `
          varying vec3 vNormal;
          varying vec3 vView;
          void main() {
            vNormal = normalize(normalMatrix * normal);
            vec4 mv = modelViewMatrix * vec4(position, 1.0);
            vView = normalize(-mv.xyz);
            gl_Position = projectionMatrix * mv;
          }`,
        fragmentShader: `
          uniform vec3 glowColor;
          varying vec3 vNormal;
          varying vec3 vView;
          void main() {
            // Back faces of a slightly larger sphere: brightest just outside the
            // globe's limb, fading to nothing further out
            float d = dot(vNormal, vView);
            float a = pow(clamp(0.62 + d, 0.0, 1.0), 4.0) * 0.9;
            gl_FragColor = vec4(glowColor, a);
          }`,
        side: THREE.BackSide,
        transparent: true,
        depthWrite: false,
        blending: THREE.AdditiveBlending,
      }),
    )
    this.scene.add(this.glow)
    this.scene.add(this.content)

    const el = this.renderer.domElement
    el.addEventListener('pointermove', this.onPointerMove)
    el.addEventListener('pointerleave', this.onPointerLeave)
    el.addEventListener('pointerdown', this.onPointerDown)
    el.addEventListener('pointerup', this.onPointerUp)

    this.resizeObs = new ResizeObserver(() => this.resize())
    this.resizeObs.observe(container)
    this.intersectObs = new IntersectionObserver(([e]) => {
      if (!e) return
      this.visible = e.isIntersecting
      if (this.visible) this.invalidate()
    })
    this.intersectObs.observe(container)
    document.addEventListener('visibilitychange', this.onVisibility)

    this.resize()
    this.applyTheme()
  }

  /** Land polygons (world-atlas topojson); loaded separately so it can be lazy */
  setLand(topology: Topology) {
    const obj = topology.objects.land as GeometryCollection
    this.landGeo = feature(topology, obj) as GeoJSON.FeatureCollection
    this.drawTexture()
  }

  setData(nodes: GlobeNode[], links: GlobeLink[]) {
    // A periodic refresh usually changes only metric values, not which
    // nodes/links exist or their status. In that case swap the data objects
    // in place (hover cards read them) and keep every GPU buffer.
    const key = GlobeScene.dataKey(nodes, links)
    if (key === this.dataKey && this.nodes.length + this.arcs.length > 0) {
      const nodeById = new Map(nodes.map(n => [n.id, n]))
      const linkById = new Map(links.map(l => [l.id, l]))
      for (const n of this.nodes) {
        const next = nodeById.get(n.node.id)
        if (!next) continue
        n.node = next
        n.dot.userData.pick = { kind: 'node', node: next } satisfies GlobePick
        n.ring.userData.pick = n.dot.userData.pick
      }
      for (const a of this.arcs) {
        const next = linkById.get(a.link.id)
        if (!next) continue
        a.link = next
        const pick: GlobePick = { kind: 'link', link: next }
        a.tube.userData.pick = pick
        a.hit.userData.pick = pick
      }
      if (this.hovered?.kind === 'node') {
        const n = nodeById.get(this.hovered.node.id)
        this.hovered = n ? { kind: 'node', node: n } : null
      } else if (this.hovered?.kind === 'link') {
        const l = linkById.get(this.hovered.link.id)
        this.hovered = l ? { kind: 'link', link: l } : null
      }
      return
    }
    this.dataKey = key
    this.clearContent()
    const byId = new Map<number, NodeObj>()

    for (const node of nodes) {
      const pos = latLonToVec(node.geo.lat, node.geo.lon, R + MARKER_ALT)
      const dot = new THREE.Mesh(
        this.sharedGeo.dot,
        new THREE.MeshBasicMaterial({ color: this.colorFor(node.online ? node.status : 'unknown') }),
      )
      dot.position.copy(pos)
      dot.userData.pick = { kind: 'node', node } satisfies GlobePick

      // Ring = destination health for this agent (its non-agent targets)
      const ring = new THREE.Mesh(
        this.sharedGeo.ring,
        new THREE.MeshBasicMaterial({
          color: this.colorFor(node.destStatus),
          transparent: true,
          opacity: node.destTotal > 0 ? 0.9 : 0,
          side: THREE.DoubleSide,
          depthWrite: false,
        }),
      )
      ring.position.copy(pos)
      ring.lookAt(pos.clone().multiplyScalar(2))
      ring.userData.pick = dot.userData.pick

      this.content.add(dot, ring)
      const obj = { node, pos, dot, ring }
      this.nodes.push(obj)
      byId.set(node.id, obj)
    }

    for (const link of links) {
      const a = byId.get(link.a)
      const b = byId.get(link.b)
      if (!a || !b) continue
      const curve = arcCurve(a.pos, b.pos)
      const issue = severityOf(link.worst) >= 2
      const radius = issue ? 0.0042 : 0.0024

      const geom = new THREE.TubeGeometry(curve, 96, radius, 6, false)
      this.paintArc(geom, link)
      const tube = new THREE.Mesh(geom, new THREE.MeshBasicMaterial({
        vertexColors: true,
        transparent: true,
        opacity: issue ? 0.95 : 0.6,
        depthWrite: false,
      }))
      // Wider invisible tube so thin arcs are easy to hover and click
      const hit = new THREE.Mesh(
        new THREE.TubeGeometry(curve, 48, 0.02, 4, false),
        new THREE.MeshBasicMaterial({ visible: false }),
      )
      const pick: GlobePick = { kind: 'link', link }
      tube.userData.pick = pick
      hit.userData.pick = pick

      // One packet per measured direction, travelling the way it was measured
      const packets: ArcObj['packets'] = []
      if (!this.reducedMotion) {
        const dirs: [boolean, LinkStatus | undefined][] = [[true, link.forwardStatus], [false, link.reverseStatus]]
        for (const [forward, st] of dirs) {
          if (!st) continue
          const m = new THREE.Mesh(
            issue ? this.sharedGeo.packetIssue : this.sharedGeo.packet,
            new THREE.MeshBasicMaterial({ color: this.colorFor(st) }),
          )
          packets.push({ mesh: m, forward, offset: Math.random() })
          this.content.add(m)
        }
      }

      this.content.add(tube, hit)
      const speed = 0.22 / Math.max(0.4, curve.getLength())
      this.arcs.push({ link, curve, speed, tube, hit, packets })
    }

    this.applyEmphasis()
    this.invalidate()
    this.ensureLoop()
  }

  /** Fly the camera to face a link or node */
  focus(target: { linkId?: string; nodeId?: number }) {
    let point: THREE.Vector3 | null = null
    if (target.linkId) {
      const arc = this.arcs.find(a => a.link.id === target.linkId)
      if (arc) point = arc.curve.getPoint(0.5)
    } else if (target.nodeId !== undefined) {
      point = this.nodes.find(n => n.node.id === target.nodeId)?.pos ?? null
    }
    if (!point) return
    this.controls.autoRotate = false
    const dist = Math.max(this.camera.position.length(), 2.2)
    const to = point.clone().normalize().multiplyScalar(Math.min(dist, 2.6))
    if (this.reducedMotion) {
      this.camera.position.copy(to)
      this.controls.update()
      this.invalidate()
    } else {
      this.focusAnim = { from: this.camera.position.clone(), to, t: 0 }
      this.ensureLoop()
    }
  }

  setSelected(id: string | null) {
    this.selectedId = id
    this.applyEmphasis()
    this.invalidate()
  }

  /** Re-read colour tokens (call on theme change) */
  applyTheme() {
    this.glow.material.uniforms.glowColor?.value.set(cssVar('--nw-globe-glow', '#3b82f6'))
    this.drawTexture()
    for (const n of this.nodes) {
      n.dot.material.color.set(this.colorFor(n.node.online ? n.node.status : 'unknown'))
      n.ring.material.color.set(this.colorFor(n.node.destStatus))
    }
    for (const a of this.arcs) {
      this.paintArc(a.tube.geometry, a.link)
      a.packets.forEach(p => {
        const st = p.forward ? a.link.forwardStatus : a.link.reverseStatus
        ;(p.mesh.material as THREE.MeshBasicMaterial).color.set(this.colorFor(st ?? 'unknown'))
      })
    }
    this.invalidate()
  }

  dispose() {
    cancelAnimationFrame(this.frame)
    cancelAnimationFrame(this.pointerFrame)
    this.running = false
    this.resizeObs.disconnect()
    this.intersectObs.disconnect()
    document.removeEventListener('visibilitychange', this.onVisibility)
    const el = this.renderer.domElement
    el.removeEventListener('pointermove', this.onPointerMove)
    el.removeEventListener('pointerleave', this.onPointerLeave)
    el.removeEventListener('pointerdown', this.onPointerDown)
    el.removeEventListener('pointerup', this.onPointerUp)
    this.clearContent()
    for (const g of Object.values(this.sharedGeo)) g.dispose()
    this.globe.geometry.dispose()
    this.globe.material.dispose()
    this.glow.geometry.dispose()
    this.glow.material.dispose()
    this.texture.dispose()
    this.controls.dispose()
    this.renderer.dispose()
    el.remove()
  }

  // ---------------------------------------------------------------------------

  /** Identity of everything that affects geometry or colour */
  private static dataKey(nodes: GlobeNode[], links: GlobeLink[]): string {
    const n = nodes.map(x => `${x.id}:${x.geo.lat},${x.geo.lon}:${x.online ? x.status : 'unknown'}:${x.destStatus}:${x.destTotal > 0 ? 1 : 0}`)
    const l = links.map(x => `${x.id}:${x.a}-${x.b}:${x.worst}:${x.forwardStatus ?? ''}:${x.reverseStatus ?? ''}`)
    return n.join('|') + '#' + l.join('|')
  }

  private colorFor(status: LinkStatus): THREE.Color {
    return new THREE.Color(statusColor(status) || '#94a3b8')
  }

  /** Two-tone arc: each half takes the colour of the direction measured from that end */
  private paintArc(geom: THREE.TubeGeometry, link: GlobeLink) {
    const fwd = this.colorFor(link.forwardStatus ?? link.reverseStatus ?? 'unknown')
    const rev = this.colorFor(link.reverseStatus ?? link.forwardStatus ?? 'unknown')
    const pos = geom.getAttribute('position')
    const segs = geom.parameters.tubularSegments
    const radial = geom.parameters.radialSegments
    const colors = new Float32Array(pos.count * 3)
    const c = new THREE.Color()
    for (let i = 0; i < pos.count; i++) {
      const t = Math.floor(i / (radial + 1)) / segs
      // Short blend around the midpoint keeps the halves distinct
      const k = THREE.MathUtils.smoothstep(t, 0.42, 0.58)
      c.copy(fwd).lerp(rev, k)
      colors.set([c.r, c.g, c.b], i * 3)
    }
    geom.setAttribute('color', new THREE.BufferAttribute(colors, 3))
  }

  private drawTexture() {
    const cv = this.textureCanvas
    const ctx = cv.getContext('2d')
    if (!ctx) return
    const w = cv.width
    const h = cv.height
    ctx.fillStyle = cssVar('--nw-globe-ocean', '#0a1222')
    ctx.fillRect(0, 0, w, h)

    const projection = geoEquirectangular().scale(w / (2 * Math.PI)).translate([w / 2, h / 2])
    const path = geoPath(projection, ctx)

    ctx.strokeStyle = cssVar('--nw-globe-grid', 'rgba(148,163,184,0.1)')
    ctx.lineWidth = 1
    ctx.beginPath()
    path(geoGraticule10())
    ctx.stroke()

    if (this.landGeo) {
      ctx.fillStyle = cssVar('--nw-globe-land', '#22314f')
      ctx.beginPath()
      path(this.landGeo as GeoJSON.FeatureCollection)
      ctx.fill()
    }
    this.texture.needsUpdate = true
    this.invalidate()
  }

  /** Dim everything except the hovered/selected item */
  private applyEmphasis() {
    const focusId = this.hovered
      ? (this.hovered.kind === 'link' ? this.hovered.link.id : `n${this.hovered.node.id}`)
      : this.selectedId
    for (const a of this.arcs) {
      const issue = severityOf(a.link.worst) >= 2
      const base = issue ? 0.95 : 0.6
      let opacity = base
      if (focusId) {
        const related = a.link.id === focusId || focusId === `n${a.link.a}` || focusId === `n${a.link.b}`
        opacity = related ? 1 : 0.12
      }
      a.tube.material.opacity = opacity
      a.packets.forEach(p => { p.mesh.visible = opacity > 0.2 })
    }
    for (const n of this.nodes) {
      const related = !focusId || focusId === `n${n.node.id}`
        || this.arcs.some(a => a.link.id === focusId && (a.link.a === n.node.id || a.link.b === n.node.id))
      n.dot.scale.setScalar(focusId === `n${n.node.id}` ? 1.5 : 1)
      n.ring.material.opacity = n.node.destTotal > 0 ? (related ? 0.9 : 0.25) : 0
    }
  }

  private pick(clientX: number, clientY: number): GlobePick | null {
    const rect = this.renderer.domElement.getBoundingClientRect()
    this.pointer.set(((clientX - rect.left) / rect.width) * 2 - 1, -((clientY - rect.top) / rect.height) * 2 + 1)
    this.raycaster.setFromCamera(this.pointer, this.camera)
    // Occlusion by the globe is an analytic ray/sphere test rather than a
    // raycast against its ~12k triangles.
    const surface = this.raycaster.ray.intersectSphere(this.globeSphere, new THREE.Vector3())
    const surfaceDist = surface ? surface.distanceTo(this.raycaster.ray.origin) : Infinity
    const targets: THREE.Object3D[] = [...this.nodes.map(n => n.dot), ...this.arcs.map(a => a.hit)]
    const hits = this.raycaster.intersectObjects(targets, false)
    for (const h of hits) {
      if (h.distance > surfaceDist) return null // behind the globe
      const p = h.object.userData.pick as GlobePick | undefined
      if (p) return p
    }
    return null
  }

  private onPointerMove = (e: PointerEvent) => {
    if (e.buttons) return // dragging
    // Pointer events can fire several times per frame; pick once per frame.
    this.pendingPointer = { x: e.clientX, y: e.clientY }
    if (this.pointerFrame) return
    this.pointerFrame = requestAnimationFrame(() => {
      this.pointerFrame = 0
      const pt = this.pendingPointer
      this.pendingPointer = null
      if (pt) this.handleHover(pt.x, pt.y)
    })
  }

  private handleHover(clientX: number, clientY: number) {
    const p = this.pick(clientX, clientY)
    const same = (p?.kind === 'link' && this.hovered?.kind === 'link' && p.link.id === this.hovered.link.id)
      || (p?.kind === 'node' && this.hovered?.kind === 'node' && p.node.id === this.hovered.node.id)
      || (!p && !this.hovered)
    this.renderer.domElement.style.cursor = p ? 'pointer' : 'grab'
    if (!same) {
      this.hovered = p
      this.applyEmphasis()
      this.invalidate()
    }
    this.events.onHover?.(p, clientX, clientY)
  }

  private onPointerLeave = () => {
    cancelAnimationFrame(this.pointerFrame)
    this.pointerFrame = 0
    this.pendingPointer = null
    this.hovered = null
    this.applyEmphasis()
    this.invalidate()
    this.events.onHover?.(null, 0, 0)
  }

  private onPointerDown = (e: PointerEvent) => {
    this.downAt = { x: e.clientX, y: e.clientY }
  }

  private onPointerUp = (e: PointerEvent) => {
    // Treat as a click only if the pointer barely moved (not a drag-rotate)
    if (!this.downAt || Math.hypot(e.clientX - this.downAt.x, e.clientY - this.downAt.y) > 4) return
    this.events.onSelect?.(this.pick(e.clientX, e.clientY))
  }

  private onVisibility = () => {
    if (!document.hidden) this.invalidate()
  }

  private resize() {
    const w = this.container.clientWidth
    const h = this.container.clientHeight
    if (!w || !h) return
    this.width = w
    this.height = h
    this.lastCamKey = '' // force a label refresh
    this.renderer.setSize(w, h, false)
    this.renderer.domElement.style.width = `${w}px`
    this.renderer.domElement.style.height = `${h}px`
    this.camera.aspect = w / h
    this.camera.updateProjectionMatrix()
    this.invalidate()
  }

  private invalidate() {
    this.needsRender = true
    this.ensureLoop()
  }

  private hasMotion(): boolean {
    return this.controls.autoRotate || this.focusAnim !== null || this.arcs.some(a => a.packets.length > 0)
  }

  private ensureLoop() {
    if (this.running) return
    this.running = true
    this.lastTick = performance.now()
    this.frame = requestAnimationFrame(this.tick)
  }

  private tick = () => {
    const nowMs = performance.now()
    const dt = Math.min((nowMs - this.lastTick) / 1000, 0.1)
    this.lastTick = nowMs
    const active = this.visible && !document.hidden
    let controlsMoved = false

    if (active) {
      if (this.focusAnim) {
        this.focusAnim.t = Math.min(1, this.focusAnim.t + dt / 0.7)
        const k = 1 - Math.pow(1 - this.focusAnim.t, 3)
        // Slerp-like: interpolate direction and distance separately to stay outside the globe
        const dir = this.focusAnim.from.clone().normalize().lerp(this.focusAnim.to.clone().normalize(), k).normalize()
        const len = THREE.MathUtils.lerp(this.focusAnim.from.length(), this.focusAnim.to.length(), k)
        this.camera.position.copy(dir.multiplyScalar(len))
        if (this.focusAnim.t >= 1) this.focusAnim = null
        this.needsRender = true
      }

      controlsMoved = this.controls.update()
      if (controlsMoved) this.needsRender = true

      if (!this.reducedMotion && this.arcs.length) {
        const now = performance.now() / 1000
        for (const a of this.arcs) {
          for (const p of a.packets) {
            let t = (now * a.speed + p.offset) % 1
            if (!p.forward) t = 1 - t
            p.mesh.position.copy(a.curve.getPoint(t))
          }
        }
        this.needsRender = true
      }

      // Ambient-only motion (auto-rotate drift, packets) doesn't need 60fps.
      // Direct interaction, focus flights and one-off invalidations render
      // immediately.
      // Damping after a drag (auto-rotate is off by then) counts as interaction.
      const settling = controlsMoved && !this.controls.autoRotate
      const ambientOnly = !this.interacting && !this.focusAnim && !settling
      const throttled = ambientOnly && nowMs - this.lastRender < AMBIENT_FRAME_MS
      if (this.needsRender && !throttled) {
        this.renderer.render(this.scene, this.camera)
        this.lastRender = nowMs
        this.needsRender = false
        this.emitLabels()
      }
    }

    // Keep looping only while something animates or damping is still settling.
    // When hidden the loop stops; invalidate() restarts it once visible again.
    if (active && (this.hasMotion() || controlsMoved || this.needsRender)) {
      this.frame = requestAnimationFrame(this.tick)
    } else {
      this.running = false
    }
  }

  private emitLabels() {
    if (!this.events.onLabels) return
    // Label positions depend only on the camera and viewport size, so skip
    // the DOM writes on frames where only packets moved.
    const e = this.camera.matrixWorld.elements
    const camKey = `${e[12].toFixed(5)},${e[13].toFixed(5)},${e[14].toFixed(5)},${this.nodes.length}`
    if (camKey === this.lastCamKey) return
    this.lastCamKey = camKey
    const rect = { width: this.width, height: this.height }
    const camDir = this.camera.position.clone().normalize()
    const v = new THREE.Vector3()
    this.events.onLabels(this.nodes.map(n => {
      v.copy(n.pos).project(this.camera)
      // Facing the camera (with a small margin so labels fade before the limb)
      const facing = n.pos.clone().normalize().dot(camDir) > 0.18
      return {
        id: n.node.id,
        x: (v.x * 0.5 + 0.5) * rect.width,
        y: (-v.y * 0.5 + 0.5) * rect.height,
        visible: facing,
      }
    }))
  }

  private clearContent() {
    this.content.traverse(obj => {
      const mesh = obj as THREE.Mesh
      if (mesh.isMesh) {
        if (!mesh.geometry.userData.shared) mesh.geometry.dispose()
        ;(mesh.material as THREE.Material).dispose()
      }
    })
    this.content.clear()
    this.arcs = []
    this.nodes = []
    this.hovered = null
    this.lastCamKey = '' // node set changed: labels must be re-positioned
  }
}
