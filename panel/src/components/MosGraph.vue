<template>
  <div class="mos-graph-container">
    <div v-if="tiles.length" class="stats-row">
      <MetricTile
        v-for="(t, i) in tiles" :key="t.label"
        :label="t.label" :value="t.value" :caption="t.caption" :hint="t.hint" :tone="t.tone" :badge="t.badge"
        :hint-align="i >= tiles.length - 2 ? 'end' : 'start'"
      />
    </div>
    <!-- Chart Container -->
    <div class="chart-wrap">
      <div id="mosGraph" ref="mosGraph"></div>
      <div v-if="pendingLabel" class="range-pending" role="status">{{ pendingLabel }}</div>
    </div>

    <!-- No data message -->
    <div v-if="!hasData" class="no-data-message">
      <i class="bi bi-graph-up-arrow"></i>
      <p>No MOS data available</p>
    </div>
  </div>
</template>

<script lang="ts">
import { onMounted, onUnmounted, ref, watch, computed, defineComponent } from 'vue';
import ApexCharts from 'apexcharts';
import type { PropType } from 'vue';
import type { TrafficSimResult } from '@/types';
import { themeService } from '@/services/themeService';
import { chartChrome, seriesColors } from '@/utils/tokens';
import { calculateMOS, getMosQuality, getMosQualityLabel, type MosQuality } from '@/utils/mos';
import MetricTile from '@/components/ui/MetricTile.vue';
import { useChartRangeGestures } from '@/composables/useChartRangeGestures';
import { RANGE_CHART_TOOLS, axisLimits, sameRange, type TimeRange } from '@/utils/timeRange';
import { METRICS, MOS_CLEAR, fmtPct, rateMos } from '@/utils/metricGuide';
import type { LinkStatus } from '@/utils/status';

interface MosPoint {
  timestamp: number;
  mos: number;
  latency: number;
  jitter: number;
  loss: number;
}

export default defineComponent({
  name: 'MosGraph',
  components: { MetricTile },
  props: {
    trafficSimResults: {
      type: Array as PropType<TrafficSimResult[]>,
      default: () => []
    },
    intervalSec: {
      type: Number,
      default: 60
    },
    currentTimeRange: {
      type: Array as unknown as PropType<[Date, Date] | null>,
      default: null
    }
  },
  emits: ['time-range-change'],
  setup(props, { emit }) {
    const mosGraph = ref<HTMLElement | null>(null);
    const chart = ref<ApexCharts | null>(null);
    const isDark = ref(themeService.getTheme() === 'dark');
    let themeUnsubscribe: (() => void) | null = null;

    const hasData = computed(() => {
      return (props.trafficSimResults?.length || 0) > 0;
    });

    // MOS data points from TrafficSim (MOS computed on backend during aggregation)
    const mosDataPoints = computed(() => {
      return props.trafficSimResults
        .filter(ts => ts.averageRTT > 0 || ts.jitterAvg)
        .map(ts => {
          // Use pre-computed mos/mosScore if available, otherwise compute from jitterAvg
          let mos: number;
          const reported = ts.mos || ts.mosScore;
          if (reported && reported > 0) {
            mos = reported;
          } else {
            // Fall back to computing MOS from jitterAvg (backend aggregates compute this, but raw data may not have it)
            const latency = ts.averageRTT;
            const jitter = ts.jitterAvg ?? (ts.maxRTT - ts.minRTT) / 4;
            const loss = ts.totalPackets > 0 ? (ts.lostPackets / ts.totalPackets) * 100 : 0;
            const result = calculateMOS(latency, jitter, loss);
            mos = result.mos;
          }
          return {
            timestamp: new Date(ts.reportTime).getTime(),
            mos,
            quality: getMosQuality(mos),
            source: 'trafficsim' as const
          };
        })
        .sort((a, b) => a.timestamp - b.timestamp);
    });

    // Calculate statistics
    const statistics = computed(() => {
      const points = mosDataPoints.value;
      if (points.length === 0) return null;
      
      const mosValues = points.map(p => p.mos);
      const current = mosValues[mosValues.length - 1];
      const average = mosValues.reduce((a, b) => a + b, 0) / mosValues.length;
      const min = Math.min(...mosValues);
      const max = Math.max(...mosValues);
      
      const currentQuality = getMosQuality(current);
      
      return {
        current,
        average,
        min,
        max,
        quality: currentQuality,
        qualityLabel: getMosQualityLabel(currentQuality),
        dataSources: 'TrafficSim',
        sampleCount: points.length
      };
    });

    // Headline tiles: how calls sound now, typically and at the worst moment,
    // and how much of the period was clear.
    const tiles = computed(() => {
      const st = statistics.value;
      if (!st) return [];
      const points = mosDataPoints.value;
      const flag = (s: LinkStatus): LinkStatus | undefined => (s === 'degraded' || s === 'critical' ? s : undefined);
      const tile = (label: string, mos: number, caption: string, hint: string) => {
        const q = getMosQuality(mos);
        return { label, value: mos.toFixed(2), caption, hint, tone: rateMos(q), badge: getMosQualityLabel(q) };
      };
      const clearPct = (points.filter(p => p.mos >= MOS_CLEAR).length / points.length) * 100;
      return [
        tile('Latest', st.current, 'most recent score', METRICS.mos.explain),
        tile('Average', st.average, 'over the selected period', METRICS.mos.explain),
        tile('Lowest', st.min, 'the worst moment', 'The lowest score in the period. A good average can hide short spells where calls broke up; this shows how bad they got.'),
        {
          label: 'Time with clear calls', value: fmtPct(clearPct), caption: `score of ${MOS_CLEAR.toFixed(1)} or more`,
          hint: `Share of the period where the score was ${MOS_CLEAR.toFixed(1)} or higher, the level at which calls sound clear.`,
          tone: flag(clearPct >= 99 ? 'healthy' : clearPct >= 90 ? 'degraded' : 'critical'), badge: undefined as string | undefined,
        },
      ];
    });

    function createChartOptions(data: typeof mosDataPoints.value, darkMode: boolean): ApexCharts.ApexOptions {
      // Theme-aware chrome, read from tokens each time options are built.
      const chrome = chartChrome();
      const colors = {
        foreColor: chrome.text,
        labelColor: chrome.axis,
        gridColor: chrome.grid,
        axisBorder: chrome.border,
        tooltipTheme: darkMode ? 'dark' as const : 'light' as const
      };

      // Calculate gap threshold dynamically from actual data spacing
      // This ensures lines connect properly across aggregated time ranges
      let maxGap = (props.intervalSec || 60) * 1000 * 3; // Default: 3x interval
      
      if (data.length >= 2) {
        // Calculate median gap from actual data to adapt to aggregation
        const gaps: number[] = [];
        for (let i = 1; i < Math.min(data.length, 50); i++) {
          const gap = data[i].timestamp - data[i - 1].timestamp;
          if (gap > 0) gaps.push(gap);
        }
        if (gaps.length > 0) {
          gaps.sort((a, b) => a - b);
          const medianGap = gaps[Math.floor(gaps.length / 2)];
          // Use 3.5x median gap to allow for variance in aggregated data
          maxGap = Math.max(medianGap * 3.5, maxGap);
        }
      }

      // Build series with gap detection
      const seriesData: { x: number; y: number | null }[] = [];
      data.forEach((d, i) => {
        if (i > 0) {
          const gap = d.timestamp - data[i - 1].timestamp;
          if (gap > maxGap) {
            seriesData.push({ x: data[i - 1].timestamp + 1, y: null });
          }
        }
        seriesData.push({ x: d.timestamp, y: d.mos });
      });

      // Quality band annotations: a five-step MOS scale (green → blue → yellow →
      // orange → red), kept as literal hex because each step is meaningful.
      const annotations: ApexAnnotations = {
        yaxis: [
          {
            y: 4.3,
            y2: 5.0,
            fillColor: '#10b981',
            opacity: 0.1,
            label: { text: 'Excellent', style: { color: '#10b981' } }
          },
          {
            y: 4.0,
            y2: 4.3,
            fillColor: '#3b82f6',
            opacity: 0.1,
            label: { text: 'Good', style: { color: '#3b82f6' } }
          },
          {
            y: 3.6,
            y2: 4.0,
            fillColor: '#eab308',
            opacity: 0.1,
            label: { text: 'Fair', style: { color: '#eab308' } }
          },
          {
            y: 3.1,
            y2: 3.6,
            fillColor: '#f97316',
            opacity: 0.1,
            label: { text: 'Poor', style: { color: '#f97316' } }
          },
          {
            y: 1.0,
            y2: 3.1,
            fillColor: '#ef4444',
            opacity: 0.1,
            label: { text: 'Bad', style: { color: '#ef4444' } }
          }
        ]
      };

      return {
        series: [{
          name: 'MOS score',
          type: 'area',
          data: seriesData
        }],
        chart: {
          height: 300,
          type: 'area',
          background: 'transparent',
          foreColor: colors.foreColor,
          fontFamily: 'Inter, system-ui, sans-serif',
          animations: {
            enabled: true,
            easing: 'easeinout',
            speed: 400
          },
          zoom: { type: 'x', enabled: true, autoScaleYaxis: false, allowMouseWheelZoom: false },
          toolbar: {
            show: true,
            offsetX: -5,
            offsetY: -5,
            tools: { ...RANGE_CHART_TOOLS },
            autoSelected: 'zoom'
          },
          dropShadow: { enabled: false },
          events: {
            zoomed: (chartContext: any, { xaxis }: any) => {
              if (xaxis && xaxis.min && xaxis.max) {
                const newFrom = new Date(xaxis.min);
                const newTo = new Date(xaxis.max);
                if (sameRange([newFrom, newTo], props.currentTimeRange as TimeRange | null)) return;
                emit('time-range-change', [newFrom, newTo]);
              }
            },
            beforeResetZoom: () => {
              if (props.currentTimeRange && props.currentTimeRange.length === 2) {
                console.debug('[MosGraph] Reset zoom, restoring original range');
                emit('time-range-change', props.currentTimeRange);
              }
              return undefined;
            }
          }
        },
        colors: [seriesColors()[3]], // Purple (series-4) for MOS line
        stroke: { 
          width: 3, 
          curve: 'smooth'
        },
        fill: {
          type: 'gradient',
          gradient: {
            shadeIntensity: 0.8,
            opacityFrom: 0.4,
            opacityTo: 0.05,
            stops: [0, 95, 100]
          }
        },
        markers: { 
          size: 0, 
          strokeWidth: 0, 
          hover: { sizeOffset: 3 } 
        },
        dataLabels: {
          enabled: false
        },
        xaxis: {
          type: 'datetime',
          ...axisLimits(props.currentTimeRange as TimeRange | null, seriesData.length ? seriesData[seriesData.length - 1].x : undefined),
          labels: { style: { colors: colors.labelColor, fontSize: '12px' }, datetimeUTC: false },
          axisBorder: { color: colors.axisBorder },
          axisTicks: { color: colors.axisBorder }
        },
        yaxis: {
          min: 1,
          max: 5,
          tickAmount: 8,
          title: { 
            text: 'MOS score', 
            style: { color: colors.foreColor, fontSize: '14px', fontWeight: 600 } 
          },
          labels: { 
            style: { colors: colors.labelColor, fontSize: '12px' },
            formatter: (v: number) => v.toFixed(1)
          }
        },
        tooltip: {
          shared: false,
          theme: colors.tooltipTheme,
          x: { format: 'dd MMM HH:mm:ss' },
          y: {
            formatter: (y: number) => y != null ? y.toFixed(2) : 'N/A'
          }
        },
        legend: { show: false },
        grid: {
          borderColor: colors.gridColor,
          strokeDashArray: 0,
          xaxis: { lines: { show: true } },
          yaxis: { lines: { show: true } }
        },
        annotations
      };
    }

    const drawGraph = () => {
      if (!mosGraph.value || !hasData.value) return;

      const options = createChartOptions(mosDataPoints.value, isDark.value);

      if (chart.value) {
        chart.value.updateOptions(options, false, true);
      } else {
        chart.value = new ApexCharts(mosGraph.value, options);
        chart.value.render();
      }
    };

    const resizeListener = () => {
      if (chart.value) {
        chart.value.updateOptions({}, false, true);
      }
    };

    onMounted(() => {
      drawGraph();
      window.addEventListener('resize', resizeListener);
      themeUnsubscribe = themeService.onThemeChange((theme) => {
        isDark.value = theme === 'dark';
        drawGraph();
      });
    });

    onUnmounted(() => {
      window.removeEventListener('resize', resizeListener);
      if (themeUnsubscribe) themeUnsubscribe();
      if (chart.value) {
        chart.value.destroy();
        chart.value = null;
      }
    });

    watch([() => props.trafficSimResults], () => drawGraph(), { deep: true });
    // The page's range moved (another chart, the range bar, the picker): follow it.
    watch(() => [props.currentTimeRange?.[0]?.getTime(), props.currentTimeRange?.[1]?.getTime()], () => drawGraph());

    const { pendingLabel } = useChartRangeGestures(
      mosGraph,
      () => props.currentTimeRange as TimeRange | null,
      range => emit('time-range-change', range),
    );

    return {
      mosGraph,
      pendingLabel,
      statistics,
      tiles,
      hasData
    };
  }
});
</script>

<style scoped>
.chart-wrap { position: relative; }
.range-pending {
  position: absolute; top: 8px; left: 50%; transform: translateX(-50%); z-index: 4; pointer-events: none;
  padding: 4px 10px; border-radius: 999px; font-size: 12px; font-weight: 600; white-space: nowrap;
  background: var(--nw-text); color: var(--nw-surface); box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
}
.mos-graph-container {
  background: var(--nw-surface);
  border-radius: 12px;
  padding: 1.25rem;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}

.stats-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 0.75rem;
  margin-bottom: 1.25rem;
}

.no-data-message {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  padding: 3rem;
  color: var(--nw-text-subtle);
}

.no-data-message i {
  font-size: 2.5rem;
  margin-bottom: 1rem;
}

.no-data-message p {
  margin: 0;
  font-size: 1rem;
}
</style>
