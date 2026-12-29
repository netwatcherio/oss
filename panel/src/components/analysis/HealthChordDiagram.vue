<script lang="ts" setup>
import { computed, ref } from 'vue'
import * as d3 from 'd3'
import type { AgentMeshLink, AgentMeshNode, WorkspaceHealthMesh } from './types'
import { TROUBLED, faultIsElsewhere, linkFigures, pairKeyOf, toneOf } from './meshModel'

const props = defineProps<{
  mesh: WorkspaceHealthMesh | null
  /** Agent whose paths stay lit while the rest dim. */
  selectedAgent?: number | null
  /** Pair ("<lowId>-<highId>") lit from elsewhere on the page. */
  activePair?: string | null
  /** Dim every path that is fair or better. */
  attentionOnly?: boolean
}>()

const emit = defineEmits<{
  (e: 'select-link', link: AgentMeshLink): void
  (e: 'select-agent', agentId: number): void
  (e: 'hover-pair', key: string | null): void
}>()

const SIZE = 600
const OUTER = SIZE / 2 - 112
const INNER = OUTER - 12
const LABEL_MAX = 18

const hoverAgent = ref<number | null>(null)
const hoverPair = ref<string | null>(null)
const tip = ref<{ x: number; y: number; left: boolean; title: string; lines: string[] } | null>(null)
const wrap = ref<HTMLElement | null>(null)

interface Arc { node: AgentMeshNode; d: string; hit: string; label: string; full: string; transform: string; anchor: 'start' | 'end'; tone: string }
interface Ribbon { link: AgentMeshLink; d: string; tone: string; pair: string }

const layout = computed(() => {
  // Only agents that take part in a path get an arc. The busiest agents are
  // spread evenly around the ring, so their paths fan out and do not pile up.
  const all = (props.mesh?.nodes ?? []).filter(n => n.link_count > 0)
  const links = props.mesh?.links ?? []
  if (all.length < 2 || !links.length) return { arcs: [] as Arc[], ribbons: [] as Ribbon[] }

  const busy = [...all].sort((a, b) => b.link_count - a.link_count || a.agent_name.localeCompare(b.agent_name))
  const hubs = busy.filter(n => n.link_count >= 6).slice(0, Math.max(1, Math.floor(busy.length / 3)))
  const rest = busy.filter(n => !hubs.includes(n)).sort((a, b) => a.agent_name.localeCompare(b.agent_name))
  const per = Math.ceil(rest.length / Math.max(1, hubs.length))
  const nodes: AgentMeshNode[] = hubs.length
    ? hubs.flatMap((h, k) => [h, ...rest.slice(k * per, (k + 1) * per)])
    : rest

  const idx = new Map(nodes.map((n, i) => [n.agent_id, i]))
  const matrix = nodes.map(() => new Array(nodes.length).fill(0))
  const byCell = new Map<string, AgentMeshLink>()
  for (const l of links) {
    const s = idx.get(l.source_agent_id)
    const t = idx.get(l.target_agent_id)
    if (s === undefined || t === undefined) continue
    // Every path gets the same width: how many samples it has says nothing
    // about how it is doing.
    matrix[s]![t] = 1
    byCell.set(`${s}-${t}`, l)
  }

  const chords = d3.chordDirected().padAngle(nodes.length > 30 ? 0.02 : 0.04).sortSubgroups(d3.descending)(matrix)
  const arcGen = d3.arc<d3.ChordGroup>().innerRadius(INNER).outerRadius(OUTER)
  const hitGen = d3.arc<d3.ChordGroup>().innerRadius(INNER - 4).outerRadius(OUTER + 96)
  const ribbonGen = d3.ribbonArrow<d3.Chord, d3.ChordSubgroup>().radius(INNER - 3).padAngle(1 / INNER)

  const arcs: Arc[] = chords.groups.map(g => {
    const node = nodes[g.index]!
    const angle = (g.startAngle + g.endAngle) / 2
    const flip = angle > Math.PI
    const name = node.agent_name
    return {
      node,
      d: arcGen(g) || '',
      hit: hitGen(g) || '',
      label: name.length > LABEL_MAX ? `${name.slice(0, LABEL_MAX - 1)}…` : name,
      full: name,
      transform: `rotate(${(angle * 180) / Math.PI - 90}) translate(${OUTER + 7})${flip ? ' rotate(180)' : ''}`,
      anchor: flip ? 'end' : 'start',
      tone: toneOf(node.health.grade),
    }
  })

  const ribbons: Ribbon[] = []
  for (const c of chords) {
    const link = byCell.get(`${c.source.index}-${c.target.index}`)
    if (!link) continue
    ribbons.push({ link, d: (ribbonGen as any)(c) || '', tone: toneOf(link.health.grade), pair: pairKeyOf(link) })
  }
  // Healthy paths first, so the ones in trouble are drawn on top.
  ribbons.sort((a, b) => b.link.health.overall_health - a.link.health.overall_health)
  return { arcs, ribbons }
})

// What the pointer is on wins over what is selected elsewhere on the page.
const focusPair = computed(() => hoverPair.value ?? (hoverAgent.value == null ? props.activePair ?? null : null))
const focusAgent = computed(() => hoverAgent.value ?? props.selectedAgent ?? null)

function ribbonState(r: Ribbon): 'lit' | 'dim' | '' {
  if (focusPair.value) return r.pair === focusPair.value ? 'lit' : 'dim'
  if (focusAgent.value != null) {
    return r.link.source_agent_id === focusAgent.value || r.link.target_agent_id === focusAgent.value ? 'lit' : 'dim'
  }
  if (props.attentionOnly) return r.link.health.overall_health < TROUBLED ? 'lit' : 'dim'
  return ''
}

function arcState(a: Arc): 'lit' | 'dim' | '' {
  if (focusPair.value) {
    const [lo, hi] = focusPair.value.split('-').map(Number)
    return a.node.agent_id === lo || a.node.agent_id === hi ? 'lit' : 'dim'
  }
  if (focusAgent.value == null) return ''
  if (a.node.agent_id === focusAgent.value) return 'lit'
  const peer = (props.mesh?.links ?? []).some(l =>
    (l.source_agent_id === focusAgent.value && l.target_agent_id === a.node.agent_id)
    || (l.target_agent_id === focusAgent.value && l.source_agent_id === a.node.agent_id))
  return peer ? '' : 'dim'
}

function place(evt: MouseEvent | FocusEvent) {
  const box = wrap.value?.getBoundingClientRect()
  if (!box) return { x: 0, y: 0, left: false }
  let x: number, y: number
  if ('clientX' in evt && (evt.clientX || evt.clientY)) {
    x = evt.clientX - box.left
    y = evt.clientY - box.top
  } else {
    const t = (evt.target as Element).getBoundingClientRect()
    x = t.left + t.width / 2 - box.left
    y = t.top + t.height / 2 - box.top
  }
  // Past the middle the tip opens leftward, so it stays over the ring.
  return { x, y, left: x > box.width * 0.55 }
}

function linkLine(l: AgentMeshLink) {
  return `${l.source_agent_name} to ${l.target_agent_name}: ${Math.round(l.health.overall_health)}, ${linkFigures(l)}`
}

function overRibbon(evt: MouseEvent | FocusEvent, r: Ribbon) {
  hoverPair.value = r.pair
  hoverAgent.value = null
  emit('hover-pair', r.pair)
  const back = (props.mesh?.links ?? []).find(l => l.source_agent_id === r.link.target_agent_id && l.target_agent_id === r.link.source_agent_id)
  const lines = [linkLine(r.link), back ? linkLine(back) : `${r.link.target_agent_name} to ${r.link.source_agent_name}: not tested`]
  const who = r.link.fault_at === 'source' ? r.link.source_agent_name : r.link.fault_at === 'destination' ? r.link.target_agent_name : ''
  if (who) lines.push(`Counted against ${who} only.`)
  tip.value = { ...place(evt), title: `${r.link.source_agent_name} and ${r.link.target_agent_name}`, lines }
}

function agentSummary(n: AgentMeshNode) {
  const score = n.health.grade === 'unknown' ? 'Not scored' : `${Math.round(n.health.overall_health)} out of 100, ${n.health.grade}`
  const out = n.out_count ?? 0
  const inbound = n.in_count ?? 0
  return [score, `Tests ${out} ${out === 1 ? 'agent' : 'agents'}, tested by ${inbound}`]
}

function overArc(evt: MouseEvent | FocusEvent, a: Arc) {
  hoverAgent.value = a.node.agent_id
  hoverPair.value = null
  emit('hover-pair', null)
  const lines = agentSummary(a.node)
  if (a.node.health.summary) lines.push(a.node.health.summary)
  const elsewhere = (props.mesh?.links ?? []).filter(l =>
    (l.source_agent_id === a.node.agent_id || l.target_agent_id === a.node.agent_id) && faultIsElsewhere(l, a.node.agent_id)).length
  if (elsewhere && !a.node.health.summary) lines.push(`${elsewhere} failing paths are the other end's fault.`)
  tip.value = { ...place(evt), title: a.full, lines }
}

function leave() {
  hoverAgent.value = null
  hoverPair.value = null
  tip.value = null
  emit('hover-pair', null)
}

function ribbonLabel(r: Ribbon) {
  return `${linkLine(r.link)}. Open this pair.`
}
function arcLabel(a: Arc) {
  return `${a.full}: ${agentSummary(a.node).join('. ')}. Show only its paths.`
}
</script>

<template>
  <div ref="wrap" class="chord" @mouseleave="leave">
    <svg v-if="layout.arcs.length" class="chord-svg" :viewBox="`0 0 ${SIZE} ${SIZE}`" role="group" aria-label="Paths between agents, drawn as a ring">
      <g :transform="`translate(${SIZE / 2},${SIZE / 2})`">
        <g class="ribbons">
          <path v-for="r in layout.ribbons" :key="`${r.link.source_agent_id}-${r.link.target_agent_id}`" :d="r.d"
                class="ribbon" :class="[`tone--${r.tone}`, ribbonState(r)]" role="button" tabindex="0" :aria-label="ribbonLabel(r)"
                @mouseenter="overRibbon($event, r)" @mousemove="overRibbon($event, r)" @focus="overRibbon($event, r)" @blur="leave"
                @click="emit('select-link', r.link)" @keydown.enter.prevent="emit('select-link', r.link)" @keydown.space.prevent="emit('select-link', r.link)" />
        </g>
        <g v-for="a in layout.arcs" :key="a.node.agent_id" class="agent" :class="[`tone--${a.tone}`, arcState(a), { selected: selectedAgent === a.node.agent_id }]"
           role="button" tabindex="0" :aria-label="arcLabel(a)" :aria-pressed="selectedAgent === a.node.agent_id"
           @mouseenter="overArc($event, a)" @mousemove="overArc($event, a)" @focus="overArc($event, a)" @blur="leave"
           @click="emit('select-agent', a.node.agent_id)" @keydown.enter.prevent="emit('select-agent', a.node.agent_id)" @keydown.space.prevent="emit('select-agent', a.node.agent_id)">
          <path class="agent-hit" :d="a.hit" />
          <path class="agent-arc" :d="a.d" />
          <text class="agent-label" dy="0.35em" :transform="a.transform" :text-anchor="a.anchor">{{ a.label }}</text>
        </g>
      </g>
    </svg>
    <p v-else class="chord-empty">The ring needs at least two agents that test each other.</p>

    <div v-if="tip" class="chord-tip" :class="{ 'chord-tip--left': tip.left }" :style="{ left: `${tip.x}px`, top: `${tip.y}px` }" role="status">
      <div class="tip-title">{{ tip.title }}</div>
      <div v-for="(line, i) in tip.lines" :key="i" class="tip-line">{{ line }}</div>
    </div>
  </div>
</template>

<style scoped>
.chord { position: relative; }
.chord-svg { display: block; width: 100%; max-width: 620px; margin: 0 auto; overflow: visible; }
.chord-empty { margin: 0; padding: 32px 0; text-align: center; font-size: 13px; color: var(--nw-text-muted); }

.tone--good { --c: var(--nw-status-healthy); }
.tone--fair { --c: color-mix(in srgb, var(--nw-status-degraded) 55%, var(--nw-status-healthy)); }
.tone--poor { --c: var(--nw-status-degraded); }
.tone--critical { --c: var(--nw-status-critical); }
.tone--nodata { --c: var(--nw-border-strong); }

.ribbon { fill: var(--c); fill-opacity: 0.5; stroke: var(--c); stroke-opacity: 0.35; stroke-width: 0.5; cursor: pointer; transition: fill-opacity 0.15s ease-out; outline: none; }
.ribbon.tone--poor, .ribbon.tone--critical { fill-opacity: 0.78; }
.ribbon.lit { fill-opacity: 0.92; stroke-opacity: 0.9; }
.ribbon.dim { fill-opacity: 0.05; stroke-opacity: 0.05; }
.ribbon:focus-visible { stroke: var(--nw-text); stroke-opacity: 1; stroke-width: 1.5; }

.agent { cursor: pointer; outline: none; transition: opacity 0.15s ease-out; }
.agent-hit { fill: transparent; }
.agent-arc { fill: var(--c); stroke: var(--nw-surface); stroke-width: 1; }
.agent-label { font-size: 11px; fill: var(--nw-text-muted); }
.agent.dim { opacity: 0.3; }
.agent.lit .agent-label, .agent:hover .agent-label, .agent.selected .agent-label { fill: var(--nw-text); font-weight: 600; }
.agent.selected .agent-arc, .agent:focus-visible .agent-arc { stroke: var(--nw-text); stroke-width: 1.5; }

.chord-tip {
  position: absolute; z-index: 5; transform: translate(14px, 14px); pointer-events: none; width: max-content; max-width: min(320px, 80vw);
  padding: 8px 10px; border-radius: 6px; border: 1px solid var(--nw-border-strong); background: var(--nw-surface);
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.18); font-size: 12px; line-height: 1.45;
}
.chord-tip--left { transform: translate(calc(-100% - 14px), 14px); }
.tip-title { font-weight: 600; margin-bottom: 2px; }
.tip-line { color: var(--nw-text-muted); }

@media (prefers-reduced-motion: reduce) {
  .ribbon, .agent { transition: none; }
}
</style>
