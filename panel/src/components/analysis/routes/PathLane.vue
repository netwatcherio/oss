<script lang="ts" setup>
import { computed } from 'vue'
import type { Lane, LaneHop } from './routeModel'
import { fmtMs, fmtPct } from './routeModel'

const props = defineProps<{
  lane: Lane
  /** What the row is named after: the other end of the grouping */
  nameBy: 'agent' | 'target'
  scale: 'hops' | 'latency'
  maxHops: number
  maxLatency: number
  activeIp?: string | null
  flash?: boolean
  workspaceId: number | string
}>()

const emit = defineEmits<{
  (e: 'hop', payload: { hop: LaneHop; lane: Lane; el: HTMLElement; pin: boolean }): void
  (e: 'leave'): void
}>()

interface Point { hop: LaneHop; x: number }

// Leave room at the right for the destination marker and the dead-end tail.
const SPAN = 94

const points = computed<Point[]>(() => {
  const { lane, scale, maxHops, maxLatency } = props
  if (scale === 'latency') {
    let far = 0
    const out: Point[] = []
    for (const hop of lane.hops) {
      if (hop.silent || hop.latency == null) continue
      far = Math.max(far, hop.latency)
      out.push({ hop, x: maxLatency > 0 ? (far / maxLatency) * SPAN : 0 })
    }
    return out
  }
  return lane.hops.map(hop => ({ hop, x: (hop.n / Math.max(1, maxHops)) * SPAN }))
})

interface Segment { from: number; to: number; tone: string; dashed: boolean }

const segments = computed<Segment[]>(() => {
  const out: Segment[] = []
  let prev = 0
  for (const p of points.value) {
    out.push({ from: prev, to: p.x, tone: p.hop.silent ? 'muted' : p.hop.tone, dashed: p.hop.silent })
    prev = p.x
  }
  return out
})

interface Band { from: number; to: number; name: string }

// Consecutive hops in the same network, drawn as one labelled stretch.
const bands = computed<Band[]>(() => {
  const out: Band[] = []
  // Spaced by latency, hops bunch up and the labels no longer fit.
  if (props.scale === 'latency') return out
  let cur: Band | null = null
  for (const p of points.value) {
    if (p.hop.silent) continue
    const name = p.hop.network || ''
    if (cur && cur.name === name) cur.to = p.x
    else {
      cur = name ? { from: p.x, to: p.x, name } : null
      if (cur) out.push(cur)
    }
  }
  return out
})

const tail = computed(() => {
  if (props.lane.reached) return null
  const last = points.value.length ? points.value[points.value.length - 1].x : 0
  return { from: last, to: Math.min(100, last + 10) }
})

const name = computed(() => (props.nameBy === 'agent' ? props.lane.agentName : props.lane.target))
const nameLink = computed(() => {
  const id = props.nameBy === 'agent' ? props.lane.agentId : props.lane.targetAgentId
  return id ? `/workspaces/${props.workspaceId}/agents/${id}` : null
})

function hopLabel(hop: LaneHop): string {
  if (hop.silent) return `Hop ${hop.n}: no reply`
  const parts = [`Hop ${hop.n}: ${hop.label}`]
  if (hop.latency != null) parts.push(fmtMs(hop.latency))
  if (hop.loss) parts.push(`${fmtPct(hop.loss)} loss`)
  return parts.join(', ')
}

function show(hop: LaneHop, ev: Event, pin: boolean) {
  emit('hop', { hop, lane: props.lane, el: ev.currentTarget as HTMLElement, pin })
}
</script>

<template>
  <div class="lane" :class="[`lane--${lane.tone}`, { 'lane--flash': flash }]" :id="`route-lane-${lane.key}`">
    <div class="lane-name">
      <router-link v-if="nameLink" :to="nameLink" class="lane-title" :title="name">{{ name }}</router-link>
      <span v-else class="lane-title" :title="name">{{ name }}</span>
    </div>

    <div class="lane-track" :class="{ 'lane-track--nets': bands.length }" @mouseleave="emit('leave')">
      <span v-for="(b, i) in bands" :key="`n${i}`" class="net" :title="b.name"
            :style="{ left: `calc(${b.from}% - 8px)`, width: `calc(${b.to - b.from}% + 16px)` }">{{ b.name }}</span>
      <span class="lane-source" aria-hidden="true"></span>
      <span v-for="(s, i) in segments" :key="`s${i}`" class="seg" :class="[`seg--${s.tone}`, { 'seg--dashed': s.dashed }]"
            :style="{ left: `${s.from}%`, width: `${Math.max(0, s.to - s.from)}%` }"></span>
      <span v-if="tail" class="seg seg--dead" :style="{ left: `${tail.from}%`, width: `${tail.to - tail.from}%` }"></span>
      <span v-if="tail" class="dead-end" :style="{ left: `${tail.to}%` }" title="No reply from the destination">
        <i class="bi bi-question" aria-hidden="true"></i>
      </span>
      <button v-for="(p, i) in points" :key="`h${i}`" type="button" class="hop"
              :class="[`hop--${p.hop.tone}`, {
                'hop--silent': p.hop.silent,
                'hop--final': p.hop.final,
                        'hop--ignored': !p.hop.silent && p.hop.loss && !p.hop.lossCarried,
                'hop--active': !!activeIp && p.hop.ip === activeIp,
              }]"
              :style="{ left: `${p.x}%` }"
              :aria-label="hopLabel(p.hop)"
              @mouseenter="show(p.hop, $event, false)"
              @focus="show(p.hop, $event, false)"
              @click.stop="show(p.hop, $event, true)">
        <span class="hop-dot"></span>
      </button>
    </div>

    <div class="lane-result">
      <template v-if="lane.reached">
        <span class="res-ms" :class="{ 'res--bad': (lane.endLatency ?? 0) > 150, 'res--warn': (lane.endLatency ?? 0) >= 50 && (lane.endLatency ?? 0) <= 150 }">{{ fmtMs(lane.endLatency) }}</span>
        <span class="res-loss" :class="{ 'res--bad': (lane.endLoss ?? 0) > 3, 'res--warn': (lane.endLoss ?? 0) > 0 && (lane.endLoss ?? 0) <= 3 }">{{ fmtPct(lane.endLoss ?? 0) }} loss</span>
      </template>
      <span v-else class="res-none">No answer after hop {{ lane.lastReplyHop || 0 }}</span>
      <span v-if="lane.changed" class="res-tag res-tag--warn" title="The path differs from its baseline"><i class="bi bi-shuffle" aria-hidden="true"></i> Changed</span>
      <span v-else-if="lane.status === 'unstable'" class="res-tag" :title="`${Math.round(lane.stability ?? 0)}% of traces took the same path`"><i class="bi bi-arrow-left-right" aria-hidden="true"></i> Varies</span>
    </div>

    <p v-if="lane.note && lane.status !== 'ok'" class="lane-note">{{ lane.note }}</p>
  </div>
</template>

<style scoped>
.lane {
  display: grid;
  grid-template-columns: minmax(140px, 220px) minmax(0, 1fr) minmax(150px, auto);
  column-gap: 16px;
  align-items: center;
  padding: 6px 12px;
  border-top: 1px solid var(--nw-border);
}
.lane:first-child { border-top: 0; }
.lane--flash { animation: lane-flash 3s ease-out; }
@keyframes lane-flash {
  0%, 40% { background: var(--nw-accent-soft); }
  100% { background: transparent; }
}

.lane-name { min-width: 0; display: flex; flex-direction: column; gap: 1px; align-self: start; padding-top: 3px; }
.lane-title {
  font-size: 13px; font-weight: 600; color: var(--nw-text);
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis; text-decoration: none;
}
a.lane-title:hover { color: var(--nw-accent); text-decoration: underline; }
.lane-track { position: relative; height: 26px; min-width: 0; --mid: 13px; }
.lane-track--nets { height: 40px; --mid: 12px; }
.net {
  position: absolute; top: 24px; height: 15px; padding: 0 4px; box-sizing: border-box;
  font-size: 10px; line-height: 15px; text-align: center; color: var(--nw-text-muted);
  background: var(--nw-surface-sunken); border-radius: 3px;
  white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
}
.lane-source {
  position: absolute; left: 0; top: var(--mid); width: 8px; height: 8px; margin: -4px 0 0 -4px;
  border-radius: 2px; background: var(--nw-text-muted);
}
.seg {
  position: absolute; top: var(--mid); height: 2px; margin-top: -1px;
  background: var(--nw-border-strong, var(--nw-text-subtle, var(--nw-border)));
}
.seg--warn { background: var(--nw-status-degraded); }
.seg--bad { background: var(--nw-status-critical); height: 3px; margin-top: -1.5px; }
.seg--dashed, .seg--dead {
  background: none; height: 0; margin-top: -1px;
  border-top: 2px dotted var(--nw-text-subtle, var(--nw-text-muted));
}

.hop {
  position: absolute; top: var(--mid); width: 20px; height: 24px; margin: -12px 0 0 -10px;
  padding: 0; border: 0; background: none; cursor: pointer;
  display: flex; align-items: center; justify-content: center;
}
.hop-dot {
  width: 9px; height: 9px; border-radius: 50%;
  background: var(--nw-status-healthy);
  box-shadow: 0 0 0 2px var(--nw-surface);
  transition: transform 0.12s ease-out;
}
.hop--warn .hop-dot { background: var(--nw-status-degraded); }
.hop--bad .hop-dot { background: var(--nw-status-critical); }
.hop--silent .hop-dot {
  width: 7px; height: 7px; background: var(--nw-surface);
  border: 1.5px solid var(--nw-text-subtle, var(--nw-text-muted));
}
/* Loss that later hops do not show: the router is ignoring probes. */
.hop--ignored .hop-dot {
  background: var(--nw-surface);
  border: 2px solid var(--nw-status-degraded);
}
.hop--final .hop-dot { width: 11px; height: 11px; border-radius: 2px; transform: rotate(45deg); }
.hop:hover .hop-dot, .hop:focus-visible .hop-dot, .hop--active .hop-dot { transform: scale(1.45); }
.hop--final:hover .hop-dot, .hop--final:focus-visible .hop-dot, .hop--final.hop--active .hop-dot { transform: rotate(45deg) scale(1.3); }
.hop--active .hop-dot { outline: 2px solid var(--nw-accent); outline-offset: 2px; }
.hop:focus-visible { outline: 2px solid var(--nw-accent); outline-offset: -2px; border-radius: 4px; }

.dead-end {
  position: absolute; top: var(--mid); width: 16px; height: 16px; margin: -8px 0 0 -2px;
  border-radius: 50%; border: 1.5px dashed var(--nw-text-muted);
  color: var(--nw-text-muted); font-size: 12px;
  display: flex; align-items: center; justify-content: center;
}

.lane-result {
  display: flex; align-items: baseline; justify-content: flex-end; gap: 10px; align-self: start; padding-top: 3px;
  font-size: 12px; color: var(--nw-text-muted); font-variant-numeric: tabular-nums; white-space: nowrap;
}
.res-ms { font-size: 13px; font-weight: 600; color: var(--nw-text); min-width: 52px; text-align: right; }
.res-loss { min-width: 62px; text-align: right; }
.res--warn { color: var(--nw-status-degraded-fg); }
.res--bad { color: var(--nw-status-critical-fg); }
.res-loss.res--warn, .res-loss.res--bad { font-weight: 600; }
.res-none { color: var(--nw-text-muted); }
.res-tag { font-size: 11px; color: var(--nw-text-muted); }
.res-tag--warn { color: var(--nw-status-degraded-fg); font-weight: 600; }

.lane-note {
  grid-column: 2 / -1; margin: 0 0 2px; font-size: 12px; line-height: 1.4;
  color: var(--nw-text-muted); max-width: 90ch;
}

@media (max-width: 760px) {
  .lane { grid-template-columns: minmax(0, 1fr) auto; row-gap: 2px; }
  .lane-track { grid-column: 1 / -1; grid-row: 2; }
  .lane-note { grid-column: 1 / -1; }
}
@media (prefers-reduced-motion: reduce) {
  .hop-dot { transition: none; }
  .lane--flash { animation: none; background: var(--nw-accent-soft); }
}
</style>
