<script lang="ts" setup>
// The answer at the top of a probe page: is the path to this target OK over
// the selected period, and why. Uses ping results when there are any, and
// falls back to simulated-traffic results (agent-to-agent probes).
import { computed } from 'vue';
import type { PingResult, TrafficSimResult } from '@/types';
import VerdictBanner from '@/components/ui/VerdictBanner.vue';
import { describeRange, findOutage, summarisePath, summariseTests, type PathOutage, type PathSample } from '@/utils/metricGuide';

const props = defineProps<{
  target: string;
  /** Agent the measurements are taken from. */
  source?: string;
  pingResults?: PingResult[];
  trafficResults?: TrafficSimResult[];
  timeRange?: [Date | string, Date | string] | null;
}>();

const NS_TO_MS = 1e-6;
const mean = (xs: number[]) => (xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : 0);
const pct95 = (xs: number[]) => (xs.length ? [...xs].sort((a, b) => a - b)[Math.floor(xs.length * 0.95)] ?? 0 : 0);

const timeOf = (v: unknown) => new Date(v as string | number | Date).getTime();
const pingTime = (r: PingResult) => timeOf(r.stop_timestamp ?? r.start_timestamp);
const simTime = (r: TrafficSimResult) => timeOf(r.reportTime);
const simLoss = (r: TrafficSimResult) => (r.totalPackets > 0 ? ((r.lostPackets || 0) / r.totalPackets) * 100 : 0);

// Where this path stopped being measured or answered within the period.
const outage = computed<PathOutage | null>(() => {
  const range = props.timeRange;
  if (!range) return null;
  const from = timeOf(range[0]);
  const to = timeOf(range[1]);
  if (!Number.isFinite(from) || !Number.isFinite(to)) return null;
  const ping = (props.pingResults ?? []).map(r => ({ t: pingTime(r), lossPct: Number(r.packet_loss) || 0 }));
  const sim = (props.trafficResults ?? []).map(r => ({ t: simTime(r), lossPct: simLoss(r) }));
  // Either series can show it. A host can keep answering pings after its
  // agent has gone, and then only the simulated traffic goes unanswered.
  return findOutage(ping, from, to) ?? findOutage(sim, from, to);
});

// One sample per test. Ping and simulated traffic are kept apart: they can
// disagree, and the verdict has to say so.
const samples = computed<{ ping: PathSample | null; traffic: PathSample | null }>(() => {
  const o = outage.value;
  // With the far end no longer answering, the figures describe the time
  // before it stopped; the outage itself is stated separately.
  const cut = o?.kind === 'unanswered' ? o.sinceMs : Infinity;
  const extra = { target: props.target, source: props.source, outage: o ?? undefined };

  const allPing = props.pingResults ?? [];
  const ping = allPing.filter(r => pingTime(r) < cut);
  let pingSample: PathSample | null = null;
  if (ping.length) {
    const avg = ping.map(r => r.avg_rtt * NS_TO_MS);
    pingSample = {
      samples: ping.length,
      avgLatencyMs: mean(avg),
      p95LatencyMs: pct95(avg),
      lossPct: mean(ping.map(r => Number(r.packet_loss) || 0)),
      jitterMs: mean(ping.map(r => r.std_dev_rtt * NS_TO_MS)),
      ...extra,
    };
  } else if (allPing.length) {
    pingSample = { samples: 0, avgLatencyMs: 0, lossPct: 0, ...extra };
  }

  const allSim = props.trafficResults ?? [];
  const sim = allSim.filter(r => simTime(r) < cut);
  let trafficSample: PathSample | null = null;
  if (sim.length) {
    const sent = sim.reduce((n, r) => n + (r.totalPackets || 0), 0);
    const lost = sim.reduce((n, r) => n + (r.lostPackets || 0), 0);
    const avg = sim.map(r => r.averageRTT || 0);
    trafficSample = {
      samples: sim.length,
      avgLatencyMs: mean(avg),
      p95LatencyMs: pct95(avg),
      lossPct: sent > 0 ? (lost / sent) * 100 : 0,
      jitterMs: mean(sim.map(r => r.jitterAvg ?? 0)),
      // Same figure as the call-quality chart's "Average" tile.
      mosScore: mean(sim.map(r => r.mos || r.mosScore || 0).filter(v => v > 0)) || undefined,
      ...extra,
    };
  } else if (allSim.length) {
    trafficSample = { samples: 0, avgLatencyMs: 0, lossPct: 0, ...extra };
  }
  return { ping: pingSample, traffic: trafficSample };
});

const verdict = computed(() => {
  const { ping, traffic } = samples.value;
  if (!ping && !traffic) return summarisePath({ target: props.target, source: props.source, samples: 0, avgLatencyMs: 0, lossPct: 0, outage: outage.value ?? undefined });
  // In an outage, describe the time before it from a test that has figures.
  if (outage.value) return summarisePath([ping, traffic].find(s => s && s.samples > 0) ?? ping ?? traffic!);
  return summariseTests(ping, traffic);
});

const context = computed(() => {
  const path = props.source ? `${props.source} → ${props.target}` : '';
  return [path, describeRange(props.timeRange)].filter(Boolean).join(' · ');
});
</script>

<template>
  <VerdictBanner :status="verdict.status" :headline="verdict.headline" :detail="verdict.detail" :context="context" />
</template>
