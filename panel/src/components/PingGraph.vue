<template>
  <div class="latency-graph-container">
    <!-- Statistics Summary -->
    <div class="stats-row" v-if="statistics">
      <div class="stat-card" :class="'status-' + getLatencyClass(statistics.current)">
        <div class="stat-icon">⚡</div>
        <div class="stat-content">
          <div class="stat-label">Current</div>
          <div class="stat-value" :class="getLatencyClass(statistics.current)">
            {{ statistics.current.toFixed(1) }} ms
          </div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon">📊</div>
        <div class="stat-content">
          <div class="stat-label">Average</div>
          <div class="stat-value">{{ statistics.average.toFixed(1) }} ms</div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon">↕️</div>
        <div class="stat-content">
          <div class="stat-label">Range</div>
          <div class="stat-value">{{ statistics.min.toFixed(1) }} – {{ statistics.max.toFixed(1) }} ms</div>
        </div>
      </div>
      <div class="stat-card" :class="'status-' + getLatencyClass(statistics.p95)">
        <div class="stat-icon">📈</div>
        <div class="stat-content">
          <div class="stat-label">P95</div>
          <div class="stat-value" :class="getLatencyClass(statistics.p95)">
            {{ statistics.p95.toFixed(1) }} ms
          </div>
        </div>
      </div>
      <div class="stat-card" :class="'status-' + getPacketLossClass(statistics.avgPacketLoss)">
        <div class="stat-icon">📦</div>
        <div class="stat-content">
          <div class="stat-label">Packet Loss</div>
          <div class="stat-value" :class="getPacketLossClass(statistics.avgPacketLoss)">
            {{ statistics.avgPacketLoss.toFixed(1) }}%
          </div>
        </div>
      </div>
      <div class="stat-card">
        <div class="stat-icon">〰️</div>
        <div class="stat-content">
          <div class="stat-label">Jitter</div>
          <div class="stat-value">{{ statistics.jitter.toFixed(1) }} ms</div>
        </div>
      </div>
      <div class="stat-card" :class="'status-' + statistics.mosQuality">
        <div class="stat-icon">🎙️</div>
        <div class="stat-content">
          <div class="stat-label">Voice Quality (MOS)</div>
          <div class="stat-value" :class="'mos-' + statistics.mosQuality">
            {{ statistics.mos.toFixed(2) }}
            <span class="quality-badge" :class="'badge-' + statistics.mosQuality">{{ statistics.mosQualityLabel }}</span>
          </div>
        </div>
      </div>
    </div>

    <!-- Chart Container -->
    <div id="latencyGraph" ref="latencyGraph"></div>

    <!-- Controls Row -->
    <div class="controls-row">
      <!-- Time Range Selector -->
<!--      <div class="time-range-selector">
        <button
          v-for="range in timeRanges"
          :key="range.value"
          :class="['time-btn', { active: selectedRange === range.value }]"
          @click="setTimeRange(range.value)">
          {{ range.label }}
        </button>tt
      </div>-->

      <!-- Annotation Toggle -->
      <div class="annotation-toggle">
        <label class="toggle-label">
          <input
            type="checkbox"
            v-model="showAnnotations"
            @change="toggleAnnotations"
            class="toggle-input"
          />
          <span class="toggle-switch"></span>
          <span class="toggle-text">Show All Annotations</span>
        </label>
      </div>
    </div>
  </div>
</template>

<script lang="ts">
import { onMounted, onUnmounted, ref, watch, computed, defineComponent } from 'vue';
import ApexCharts from 'apexcharts'
import type { PropType } from 'vue';
import type { PingResult } from '@/types';
import { themeService } from '@/services/themeService';
import { calculateMOS, getMosQualityLabel } from '@/utils/mos';

const NS_TO_MS = 1e-6;

function toMs(ns: number): number {
  return ns * NS_TO_MS;
}

function ts(d: PingResult): number {
  return new Date(d.stop_timestamp).getTime();
}

/** Maximum points drawn per series; more than this is bucketed. */
const MAX_CHART_POINTS = 500;

/**
 * Downsample to at most `maxPoints` time buckets while preserving the
 * envelope: each bucket keeps the lowest min RTT, the mean avg RTT, the
 * highest max RTT and the highest packet loss. Taking every Nth row (the
 * previous approach) silently dropped latency spikes and loss events.
 * `sorted` must be in ascending time order.
 */
function bucketPingResults(sorted: PingResult[], maxPoints: number): PingResult[] {
  if (sorted.length <= maxPoints) return sorted;
  const t0 = ts(sorted[0]);
  const span = Math.max(1, ts(sorted[sorted.length - 1]) - t0);
  const width = span / maxPoints;
  const out: PingResult[] = [];
  let cur: PingResult | null = null;
  let curIdx = -1;
  let avgSum = 0;
  let n = 0;
  const flush = () => {
    if (cur && n > 0) out.push({ ...cur, avg_rtt: avgSum / n });
  };
  for (const d of sorted) {
    const idx = Math.min(maxPoints - 1, Math.floor((ts(d) - t0) / width));
    if (idx !== curIdx) {
      flush();
      curIdx = idx;
      cur = { ...d };
      avgSum = 0;
      n = 0;
    }
    const c = cur!;
    if (d.min_rtt > 0 && (c.min_rtt <= 0 || d.min_rtt < c.min_rtt)) c.min_rtt = d.min_rtt;
    if (d.max_rtt > c.max_rtt) c.max_rtt = d.max_rtt;
    const loss = Number(d.packet_loss) || 0;
    if (loss > (Number(c.packet_loss) || 0)) c.packet_loss = loss;
    // Keep the bucket's latest timestamp so the x position tracks real data.
    c.stop_timestamp = d.stop_timestamp;
    avgSum += d.avg_rtt;
    n++;
  }
  flush();
  return out;
}

export default defineComponent({
  name: 'LatencyGraph',
  props: {
    pingResults: {
      type: Array as PropType<PingResult[]>,
      required: true
    },
    intervalSec: {
      type: Number,
      default: 60 // Default to 60 seconds if not provided
    },
    aggregationBucketSec: {
      type: Number,
      default: 0 // 0 means no aggregation, use intervalSec
    },
    // Pass current time range so we can emit changes for data reload
    currentTimeRange: {
      type: Array as PropType<[Date, Date] | null>,
      default: null
    }
  },
  emits: ['time-range-change'],
  setup(props, { emit }) {
    const latencyGraph = ref<HTMLElement | null>(null);
    const chart = ref<ApexCharts | null>(null);
    const selectedRange = ref<'all' | '1h' | '6h' | '24h' | '7d'>('all');
    const showAnnotations = ref(true);
    const isDark = ref(themeService.getTheme() === 'dark');
    let themeUnsubscribe: (() => void) | null = null;

    // Calculate the maximum allowed gap dynamically
    // When aggregated, use the bucket size; otherwise use probe interval
    // Use 3x the interval to allow for some variance without breaking lines
    const maxAllowedGap = computed(() => {
      // If aggregation bucket is specified and > 0, use it as the basis
      // Otherwise fall back to probe interval
      const baseIntervalSec = props.aggregationBucketSec > 0 
        ? props.aggregationBucketSec 
        : (props.intervalSec || 60);
      
      const intervalMs = baseIntervalSec * 1000;
      // For aggregated data, allow 3x the bucket size for gaps
      // Minimum gap is 3 minutes for safety
      return Math.max(intervalMs * 3, 180000);
    });

    const timeRanges = [
      { label: '1H', value: '1h' as const },
      { label: '6H', value: '6h' as const },
      { label: '24H', value: '24h' as const },
      { label: '7D', value: '7d' as const },
      { label: 'All', value: 'all' as const }
    ];

    // Calculate statistics (from payload.*)
    const statistics = computed(() => {
      const rows = props.pingResults ?? [];
      if (rows.length === 0) return null;

      // Most recent entry by timestamp (linear scan, no sort)
      let mostRecent = rows[0];
      let mostRecentTs = ts(rows[0]);
      for (const r of rows) {
        const t = ts(r);
        if (t > mostRecentTs) { mostRecent = r; mostRecentTs = t; }
      }
      const currentLatency = mostRecent ? toMs(mostRecent.avg_rtt) : 0;

      const avgRtts = rows.map(d => toMs(d.avg_rtt)).sort((a, b) => a - b);
      // Loop rather than Math.min(...arr): spreading large arrays overflows the call stack
      let minRtt = Infinity;
      let maxRtt = -Infinity;
      for (const d of rows) {
        const lo = toMs(d.min_rtt);
        const hi = toMs(d.max_rtt);
        if (lo < minRtt) minRtt = lo;
        if (hi > maxRtt) maxRtt = hi;
      }
      const packetLosses = rows.map(d => Number(d.packet_loss) || 0);
      const jitter = rows.reduce((sum, d) => sum + toMs(d.std_dev_rtt), 0) / rows.length;
      
      // Calculate percentiles for better insights
      const p50Idx = Math.floor(avgRtts.length * 0.5);
      const p95Idx = Math.floor(avgRtts.length * 0.95);
      const p99Idx = Math.floor(avgRtts.length * 0.99);
      
      // Total packets for context
      const totalSent = rows.reduce((sum, d) => sum + (d.packets_sent || 0), 0);
      const totalRecv = rows.reduce((sum, d) => sum + (d.packets_recv || 0), 0);
      
      // Calculate average latency and packet loss for MOS
      const avgLatency = avgRtts.reduce((a, b) => a + b, 0) / avgRtts.length;
      const avgPacketLoss = packetLosses.reduce((a, b) => a + b, 0) / packetLosses.length;
      
      // Calculate MOS using ITU-T G.107 E-Model
      const mosResult = calculateMOS(avgLatency, jitter, avgPacketLoss);

      return {
        current: currentLatency,
        average: avgLatency,
        min: minRtt,
        max: maxRtt,
        p50: avgRtts[p50Idx] || 0,
        p95: avgRtts[p95Idx] || 0,
        p99: avgRtts[p99Idx] || 0,
        avgPacketLoss,
        jitter,
        totalSent,
        totalRecv,
        samples: rows.length,
        mos: mosResult.mos,
        mosQuality: mosResult.quality,
        mosQualityLabel: getMosQualityLabel(mosResult.quality)
      };
    });

    // Calculate last hour statistics
    const lastHourStats = computed(() => {
      const rows = props.pingResults ?? [];
      if (rows.length === 0) return null;
      
      const oneHourAgo = Date.now() - (60 * 60 * 1000);
      const lastHourData = rows.filter(d => 
        new Date(d.stop_timestamp).getTime() > oneHourAgo
      );
      
      if (lastHourData.length === 0) return null;
      
      const avgLatency = lastHourData.reduce((sum, d) => sum + toMs(d.avg_rtt), 0) / lastHourData.length;
      const avgJitter = lastHourData.reduce((sum, d) => sum + toMs(d.std_dev_rtt), 0) / lastHourData.length;
      const avgLoss = lastHourData.reduce((sum, d) => sum + (Number(d.packet_loss) || 0), 0) / lastHourData.length;
      
      const mosResult = calculateMOS(avgLatency, avgJitter, avgLoss);
      
      return {
        avgLatency,
        avgJitter,
        avgLoss,
        avgMos: mosResult.mos,
        mosQuality: mosResult.quality,
        mosQualityLabel: getMosQualityLabel(mosResult.quality),
        sampleCount: lastHourData.length
      };
    });

    const getLatencyClass = (latency: number) => {
      if (latency < 50) return 'good';
      if (latency < 150) return 'fair';
      if (latency < 300) return 'poor';
      return 'critical';
    };

    const getPacketLossClass = (loss: number) => {
      if (loss < 1) return 'good';
      if (loss < 5) return 'fair';
      if (loss < 10) return 'poor';
      return 'critical';
    };

    const setTimeRange = (range: 'all' | '1h' | '6h' | '24h' | '7d') => {
      selectedRange.value = range;
      drawGraph();
    };

    const toggleAnnotations = () => {
      if (chart.value) drawGraph();
    };

    const filterDataByTimeRange = (data: PingResult[]) => {
      if (selectedRange.value === 'all') return data;

      const now = Date.now();
      const ranges: Record<typeof selectedRange.value, number> = {
        '1h': 60 * 60 * 1000,
        '6h': 6 * 60 * 60 * 1000,
        '24h': 24 * 60 * 60 * 1000,
        '7d': 7 * 24 * 60 * 60 * 1000,
        'all': Number.POSITIVE_INFINITY
      };

      const cutoff = now - ranges[selectedRange.value];
      return data.filter(d => ts(d) > cutoff);
    };

    function createChartOptions(data: PingResult[], showAll: boolean, darkMode: boolean = false): ApexCharts.ApexOptions {
      // Theme-aware color definitions
      const colors = darkMode ? {
        foreColor: '#e5e7eb',
        labelColor: '#9ca3af',
        gridColor: '#374151',
        axisBorder: '#4b5563',
        tooltipTheme: 'dark' as const
      } : {
        foreColor: '#374151',
        labelColor: '#6b7280',
        gridColor: '#e5e7eb',
        axisBorder: '#e5e7eb',
        tooltipTheme: 'light' as const
      };
      // Sort once with precomputed timestamps (not a Date parse per comparison)
      const sortedData = data
        .map(d => ({ d, t: ts(d) }))
        .sort((a, b) => a.t - b.t)
        .map(x => x.d);

      // Downsample without losing spikes / loss events
      const decimated = bucketPingResults(sortedData, MAX_CHART_POINTS);
      // When bucketed, adjacent points can be a whole bucket apart; don't
      // mistake that spacing for a data gap.
      let gapThreshold = maxAllowedGap.value;
      if (decimated.length < sortedData.length && sortedData.length > 1) {
        const span = ts(sortedData[sortedData.length - 1]) - ts(sortedData[0]);
        gapThreshold = Math.max(gapThreshold, 3 * span / MAX_CHART_POINTS);
      }

      // Build series with gap detection - insert nulls to break lines at gaps
      const buildSeriesData = (getValue: (d: PingResult) => number) => {
        const result: { x: number; y: number | null }[] = [];
        decimated.forEach((d, i) => {
          if (i > 0) {
            const gap = ts(d) - ts(decimated[i - 1]);
            if (gap > gapThreshold) {
              // Insert null to break the line
              result.push({ x: ts(decimated[i - 1]) + 1, y: null });
            }
          }
          result.push({ x: ts(d), y: getValue(d) });
        });
        return result;
      };

      // Build series - explicitly assign yAxisIndex to ensure correct axis alignment
      const series: ApexCharts.ApexOptions['series'] = [
        {
          name: 'Min RTT',
          type: 'line',
          data: buildSeriesData(d => toMs(d.min_rtt))
        },
        {
          name: 'Avg RTT',
          type: 'line',
          data: buildSeriesData(d => toMs(d.avg_rtt))
        },
        {
          name: 'Max RTT',
          type: 'line',
          data: buildSeriesData(d => toMs(d.max_rtt))
        },
        {
          name: 'Packet Loss',
          type: 'area',
          data: buildSeriesData(d => Number(d.packet_loss) || 0),
        } as any
      ];

      // Explicitly assign yAxisIndex - RTT series use axis 0, Packet Loss uses axis 1
      (series![0] as any).yAxisIndex = 0;
      (series![1] as any).yAxisIndex = 0;
      (series![2] as any).yAxisIndex = 0;
      (series![3] as any).yAxisIndex = 1;

      // Annotations (only for anomalies, gaps are handled by null values in series data)
      const annotations: ApexCharts.ApexAnnotations = {
        xaxis: [],
        yaxis: [],
        points: []
      };

      // Y-axis scaling - include ALL RTT values (min, avg, max) to prevent overflow
      // Use 95th percentile of max RTT with 20% headroom, round to nice number
      const allRttVals = decimated.flatMap(d => [toMs(d.min_rtt), toMs(d.avg_rtt), toMs(d.max_rtt)]).filter(v => v > 0).sort((a, b) => a - b);
      const p95Max = allRttVals.length ? allRttVals[Math.floor(allRttVals.length * 0.95)] : 100;
      const actualMax = allRttVals.length ? allRttVals[allRttVals.length - 1] : 100;
      // Use whichever is larger: p95 with headroom, or actual max (to never cut off data)
      const rawMax = Math.max(p95Max * 1.2, actualMax * 1.05);
      // Round up to nice intervals: <100→10s, <500→50s, <1000→100s, else 500s
      const yMax = rawMax < 100 ? Math.ceil(rawMax / 10) * 10 :
                   rawMax < 500 ? Math.ceil(rawMax / 50) * 50 :
                   rawMax < 1000 ? Math.ceil(rawMax / 100) * 100 :
                   Math.ceil(rawMax / 500) * 500;

      if (showAll) {
        const anomalyThreshold = 300; // ms
        // Group consecutive anomalies into regions instead of individual markers
        let currentRegion: { start: number; end: number } | null = null;
        
        decimated.forEach((d, i) => {
          const avgMs = toMs(d.avg_rtt);
          const maxMs = toMs(d.max_rtt);
          const isAnomaly = avgMs > anomalyThreshold || maxMs > anomalyThreshold;
          
          if (isAnomaly) {
            const timestamp = ts(d);
            if (!currentRegion) {
              currentRegion = { start: timestamp, end: timestamp };
            } else {
              currentRegion.end = timestamp;
            }
          } else if (currentRegion) {
            // End of anomaly region - add subtle shaded annotation
            annotations.xaxis!.push({
              x: currentRegion.start,
              x2: currentRegion.end,
              fillColor: '#fecaca',
              borderColor: '#ef4444',
              opacity: 0.15,
              strokeDashArray: 0
            } as any);
            currentRegion = null;
          }
        });
        
        // Handle final region if data ends with anomaly
        if (currentRegion) {
          annotations.xaxis!.push({
            x: currentRegion.start,
            x2: currentRegion.end,
            fillColor: '#fecaca',
            borderColor: '#ef4444',
            opacity: 0.15,
            strokeDashArray: 0
          } as any);
        }
      }

      return {
        series,
        chart: {
          height: 380,
          type: 'line',
          background: 'transparent',
          foreColor: colors.foreColor,
          fontFamily: 'Inter, system-ui, sans-serif',
          animations: {
            // Animating hundreds of points per series is the slowest part of
            // a redraw; only animate small series, and never on data updates.
            enabled: decimated.length <= 150,
            easing: 'easeinout',
            speed: 400,
            animateGradually: { enabled: false },
            dynamicAnimation: { enabled: false }
          },
          zoom: { type: 'x', enabled: true, autoScaleYaxis: false, allowMouseWheelZoom: false },
          toolbar: {
            show: true,
            offsetX: -5,
            offsetY: -5,
            tools: { download: true, selection: true, zoom: true, zoomin: true, zoomout: true, pan: true, reset: true },
            autoSelected: 'zoom'
          },
          dropShadow: { enabled: false },
          events: {
            // Emit time range change when user zooms in/out
            zoomed: (chartContext: any, { xaxis }: any) => {
              if (xaxis && xaxis.min && xaxis.max) {
                const newFrom = new Date(xaxis.min);
                const newTo = new Date(xaxis.max);
                console.debug('[PingGraph] Zoomed to:', newFrom.toISOString(), '->', newTo.toISOString());
                emit('time-range-change', [newFrom, newTo]);
              }
            },
            // Emit original time range when user resets zoom
            beforeResetZoom: () => {
              if (props.currentTimeRange && props.currentTimeRange.length === 2) {
                console.debug('[PingGraph] Reset zoom, restoring original range');
                emit('time-range-change', props.currentTimeRange);
              }
              return undefined; // Allow default behavior
            }
          }
        },
        colors: ['#10b981', '#3b82f6', '#f97316', '#fbbf24'],
        stroke: { width: [2, 3, 2, 2], curve: 'smooth', dashArray: [0, 0, 0, 0] },
        fill: {
          type: ['solid', 'solid', 'solid', 'gradient'],
          gradient: { shadeIntensity: 0.8, opacityFrom: 0.35, opacityTo: 0.05, stops: [0, 95, 100] }
        },
        markers: { size: [0, 0, 0, 0], strokeWidth: 0, hover: { sizeOffset: 3 } },
        xaxis: {
          type: 'datetime',
          labels: { style: { colors: colors.labelColor, fontSize: '12px' }, datetimeUTC: false },
          axisBorder: { color: colors.axisBorder },
          axisTicks: { color: colors.axisBorder }
        },
        yaxis: [
          {
            seriesName: 'Min RTT',
            title: { text: 'Round Trip Time (ms)', style: { color: colors.foreColor, fontSize: '14px', fontWeight: 600 } },
            min: 0,
            max: yMax,
            tickAmount: 8,
            labels: { style: { colors: colors.labelColor, fontSize: '12px' }, formatter: (v: number) => v.toFixed(0) }
          },
          {
            seriesName: 'Avg RTT',
            show: false,  // Hide duplicate axis
            min: 0,
            max: yMax,
            labels: { show: false }
          },
          {
            seriesName: 'Max RTT',
            show: false,  // Hide duplicate axis
            min: 0,
            max: yMax,
            labels: { show: false }
          },
          {
            seriesName: 'Packet Loss',
            opposite: true,
            title: { text: 'Packet Loss (%)', style: { color: colors.foreColor, fontSize: '14px', fontWeight: 600} },
            min: 0,
            max: 100,
            tickAmount: 5,
            labels: { style: { colors: colors.labelColor, fontSize: '12px' }, formatter: (v: number) => `${v.toFixed(0)}%` }
          }
        ],
        tooltip: {
          enabled: true,
          shared: true,
          intersect: false,
          theme: colors.tooltipTheme,
          x: { format: 'dd MMM HH:mm:ss' },
          y: {
            formatter: (y: number, { seriesIndex }: { seriesIndex: number }) =>
                typeof y !== 'undefined' ? (seriesIndex <= 2 ? `${y.toFixed(1)} ms` : `${y.toFixed(1)}%`) : y
          },
          custom: function({ series, seriesIndex, dataPointIndex, w }: any) {
            const timestamp = w.config.series[0].data[dataPointIndex]?.x;
            const date = timestamp ? new Date(timestamp) : new Date();
            let html = '<div class="custom-tooltip">';
            html += `<div class="tooltip-title">${date.toLocaleString()}</div>`;
            html += '<div class="tooltip-body">';
            w.config.series.forEach((s: any, idx: number) => {
              const value = series[idx][dataPointIndex];
              if (value === null || value === undefined) return;
              const color = w.config.colors[idx];
              const name = s.name;
              const formattedValue = idx <= 2 ? `${Number(value).toFixed(1)} ms` : `${Number(value).toFixed(1)}%`;
              html += `
                <div class="tooltip-series">
                  <span class="tooltip-marker" style="background-color: ${color}"></span>
                  <span class="tooltip-label">${name}:</span>
                  <span class="tooltip-value">${formattedValue}</span>
                </div>`;
            });
            html += '</div></div>';
            return html;
          }
        },
        legend: {
          show: true,
          position: 'top',
          horizontalAlign: 'right',
          floating: true,
          offsetY: -25,
          offsetX: -5,
          markers: { width: 12, height: 12, radius: 12 },
          itemMargin: { horizontal: 10 }
        },
        grid: {
          borderColor: colors.gridColor,
          strokeDashArray: 0,
          xaxis: { lines: { show: true } },
          yaxis: { lines: { show: true } },
          padding: { top: 0, right: 0, bottom: 0, left: 0 }
        },
        annotations
      };
    }

    const drawGraph = () => {
      if (!latencyGraph.value || !props.pingResults?.length) return;

      const filtered = filterDataByTimeRange(props.pingResults);
      const options = createChartOptions(filtered, showAnnotations.value, isDark.value);

      if (chart.value) {
        chart.value.updateOptions(options as ApexCharts.ApexOptions, false, true);
      } else {
        chart.value = new ApexCharts(latencyGraph.value, options);
        chart.value.render();
      }
    };

    // Coalesce redraw requests (live updates, theme, range) into one per frame
    let drawFrame = 0;
    const scheduleDraw = () => {
      if (drawFrame) return;
      drawFrame = requestAnimationFrame(() => {
        drawFrame = 0;
        drawGraph();
      });
    };

    let resizeTimer: ReturnType<typeof setTimeout> | null = null;
    const resizeListener = () => {
      if (resizeTimer) clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        resizeTimer = null;
        if (chart.value) chart.value.updateOptions({}, false, true);
      }, 150);
    };

    onMounted(() => {
      drawGraph();
      window.addEventListener('resize', resizeListener);
      // Subscribe to theme changes
      themeUnsubscribe = themeService.onThemeChange((theme) => {
        isDark.value = theme === 'dark';
        drawGraph();
      });
    });

    onUnmounted(() => {
      cancelAnimationFrame(drawFrame);
      if (resizeTimer) clearTimeout(resizeTimer);
      window.removeEventListener('resize', resizeListener);
      if (themeUnsubscribe) themeUnsubscribe();
      if (chart.value) {
        chart.value.destroy();
        chart.value = null;
      }
    });

    // Rows are appended or the array is replaced; they aren't edited in
    // place. Watching identity + length avoids deep-traversing every row on
    // each change, and redraws are coalesced to one per frame.
    watch(() => [props.pingResults, props.pingResults?.length], scheduleDraw);

    return {
      latencyGraph,
      statistics,
      lastHourStats,
      getLatencyClass,
      getPacketLossClass,
      timeRanges,
      selectedRange,
      setTimeRange,
      showAnnotations,
      toggleAnnotations
    };
  },
});
</script>

<style scoped>
.latency-graph-container {
  background: white;
  border-radius: 12px;
  padding: 1.25rem;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}

.stats-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 0.75rem;
  margin-bottom: 1.25rem;
}

.stat-card {
  background: linear-gradient(135deg, #f9fafb 0%, #f3f4f6 100%);
  border: 1px solid #e5e7eb;
  border-radius: 10px;
  padding: 0.875rem;
  display: flex;
  align-items: center;
  gap: 0.75rem;
  transition: transform 0.15s ease, box-shadow 0.15s ease;
}

.stat-card:hover {
  transform: translateY(-1px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
}

.stat-icon {
  font-size: 1.25rem;
  flex-shrink: 0;
}

.stat-content {
  flex: 1;
  min-width: 0;
}

.stat-label {
  font-size: 0.7rem;
  color: #6b7280;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  margin-bottom: 0.125rem;
}

.stat-value {
  font-size: 1.1rem;
  font-weight: 600;
  color: #1f2937;
  line-height: 1.3;
  /* Wrap long values (e.g. a range) rather than truncating them. Explicit,
     because Agent.vue's unscoped .stat-value sets nowrap + ellipsis. */
  white-space: normal;
  overflow: visible;
  text-overflow: clip;
}

/* Status-based card backgrounds */
.stat-card.status-good {
  background: linear-gradient(135deg, #ecfdf5 0%, #d1fae5 100%);
  border-color: #a7f3d0;
}

.stat-card.status-fair {
  background: linear-gradient(135deg, #eff6ff 0%, #dbeafe 100%);
  border-color: #bfdbfe;
}

.stat-card.status-poor {
  background: linear-gradient(135deg, #fffbeb 0%, #fef3c7 100%);
  border-color: #fde68a;
}

.stat-card.status-critical {
  background: linear-gradient(135deg, #fef2f2 0%, #fee2e2 100%);
  border-color: #fecaca;
}

.stat-value.good {
  color: #059669;
}

.stat-value.fair {
  color: #2563eb;
}

.stat-value.poor {
  color: #d97706;
}

.stat-value.critical {
  color: #dc2626;
}

/* MOS Quality Colors */
.stat-value.mos-excellent {
  color: #10b981;
}

.stat-value.mos-good {
  color: #3b82f6;
}

.stat-value.mos-fair {
  color: #eab308;
}

.stat-value.mos-poor {
  color: #f97316;
}

.stat-value.mos-bad {
  color: #ef4444;
}

/* Status-based card backgrounds for MOS */
.stat-card.status-excellent {
  background: linear-gradient(135deg, #ecfdf5 0%, #d1fae5 100%);
  border-color: #a7f3d0;
}

.stat-card.status-good {
  background: linear-gradient(135deg, #eff6ff 0%, #dbeafe 100%);
  border-color: #bfdbfe;
}

.stat-card.status-fair {
  background: linear-gradient(135deg, #fefce8 0%, #fef9c3 100%);
  border-color: #fde047;
}

.stat-card.status-poor {
  background: linear-gradient(135deg, #fff7ed 0%, #ffedd5 100%);
  border-color: #fed7aa;
}

.stat-card.status-bad {
  background: linear-gradient(135deg, #fef2f2 0%, #fee2e2 100%);
  border-color: #fecaca;
}

/* Quality Badge */
.quality-badge {
  font-size: 0.6rem;
  font-weight: 500;
  padding: 0.125rem 0.375rem;
  border-radius: 4px;
  margin-left: 0.375rem;
  display: inline-block;
  white-space: nowrap;
  vertical-align: middle;
  text-transform: uppercase;
  letter-spacing: 0.025em;
}

.badge-excellent {
  background-color: #d1fae5;
  color: #065f46;
}

.badge-good {
  background-color: #dbeafe;
  color: #1e40af;
}

.badge-fair {
  background-color: #fef9c3;
  color: #854d0e;
}

.badge-poor {
  background-color: #ffedd5;
  color: #9a3412;
}

.badge-bad {
  background-color: #fee2e2;
  color: #991b1b;
}

/* Last Hour Summary */
.last-hour-summary {
  background: linear-gradient(135deg, #f0f9ff 0%, #e0f2fe 100%);
  border: 1px solid #bae6fd;
  border-radius: 10px;
  padding: 1rem;
  margin-bottom: 1.25rem;
}

.summary-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.summary-icon {
  font-size: 1.125rem;
}

.summary-title {
  font-size: 0.8rem;
  font-weight: 600;
  color: #0369a1;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(100px, 1fr));
  gap: 0.75rem;
}

.summary-item {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.summary-label {
  font-size: 0.65rem;
  color: #64748b;
  text-transform: uppercase;
  letter-spacing: 0.025em;
}

.summary-value {
  font-size: 0.95rem;
  font-weight: 600;
  color: #1e293b;
}

.controls-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-top: 1rem;
  gap: 1rem;
  flex-wrap: wrap;
}

.time-range-selector {
  display: flex;
  gap: 0.5rem;
}

.time-btn {
  padding: 0.375rem 0.75rem;
  border: 1px solid #e5e7eb;
  background: white;
  color: #6b7280;
  border-radius: 4px;
  font-size: 0.875rem;
  cursor: pointer;
  transition: all 0.2s;
}

.time-btn:hover {
  background: #f9fafb;
  color: #374151;
}

.time-btn.active {
  background: #3b82f6;
  color: white;
  border-color: #3b82f6;
}

/* Annotation Toggle Styles */
.annotation-toggle {
  display: flex;
  align-items: center;
}

.toggle-label {
  display: flex;
  align-items: center;
  cursor: pointer;
  user-select: none;
}

.toggle-input {
  position: absolute;
  opacity: 0;
  cursor: pointer;
  height: 0;
  width: 0;
}

.toggle-switch {
  position: relative;
  display: inline-block;
  width: 44px;
  height: 24px;
  background-color: #e5e7eb;
  border-radius: 12px;
  margin-right: 0.5rem;
  transition: background-color 0.2s;
}

.toggle-switch::after {
  content: '';
  position: absolute;
  top: 2px;
  left: 2px;
  width: 20px;
  height: 20px;
  background-color: white;
  border-radius: 50%;
  transition: transform 0.2s;
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.2);
}

.toggle-input:checked + .toggle-switch {
  background-color: #3b82f6;
}

.toggle-input:checked + .toggle-switch::after {
  transform: translateX(20px);
}

.toggle-text {
  font-size: 0.875rem;
  color: #374151;
  font-weight: 500;
}

/* Custom tooltip styles */
:deep(.custom-tooltip) {
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 6px;
  padding: 0.75rem;
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
}

:deep(.tooltip-title) {
  font-size: 0.75rem;
  color: #6b7280;
  margin-bottom: 0.5rem;
  padding-bottom: 0.5rem;
  border-bottom: 1px solid #f3f4f6;
}

:deep(.tooltip-series) {
  display: flex;
  align-items: center;
  margin-bottom: 0.25rem;
  font-size: 0.875rem;
}

:deep(.tooltip-marker) {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  margin-right: 0.5rem;
}

:deep(.tooltip-label) {
  color: #6b7280;
  margin-right: 0.5rem;
}

:deep(.tooltip-value) {
  color: #1f2937;
  font-weight: 600;
  margin-left: auto;
}

/* Responsive adjustments */
@media (max-width: 640px) {
  .controls-row {
    flex-direction: column;
    align-items: stretch;
  }

  .time-range-selector {
    justify-content: center;
  }

  .annotation-toggle {
    justify-content: center;
  }
}

/* ========================================
   Dark Mode Styles
   ======================================== */
:global([data-theme="dark"]) .latency-graph-container {
  background: #1e293b;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.3);
}

:global([data-theme="dark"]) .stat-card {
  background: linear-gradient(135deg, #334155 0%, #1e293b 100%);
  border-color: #475569;
}

:global([data-theme="dark"]) .stat-card:hover {
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.3);
}

:global([data-theme="dark"]) .stat-label {
  color: #9ca3af;
}

:global([data-theme="dark"]) .stat-value {
  color: #f9fafb;
}

/* Dark mode status cards */
:global([data-theme="dark"]) .stat-card.status-good {
  background: linear-gradient(135deg, #064e3b 0%, #065f46 100%);
  border-color: #059669;
}

:global([data-theme="dark"]) .stat-card.status-fair {
  background: linear-gradient(135deg, #1e3a5f 0%, #1e40af 100%);
  border-color: #3b82f6;
}

:global([data-theme="dark"]) .stat-card.status-poor {
  background: linear-gradient(135deg, #78350f 0%, #92400e 100%);
  border-color: #d97706;
}

:global([data-theme="dark"]) .stat-card.status-critical {
  background: linear-gradient(135deg, #7f1d1d 0%, #991b1b 100%);
  border-color: #dc2626;
}

:global([data-theme="dark"]) .time-btn {
  background: #1e293b;
  border-color: #475569;
  color: #9ca3af;
}

:global([data-theme="dark"]) .time-btn:hover {
  background: #334155;
  color: #f9fafb;
}

:global([data-theme="dark"]) .toggle-switch {
  background-color: #475569;
}

:global([data-theme="dark"]) .toggle-text {
  color: #e5e7eb;
}

/* Dark mode tooltips */
:global([data-theme="dark"]) .custom-tooltip {
  background: #1e293b !important;
  border-color: #475569 !important;
}

:global([data-theme="dark"]) .tooltip-title {
  color: #9ca3af;
  border-bottom-color: #475569;
}

:global([data-theme="dark"]) .tooltip-label {
  color: #9ca3af;
}

:global([data-theme="dark"]) .tooltip-value {
  color: #f9fafb;
}
</style>