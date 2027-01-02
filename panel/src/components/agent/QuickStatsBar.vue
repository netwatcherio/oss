<script setup lang="ts">
import { computed } from 'vue';
import type { SysInfoPayload } from '@/types';
import { since } from '@/time';
import InfoHint from '@/components/ui/InfoHint.vue';
import { METRICS } from '@/utils/metricGuide';

interface LoadingState {
  agent: boolean;
  workspace: boolean;
  probes: boolean;
  systemInfo: boolean;
  networkInfo: boolean;
}

interface SystemData {
  cpu: {
    idle: number;
    system: number;
    user: number;
  };
  ram: {
    used: number;
    free: number;
    total: number;
  };
}

interface Props {
  loadingState: LoadingState;
  systemInfo: SysInfoPayload;
  systemData: SystemData;
  totalProbes: number;
  targetGroupsLength: number;
  healthScore: number | null;
  healthGrade: string;
  healthStatus: 'healthy' | 'degraded' | 'outage' | 'unknown';
  healthTrend: 'improving' | 'degrading' | 'stable';
  /** Why the score is what it is, when the controller says. */
  healthSummary?: string;
}

const props = defineProps<Props>();

// Ring calculations
const ringRadius = 28;
const ringCircumference = 2 * Math.PI * ringRadius;

// CPU calculations
const cpuUsagePercent = computed(() => {
  if (props.loadingState.systemInfo || !props.systemData?.cpu) return '0.0';
  return ((props.systemData.cpu.user + props.systemData.cpu.system) * 100).toFixed(1);
});

const cpuStatusLevel = computed(() => {
  const value = parseFloat(cpuUsagePercent.value) || 0;
  if (value >= 90) return 'critical';
  if (value >= 70) return 'warning';
  return 'healthy';
});

const cpuRingOffset = computed(() => {
  const value = parseFloat(cpuUsagePercent.value) || 0;
  return ringCircumference - (value / 100) * ringCircumference;
});

// Memory calculations
const memoryUsagePercent = computed(() => {
  if (props.loadingState.systemInfo || !props.systemData?.ram) return '0.0';
  return (props.systemData.ram.used * 100).toFixed(1);
});

const memoryStatusLevel = computed(() => {
  const value = parseFloat(memoryUsagePercent.value) || 0;
  if (value >= 90) return 'critical';
  if (value >= 70) return 'warning';
  return 'healthy';
});

const memoryRingOffset = computed(() => {
  const value = parseFloat(memoryUsagePercent.value) || 0;
  return ringCircumference - (value / 100) * ringCircumference;
});

// Uptime
const hasSystemData = computed(() => {
  return props.systemInfo && props.systemInfo.hostInfo && !props.loadingState.systemInfo;
});

// Health ring calculations
const healthRingOffset = computed(() => {
  const score = props.healthScore ?? 0;
  return ringCircumference - (score / 100) * ringCircumference;
});

const healthStatusLevel = computed(() => {
  switch (props.healthStatus) {
    case 'healthy': return 'healthy';
    case 'degraded': return 'warning';
    case 'outage': return 'critical';
    default: return 'unknown';
  }
});

const healthTrendIcon = computed(() => {
  switch (props.healthTrend) {
    case 'improving': return 'bi-arrow-up-right';
    case 'degrading': return 'bi-arrow-down-right';
    default: return 'bi-dash';
  }
});

const healthTrendLabel = computed(() => {
  switch (props.healthTrend) {
    case 'improving': return 'Improving';
    case 'degrading': return 'Degrading';
    default: return 'Stable';
  }
});

const isHealthLoading = computed(() => {
  return props.loadingState.agent || props.loadingState.probes || props.healthScore === null;
});

// Helper functions
function bytesToString(bytes: number, si: boolean = true, dp: number = 2): string {
  const thresh = si ? 1000 : 1024;

  if (Math.abs(bytes) < thresh) {
    return bytes + ' B';
  }

  const units = si
    ? ['kB', 'MB', 'GB', 'TB', 'PB', 'EB', 'ZB', 'YB']
    : ['KiB', 'MiB', 'GiB', 'TiB', 'PiB', 'EiB', 'ZiB', 'YiB'];
  let u = -1;
  const r = 10 ** dp;

  do {
    bytes /= thresh;
    ++u;
  } while (Math.round(Math.abs(bytes) * r) / r >= thresh && u < units.length - 1);

  return bytes.toFixed(dp) + ' ' + units[u];
}
</script>

<template>
  <div class="quick-stats">
    <!-- Overall Health Score -->
    <div
      class="stat-item glass health-stat"
      :class="{
        'loading': isHealthLoading,
        [`status-${healthStatusLevel}`]: !isHealthLoading
      }"
    >
      <div class="progress-ring-container">
        <svg class="progress-ring" width="68" height="68">
          <circle
            class="progress-ring-bg"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
          />
          <circle
            class="progress-ring-fill"
            :class="healthStatusLevel"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
            :style="{
              strokeDasharray: ringCircumference,
              strokeDashoffset: isHealthLoading ? ringCircumference : healthRingOffset
            }"
          />
        </svg>
        <div class="ring-icon">
          <i class="bi bi-heart-pulse"></i>
        </div>
      </div>

      <div class="stat-content">
        <div class="stat-value health-value">
          <span v-if="isHealthLoading" class="skeleton-text">--</span>
          <template v-else>
            {{ healthScore }}<small class="health-grade" :class="{ 'health-grade--word': healthGrade.length > 1 }">{{ healthGrade }}</small>
          </template>
        </div>
        <div class="stat-label">Health score <InfoHint :label="METRICS.healthScore.label" :text="healthSummary ? `${healthSummary} ${METRICS.healthScore.explain}` : METRICS.healthScore.explain" /></div>
        <div class="stat-breakdown" v-if="!isHealthLoading">
          <span class="health-status-text" :class="`status-${healthStatus}`">
            <i class="bi" :class="healthTrendIcon"></i>
            {{ healthTrendLabel }}
          </span>
        </div>
      </div>
    </div>

    <!-- CPU Usage with Circular Ring -->
    <div 
      class="stat-item glass" 
      :class="{
        'loading': loadingState.systemInfo, 
        [`status-${cpuStatusLevel}`]: !loadingState.systemInfo
      }"
    >
      <div class="progress-ring-container">
        <svg class="progress-ring" width="68" height="68">
          <circle
            class="progress-ring-bg"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
          />
          <circle
            class="progress-ring-fill"
            :class="cpuStatusLevel"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
            :style="{ 
              strokeDasharray: ringCircumference, 
              strokeDashoffset: loadingState.systemInfo ? ringCircumference : cpuRingOffset 
            }"
          />
        </svg>
        <div class="ring-icon">
          <i class="bi bi-cpu"></i>
        </div>
      </div>
      
      <div class="stat-content">
        <div class="stat-value">
          <span v-if="loadingState.systemInfo" class="skeleton-text">--</span>
          <span v-else>{{ cpuUsagePercent }}<small>%</small></span>
        </div>
        <div class="stat-label">CPU usage</div>
        <div class="stat-breakdown" v-if="!loadingState.systemInfo && hasSystemData">
          <span>User: {{ (systemData?.cpu?.user * 100).toFixed(0) }}%</span>
          <span>Sys: {{ (systemData?.cpu?.system * 100).toFixed(0) }}%</span>
        </div>
      </div>
    </div>

    <!-- Memory Usage with Circular Ring -->
    <div 
      class="stat-item glass" 
      :class="{
        'loading': loadingState.systemInfo, 
        [`status-${memoryStatusLevel}`]: !loadingState.systemInfo
      }"
    >
      <div class="progress-ring-container">
        <svg class="progress-ring" width="68" height="68">
          <circle
            class="progress-ring-bg"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
          />
          <circle
            class="progress-ring-fill"
            :class="memoryStatusLevel"
            stroke-width="6"
            fill="transparent"
            r="28"
            cx="34"
            cy="34"
            :style="{ 
              strokeDasharray: ringCircumference, 
              strokeDashoffset: loadingState.systemInfo ? ringCircumference : memoryRingOffset 
            }"
          />
        </svg>
        <div class="ring-icon">
          <i class="bi bi-memory"></i>
        </div>
      </div>
      
      <div class="stat-content">
        <div class="stat-value">
          <span v-if="loadingState.systemInfo" class="skeleton-text">--</span>
          <span v-else>{{ memoryUsagePercent }}<small>%</small></span>
        </div>
        <div class="stat-label">Memory usage</div>
        <div class="stat-breakdown" v-if="!loadingState.systemInfo && hasSystemData">
          <span>{{ bytesToString(systemInfo?.memoryInfo?.used_bytes || 0) }}</span>
          <span>of {{ bytesToString(systemInfo?.memoryInfo?.total_bytes || 0) }}</span>
        </div>
      </div>
    </div>

    <!-- Probes -->
    <div class="stat-item glass" :class="{'loading': loadingState.probes}">
      <div class="stat-icon-large probes">
        <i class="bi bi-diagram-3"></i>
      </div>
      <div class="stat-content">
        <div class="stat-value">
          <span v-if="loadingState.probes" class="skeleton-text">-</span>
          <span v-else>{{ totalProbes }}</span>
        </div>
        <div class="stat-label">Probes</div>
        <div class="stat-breakdown" v-if="!loadingState.probes && targetGroupsLength > 0">
          <span>{{ targetGroupsLength }} targets</span>
        </div>
      </div>
    </div>

    <!-- Uptime -->
    <div class="stat-item glass" :class="{'loading': loadingState.systemInfo}">
      <div class="stat-icon-large uptime">
        <i class="bi bi-clock-history"></i>
      </div>
      <div class="stat-content">
        <div class="stat-value">
          <span v-if="loadingState.systemInfo" class="skeleton-text">--</span>
          <span v-else class="uptime-value">
            {{ hasSystemData ? since(systemInfo.hostInfo?.boot_time + "", false) : 'N/A' }}
          </span>
        </div>
        <div class="stat-label">Uptime</div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.quick-stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 1rem;
  margin-bottom: 1.5rem;
}

.stat-item {
  display: flex;
  align-items: center;
  gap: 1rem;
  padding: 1rem;
  background: var(--nw-surface);
  border-radius: 0.75rem;
  border: 1px solid rgba(0, 0, 0, 0.05);
  transition: all 0.2s ease;
}

.stat-item.glass {
  background: color-mix(in srgb, var(--nw-surface) 90%, transparent);
  backdrop-filter: blur(10px);
  border: 1px solid rgba(255, 255, 255, 0.2);
}

.stat-item:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.1);
}

/* Each card is its own layer (the blur and the hover lift both make one),
   so a hint that opens out of a card would be painted over by the cards
   after it. Lift whichever card is in use above its neighbours. */
.stat-item:hover,
.stat-item:focus-within {
  position: relative;
  z-index: 5;
}

/* Progress Ring Styles */
.progress-ring-container {
  position: relative;
  width: 68px;
  height: 68px;
  flex-shrink: 0;
}

.progress-ring {
  transform: rotate(-90deg);
}

.progress-ring-bg {
  stroke: var(--nw-border);
}

.progress-ring-fill {
  stroke-linecap: round;
  transition: stroke-dashoffset 0.5s ease;
}

.progress-ring-fill.healthy {
  stroke: var(--nw-status-healthy);
}

.progress-ring-fill.warning {
  stroke: var(--nw-status-degraded);
}

.progress-ring-fill.critical {
  stroke: var(--nw-status-critical);
}

.ring-icon {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  font-size: 1.5rem;
  color: var(--nw-text-muted);
}

/* Stat Content */
.stat-content {
  flex: 1;
  min-width: 0;
}

.stat-value {
  font-size: 1.75rem;
  font-weight: 700;
  line-height: 1.2;
  color: var(--nw-text);
}

.stat-value small {
  font-size: 0.875rem;
  font-weight: 500;
  color: var(--nw-text-muted);
  margin-left: 0.125rem;
}

.stat-label {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  margin-top: 0.125rem;
}

.stat-breakdown {
  display: flex;
  gap: 0.75rem;
  margin-top: 0.375rem;
  font-size: 0.75rem;
  color: var(--nw-text-subtle);
}

/* Status Colors */
.stat-item.status-healthy .stat-value {
  color: var(--nw-status-healthy-fg);
}

.stat-item.status-warning .stat-value {
  color: var(--nw-status-degraded-fg);
}

.stat-item.status-critical .stat-value {
  color: var(--nw-status-critical-fg);
}

/* Icon Large Stats (Probes, Uptime) */
.stat-icon-large {
  width: 68px;
  height: 68px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.75rem;
  flex-shrink: 0;
}

.stat-icon-large.probes {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.stat-icon-large.uptime {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

/* Loading States */
.skeleton-text {
  display: inline-block;
  width: 2rem;
  height: 1.5rem;
  background: var(--nw-surface-active);
  border-radius: 4px;
  position: relative;
  overflow: hidden;
}

.skeleton-text::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

@keyframes skeleton-shimmer {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(100%);
  }
}

/* Responsive */
@media (max-width: 575px) {
  .quick-stats {
    grid-template-columns: repeat(2, 1fr);
  }

  .stat-item {
    flex-direction: column;
    text-align: center;
    padding: 0.875rem 0.5rem;
  }

  .progress-ring-container {
    width: 56px;
    height: 56px;
  }

  .progress-ring {
    width: 56px;
    height: 56px;
  }

  .progress-ring circle {
    r: 22;
    cx: 28;
    cy: 28;
  }

  .ring-icon {
    font-size: 1.25rem;
  }

  .stat-icon-large {
    width: 56px;
    height: 56px;
    font-size: 1.5rem;
  }

  .stat-value {
    font-size: 1.375rem;
  }

  .stat-breakdown {
    flex-direction: column;
    gap: 0.25rem;
  }
}

/* Health Stat Specific Styles */
.health-stat {
  position: relative;
}

.health-value {
  display: flex;
  align-items: baseline;
  gap: 0.25rem;
}

.health-grade {
  font-size: 0.875rem;
  font-weight: 600;
  padding: 0.125rem 0.375rem;
  border-radius: 4px;
  background: rgba(0,0,0,0.05);
  margin-left: 0.25rem;
}
.health-grade--word { font-size: 0.6875rem; text-transform: capitalize; }

.health-status-text {
  font-size: 0.75rem;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  text-transform: capitalize;
}

.health-status-text.status-healthy {
  color: var(--nw-status-healthy-fg);
}

.health-status-text.status-degraded {
  color: var(--nw-status-degraded-fg);
}

.health-status-text.status-outage {
  color: var(--nw-status-critical-fg);
}

.health-status-text.status-unknown {
  color: var(--nw-text-muted);
}

/* Make health stat slightly more prominent */
.stat-item.health-stat {
  border-left: 3px solid transparent;
}

.stat-item.health-stat.status-healthy {
  border-left-color: var(--nw-status-healthy);
}

.stat-item.health-stat.status-warning {
  border-left-color: var(--nw-status-degraded);
}

.stat-item.health-stat.status-critical {
  border-left-color: var(--nw-status-critical);
}

.stat-item.health-stat.status-unknown {
  border-left-color: var(--nw-status-unknown);
}
</style>
