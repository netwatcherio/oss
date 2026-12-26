<script lang="ts" setup>
// The answer at the top of a probe page: is the path to this target OK over
// the selected period, and why. Uses ping results when there are any, and
// falls back to simulated-traffic results (agent-to-agent probes).
import { computed } from 'vue';
import type { PingResult, TrafficSimResult } from '@/types';
import VerdictBanner from '@/components/ui/VerdictBanner.vue';
import { describeRange, summarisePath, type PathSample } from '@/utils/metricGuide';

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

const sample = computed<PathSample>(() => {
  const ping = props.pingResults ?? [];
  if (ping.length) {
    const avg = ping.map(r => r.avg_rtt * NS_TO_MS);
    return {
      target: props.target,
      samples: ping.length,
      avgLatencyMs: mean(avg),
      p95LatencyMs: pct95(avg),
      lossPct: mean(ping.map(r => Number(r.packet_loss) || 0)),
      jitterMs: mean(ping.map(r => r.std_dev_rtt * NS_TO_MS)),
    };
  }
  const sim = props.trafficResults ?? [];
  if (sim.length) {
    const sent = sim.reduce((n, r) => n + (r.totalPackets || 0), 0);
    const lost = sim.reduce((n, r) => n + (r.lostPackets || 0), 0);
    const avg = sim.map(r => r.averageRTT || 0);
    return {
      target: props.target,
      samples: sim.length,
      avgLatencyMs: mean(avg),
      p95LatencyMs: pct95(avg),
      lossPct: sent > 0 ? (lost / sent) * 100 : 0,
      jitterMs: mean(sim.map(r => r.jitterAvg ?? 0)),
      // Same figure as the call-quality chart's "Average" tile.
      mosScore: mean(sim.map(r => r.mos || r.mosScore || 0).filter(v => v > 0)) || undefined,
    };
  }
  return { target: props.target, samples: 0, avgLatencyMs: 0, lossPct: 0 };
});

const verdict = computed(() => summarisePath(sample.value));

const context = computed(() => {
  const path = props.source ? `${props.source} → ${props.target}` : '';
  return [path, describeRange(props.timeRange)].filter(Boolean).join(' · ');
});
</script>

<template>
  <VerdictBanner :status="verdict.status" :headline="verdict.headline" :detail="verdict.detail" :context="context" />
</template>
