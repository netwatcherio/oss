<script setup lang="ts">
// Results of one DNS, HTTP, TLS or SNMP probe: latest outcome, totals, history
// chart and the individual checks. Used by the probe page and its public
// shared version.
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import ApexCharts from 'apexcharts';
import type { Probe, ProbeData } from '@/types';
import StateBlock from '@/components/ui/StateBlock.vue';
import { themeService } from '@/services/themeService';
import { chartChrome, cssVar } from '@/utils/tokens';
import { fullDate, timeAgo } from '@/utils/timeAgo';
import {
  describeProbe, formatMs, formatPct, summarize, summarizeService, targetTitle, toServiceChecks, type Verdict,
} from '@/utils/serviceResults';
import VerdictBanner from '@/components/ui/VerdictBanner.vue';
import { describeRange } from '@/utils/metricGuide';

const props = defineProps<{
  probe: Probe;
  rows: ProbeData[];
  timeRange: [Date, Date];
  loading?: boolean;
  failed?: boolean;
  /** The range holds more checks than were loaded. */
  limited?: boolean;
  /** Public share page: leaves out response headers, which can hold cookies. */
  publicView?: boolean;
}>();
const emit = defineEmits<{ (e: 'retry'): void }>();

const TEXT: Record<string, { title: string; time: string }> = {
  DNS: { title: 'DNS lookups', time: 'Lookup time' },
  HTTP: { title: 'HTTP checks', time: 'Response time' },
  TLS: { title: 'TLS certificate checks', time: 'Handshake time' },
  SNMP: { title: 'SNMP checks', time: 'Response time' },
};
const VERDICT: Record<Verdict, { icon: string; text: string }> = {
  ok: { icon: 'bi-check-circle-fill', text: 'Passed' },
  warn: { icon: 'bi-exclamation-triangle-fill', text: 'Warning' },
  fail: { icon: 'bi-x-circle-fill', text: 'Failed' },
};

const text = computed(() => TEXT[props.probe.type] ?? TEXT.HTTP!);
const checks = computed(() => toServiceChecks(props.rows, props.probe));
const latest = computed(() => checks.value[0]);
const summary = computed(() => summarize(checks.value));
/** Newest check that returned values: a failed one shouldn't hide them. */
const device = computed(() => checks.value.find(c => c.values?.some(v => v.found)));
/** The server never sends these results to share links. */
const notShared = computed(() => props.publicView && props.probe.type === 'SNMP');

// The answer in words, above the numbers: is this service OK right now, and
// how has it been over the selected period.
const targetName = computed(() => {
  const m: any = props.probe.metadata ?? {};
  const raw = (props.probe.type === 'HTTP' && m.url) || props.probe.targets?.[0]?.target || '';
  return targetTitle(String(raw));
});
const answer = computed(() => summarizeService(props.probe.type, targetName.value, checks.value));

// ---- table ----
const PAGE = 10;
const shown = ref(PAGE);
const onlyFailed = ref(false);
const open = ref<string | null>(null);
const listed = computed(() => (onlyFailed.value ? checks.value.filter(c => c.verdict !== 'ok') : checks.value));
const problems = computed(() => checks.value.filter(c => c.verdict !== 'ok').length);
watch(() => props.timeRange, () => { shown.value = PAGE; open.value = null; });
watch(problems, n => { if (!n) onlyFailed.value = false; });

// ---- chart ----
const el = ref<HTMLElement | null>(null);
let chart: ApexCharts | null = null;

const points = computed(() => {
  const ordered = [...checks.value].reverse();
  const good: { x: number; y: number | null }[] = [];
  const bad: { x: number; y: number }[] = [];
  let every = props.probe.interval_sec || 60;
  if (props.probe.type === 'SNMP' && every < 30) every = 300; // what agents do
  const gap = Math.max(every * 3, 180) * 1000;
  let prev = 0;
  for (const c of ordered) {
    // Break the line across outages rather than drawing through them.
    if (prev && c.time - prev > gap) good.push({ x: prev + 1, y: null });
    if (c.verdict === 'fail') {
      bad.push({ x: c.time, y: c.ms ?? 0 });
      good.push({ x: c.time, y: null });
    } else {
      good.push({ x: c.time, y: c.ms });
    }
    prev = c.time;
  }
  return { good, bad };
});

function options(): ApexCharts.ApexOptions {
  const c = chartChrome();
  const { good, bad } = points.value;
  // A lone check between gaps has no line to draw, so few points get dots.
  const dots = good.length <= 60 ? 3 : 0;
  return {
    chart: {
      type: 'line', height: 260, background: 'transparent', foreColor: c.axis,
      animations: { enabled: false }, toolbar: { show: false }, zoom: { enabled: false }, fontFamily: 'inherit',
    },
    theme: { mode: themeService.getTheme() },
    series: [
      { name: text.value.time, type: 'line', data: good },
      ...(bad.length ? [{ name: 'Failed', type: 'scatter', data: bad }] : []),
    ],
    colors: [cssVar('--nw-series-1'), cssVar('--nw-status-critical')],
    stroke: { width: bad.length ? [2, 0] : 2, curve: 'straight' },
    markers: { size: bad.length ? [dots, 5] : dots, strokeWidth: 0 },
    grid: { borderColor: c.grid },
    legend: { show: bad.length > 0, position: 'top', horizontalAlign: 'left' },
    xaxis: {
      type: 'datetime', min: props.timeRange[0].getTime(), max: Math.max(props.timeRange[1].getTime(), latest.value?.time ?? 0),
      labels: { datetimeUTC: false }, axisBorder: { color: c.grid }, axisTicks: { color: c.grid },
    },
    yaxis: { min: 0, labels: { formatter: (v: number) => (v == null ? '' : `${v >= 10 ? Math.round(v).toLocaleString() : +v.toFixed(1)} ms`) } },
    tooltip: { shared: false, intersect: false, x: { format: 'dd MMM HH:mm:ss' }, y: { formatter: (v: number) => formatMs(v) } },
  };
}

async function draw() {
  await nextTick();
  if (!el.value) {
    chart?.destroy();
    chart = null;
    return;
  }
  if (chart) {
    chart.updateOptions(options(), true, false);
  } else {
    chart = new ApexCharts(el.value, options());
    chart.render();
  }
}

let stopTheme: (() => void) | null = null;
onMounted(() => {
  draw();
  // Let the new theme's tokens apply before reading them.
  stopTheme = themeService.onThemeChange(() => requestAnimationFrame(draw));
});
watch(points, draw);
onUnmounted(() => {
  stopTheme?.();
  chart?.destroy();
  chart = null;
});
</script>

<template>
  <section class="svc" :aria-label="text.title" :aria-busy="loading" :data-testid="`service-${probe.type}-${probe.id}`">
    <header class="svc-head">
      <div>
        <h2 class="svc-heading">{{ text.title }}</h2>
        <p class="svc-sub">{{ describeProbe(probe) }}</p>
      </div>
      <span v-if="loading && checks.length" class="spinner-border spinner-border-sm" role="status"><span class="visually-hidden">Refreshing…</span></span>
    </header>

    <StateBlock
      v-if="notShared" compact icon="bi-lock" title="SNMP results aren't shared"
      message="Sign in to see what this device reports."
    />
    <StateBlock v-else-if="loading && !checks.length" compact kind="loading" title="Loading results…" />
    <StateBlock
      v-else-if="failed" compact kind="error" title="Couldn't load the results"
      message="Check your connection and try again." action-label="Try again" @action="emit('retry')"
    />
    <StateBlock
      v-else-if="!latest" compact icon="bi-clock-history" title="No results in this time range"
      :message="probe.enabled === false ? 'This probe is turned off.' : 'Pick a longer range, or check that the agent is online.'"
    />

    <template v-else>
      <VerdictBanner
        class="svc-verdict" :status="answer.status" :headline="answer.headline" :detail="answer.detail"
        :context="describeRange(timeRange)"
      />
      <dl class="svc-tiles">
        <div class="svc-tile">
          <dt>Latest result</dt>
          <dd :class="`svc-${latest.verdict}`"><i class="bi" :class="VERDICT[latest.verdict].icon" aria-hidden="true"></i> {{ latest.label }}</dd>
          <dd class="svc-note" :title="fullDate(latest.at)">{{ timeAgo(latest.at) }}</dd>
        </div>
        <div class="svc-tile">
          <dt>Success rate</dt>
          <dd>{{ formatPct(summary.successPct) }}</dd>
          <dd class="svc-note">{{ summary.failed.toLocaleString() }} of {{ summary.total.toLocaleString() }} failed</dd>
        </div>
        <div class="svc-tile">
          <dt>Average {{ text.time.toLowerCase() }}</dt>
          <dd>{{ formatMs(summary.avgMs) }}</dd>
          <dd class="svc-note">successful checks</dd>
        </div>
        <div class="svc-tile">
          <dt>95th percentile</dt>
          <dd>{{ formatMs(summary.p95Ms) }}</dd>
          <dd class="svc-note">95% were this fast or faster</dd>
        </div>
      </dl>
      <p v-if="limited" class="svc-limit"><i class="bi bi-info-circle" aria-hidden="true"></i> Showing the latest {{ checks.length.toLocaleString() }} checks. Pick a shorter range to see older ones.</p>

      <div ref="el" class="svc-chart" role="img" :aria-label="`${text.time} over the selected time range`"></div>

      <template v-if="device">
        <div class="svc-listhead">
          <h3 class="svc-heading svc-heading--sm">Latest values</h3>
          <span class="svc-asof" :title="fullDate(device.at)">{{ timeAgo(device.at) }}</span>
        </div>
        <div class="svc-scroll svc-values" tabindex="0" role="region" aria-label="Latest values">
          <table class="svc-table">
            <thead><tr><th scope="col">Name</th><th scope="col">Value</th><th scope="col" class="svc-oidcol">OID</th></tr></thead>
            <tbody>
              <tr v-for="(v, i) in device.values" :key="`${v.oid}-${i}`">
                <td class="svc-name">{{ v.label }}</td>
                <td class="svc-value" :class="{ 'svc-missing': !v.found }">{{ v.value }}</td>
                <td class="svc-oid svc-oidcol">{{ v.oid }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>

      <div class="svc-listhead">
        <h3 class="svc-heading svc-heading--sm">Checks</h3>
        <label v-if="problems" class="svc-filter">
          <input v-model="onlyFailed" type="checkbox"> Only problems ({{ problems.toLocaleString() }})
        </label>
      </div>
      <div class="svc-scroll">
        <table class="svc-table">
          <thead>
            <tr><th scope="col">Time</th><th scope="col">Result</th><th scope="col" class="svc-num">{{ text.time }}</th><th scope="col">Details</th><th scope="col"><span class="visually-hidden">More</span></th></tr>
          </thead>
          <tbody>
            <template v-for="c in listed.slice(0, shown)" :key="c.key">
              <tr>
                <td class="svc-nowrap">{{ fullDate(c.at) }}</td>
                <td class="svc-nowrap" :class="`svc-${c.verdict}`">
                  <i class="bi" :class="VERDICT[c.verdict].icon" aria-hidden="true"></i> {{ c.label }}
                  <span class="visually-hidden">({{ VERDICT[c.verdict].text }})</span>
                </td>
                <td class="svc-num">{{ formatMs(c.ms) }}</td>
                <td class="svc-detail" :title="c.detail">{{ c.detail }}</td>
                <td class="svc-num">
                  <button
                    type="button" class="svc-more" :aria-expanded="open === c.key" :aria-label="`Details for ${fullDate(c.at)}`"
                    @click="open = open === c.key ? null : c.key"
                  ><i class="bi" :class="open === c.key ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true"></i></button>
                </td>
              </tr>
              <tr v-if="open === c.key" class="svc-open">
                <td colspan="5">
                  <p v-if="c.verdict === 'fail'" class="svc-full">{{ c.detail }}</p>
                  <dl class="svc-facts">
                    <div v-for="(f, i) in c.facts" :key="i"><dt>{{ f.label }}</dt><dd>{{ f.value }}</dd></div>
                  </dl>
                  <pre v-if="c.raw && !(publicView && probe.type === 'HTTP')" class="svc-raw">{{ c.raw }}</pre>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
      <button v-if="listed.length > shown" type="button" class="btn btn-sm btn-outline-secondary svc-showmore" @click="shown += 50">
        Show more ({{ (listed.length - shown).toLocaleString() }} left)
      </button>
    </template>
  </section>
</template>

<style scoped>
/* Sits inside the results card, so it takes the inset surface rather than a second card. */
.svc-verdict { background: var(--nw-surface-sunken); }
/* !important: custom.css forces the colour of every dark table cell. */
/* `.svc` is repeated where custom.css's dark rules for bare tags would win. */
.svc { background: var(--nw-surface); border: 1px solid var(--nw-border); border-radius: var(--nw-radius); padding: 1.25rem; margin-bottom: 1rem; color: var(--nw-text); }
.svc-head, .svc-listhead { display: flex; justify-content: space-between; align-items: flex-start; gap: 1rem; }
.svc .svc-heading { font-size: 1rem; font-weight: 600; margin: 0; color: var(--nw-text); }
.svc .svc-heading--sm { font-size: 0.9rem; }
:root .svc .svc-sub { margin: 0.125rem 0 1rem; font-size: 0.85rem; color: var(--nw-text-muted); overflow-wrap: anywhere; }

.svc-tiles { display: grid; grid-template-columns: repeat(auto-fit, minmax(10rem, 1fr)); gap: 0.75rem; margin: 0 0 1rem; }
.svc-tile { padding: 0.75rem 1rem; border: 1px solid var(--nw-border); border-radius: var(--nw-radius); background: var(--nw-surface-sunken); min-width: 0; }
.svc-tile dt { font-size: 0.75rem; font-weight: 500; color: var(--nw-text-muted); }
.svc-tile dd { margin: 0.125rem 0 0; font-size: 1.25rem; font-weight: 600; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.svc-tile .svc-note { font-size: 0.75rem; font-weight: 400; color: var(--nw-text-muted); }
:root .svc .svc-limit { font-size: 0.8rem; color: var(--nw-text-muted); margin: 0 0 0.5rem; }

:root .svc .svc-ok { color: var(--nw-status-healthy-fg) !important; }
:root .svc .svc-warn { color: var(--nw-status-degraded-fg) !important; }
:root .svc .svc-fail { color: var(--nw-status-critical-fg) !important; }

.svc-chart { min-height: 260px; }
.svc-listhead { align-items: center; margin: 0.75rem 0 0.5rem; }
.svc-filter { display: flex; align-items: center; gap: 0.375rem; font-size: 0.85rem; color: var(--nw-text-muted); cursor: pointer; }

.svc-scroll { overflow-x: auto; }
.svc-asof { font-size: 0.85rem; color: var(--nw-text-muted); }
.svc-values { max-height: 24rem; overflow-y: auto; margin-bottom: 1.25rem; }
.svc-values:focus-visible { outline: none; box-shadow: var(--nw-focus-ring); }
.svc-value { overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.svc-oid { font-family: var(--nw-font-mono); font-size: 0.75rem; }
:root .svc .svc-missing, :root .svc .svc-oid { color: var(--nw-text-muted) !important; }
.svc-table { width: 100%; font-size: 0.85rem; border-collapse: collapse; }
.svc-table th { text-align: left; font-size: 0.75rem; font-weight: 500; color: var(--nw-text-muted); padding: 0.5rem; border-bottom: 1px solid var(--nw-border); white-space: nowrap; }
.svc-table td { padding: 0.5rem; border-bottom: 1px solid var(--nw-border); vertical-align: middle; }
.svc-table .svc-num { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
.svc-nowrap { white-space: nowrap; }
.svc-detail { max-width: 0; width: 60%; min-width: 12rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.svc-more { border: 0; background: none; color: var(--nw-text-muted); padding: 0.25rem 0.5rem; border-radius: var(--nw-radius-sm); }
.svc-more:hover { background: var(--nw-surface-hover); color: var(--nw-text); }
.svc-more:focus-visible { outline: none; box-shadow: var(--nw-focus-ring); }

.svc-open td { background: var(--nw-surface-sunken); padding: 1rem; }
:root .svc .svc-full { margin: 0 0 0.75rem; color: var(--nw-text); overflow-wrap: anywhere; }
.svc-facts { display: grid; grid-template-columns: repeat(auto-fill, minmax(14rem, 1fr)); gap: 0.75rem; margin: 0; }
.svc-facts dt { font-size: 0.75rem; font-weight: 500; color: var(--nw-text-muted); }
.svc-facts dd { margin: 0; overflow-wrap: anywhere; }
.svc-raw { margin: 0.75rem 0 0; padding: 0.75rem; max-height: 16rem; overflow: auto; font-family: var(--nw-font-mono); font-size: 0.75rem; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--nw-text); background: var(--nw-surface); border: 1px solid var(--nw-border); border-radius: var(--nw-radius-sm); }
.svc-showmore { margin-top: 0.75rem; }

@media (max-width: 575.98px) {
  .svc-tiles { grid-template-columns: 1fr 1fr; }
  .svc-tile dd { font-size: 1.05rem; }
  /* The expanded row carries the details. */
  .svc-table th:nth-child(4), .svc-detail { display: none; }
  /* Values need the room; unknown OIDs are already the name. */
  .svc-oidcol { display: none; }
  .svc-name { width: 40%; overflow-wrap: anywhere; }
  .svc-table td.svc-nowrap { white-space: normal; }
  .svc-facts { grid-template-columns: 1fr 1fr; }
}
</style>
