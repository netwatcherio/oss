<template>
  <Teleport to="body">
    <div v-if="visible" class="mtr-modal-overlay" @click.self="close">
      <div class="mtr-modal">
        <div class="mtr-modal-header">
          <h5 class="mtr-modal-title">
            <i class="bi bi-diagram-3"></i>
            Traceroute Details
            <span v-if="node" class="node-badge">{{ node.hostname || node.ip || `Hop ${node.hopNumber}` }}</span>
          </h5>
          <button @click="close" class="close-btn" aria-label="Close">
            <i class="bi bi-x-lg"></i>
          </button>
        </div>
        
        <div class="mtr-modal-body">
          <div v-if="filteredResults.length === 0" class="no-data">
            <i class="bi bi-inbox"></i>
            <p>No traceroute data available</p>
          </div>
          
          <template v-else>
            <!-- Summary stats -->
            <div class="summary-bar">
              <div class="summary-stat">
                <span class="stat-value">{{ filteredResults.length }}</span>
                <span class="stat-label">Traceroutes</span>
              </div>
              <div v-if="routeChanges > 0" class="summary-stat warning">
                <span class="stat-value">{{ routeChanges }}</span>
                <span class="stat-label">Route Changes</span>
              </div>
              <div class="summary-stat">
                <span class="stat-value">{{ timeRange }}</span>
                <span class="stat-label">Time Range</span>
              </div>
            </div>
            
            <!-- Route change indicator -->
            <div v-if="routeChanges > 0" class="route-change-alert">
              <i class="bi bi-exclamation-triangle"></i>
              <span>Route changes detected! Paths that differ from the previous trace are highlighted.</span>
            </div>
            
            <!-- Traceroute list -->
            <div class="traceroute-list">
              <div 
                v-for="(result, index) in paginatedResults" 
                :key="result.id || index" 
                class="traceroute-item"
                :class="{ 'route-changed': hasRouteChange((currentPage - 1) * pageSize + index) }"
              >
                <div class="traceroute-header">
                  <span class="traceroute-time">
                    <i class="bi bi-clock"></i>
                    {{ formatTimestamp(result) }}
                  </span>
                  <span v-if="hasRouteChange((currentPage - 1) * pageSize + index)" class="route-change-badge">
                    <i class="bi bi-shuffle"></i> Route Changed
                  </span>
                </div>
                
                <!-- Route Diff Display -->
                <div v-if="hasRouteChange((currentPage - 1) * pageSize + index)" class="route-diff-container">
                  <div class="route-diff-header" @click="toggleDiff((currentPage - 1) * pageSize + index)">
                    <i :class="expandedDiffs[(currentPage - 1) * pageSize + index] ? 'bi bi-chevron-down' : 'bi bi-chevron-right'"></i>
                    Show Route Difference
                  </div>
                  <div v-if="expandedDiffs[(currentPage - 1) * pageSize + index]" class="route-diff-content">
                    <div class="route-diff-columns">
                      <div class="route-column previous">
                        <div class="column-header">
                          <i class="bi bi-arrow-left-circle"></i> Previous Route
                        </div>
                        <div class="hop-list">
                          <div 
                            v-for="(hop, hopIdx) in getPreviousHops((currentPage - 1) * pageSize + index)" 
                            :key="hopIdx"
                            class="hop-item"
                            :class="getHopDiffClass((currentPage - 1) * pageSize + index, hopIdx, 'previous')"
                          >
                            <span class="hop-number">{{ hopIdx + 1 }}</span>
                            <span class="hop-ip">{{ hop }}</span>
                          </div>
                        </div>
                      </div>
                      <div class="route-column current">
                        <div class="column-header">
                          <i class="bi bi-arrow-right-circle"></i> Current Route
                        </div>
                        <div class="hop-list">
                          <div 
                            v-for="(hop, hopIdx) in getCurrentHops((currentPage - 1) * pageSize + index)" 
                            :key="hopIdx"
                            class="hop-item"
                            :class="getHopDiffClass((currentPage - 1) * pageSize + index, hopIdx, 'current')"
                          >
                            <span class="hop-number">{{ hopIdx + 1 }}</span>
                            <span class="hop-ip">{{ hop }}</span>
                          </div>
                        </div>
                      </div>
                    </div>
                  </div>
                </div>
                
                <MtrTable :probe-data="result" :show-copy="true" />
              </div>
            </div>
            
            <!-- Pagination Controls -->
            <nav v-if="totalPages > 1" class="mt-3">
              <ul class="pagination justify-content-center mb-0">
                <li class="page-item" :class="{ disabled: currentPage === 1 }">
                  <button class="page-link" @click="currentPage--">
                    <i class="bi bi-chevron-left"></i>
                  </button>
                </li>
                <li v-for="p in displayedPages" :key="p" 
                    class="page-item" :class="{ active: p === currentPage }">
                  <button class="page-link" @click="currentPage = p">{{ p }}</button>
                </li>
                <li class="page-item" :class="{ disabled: currentPage === totalPages }">
                  <button class="page-link" @click="currentPage++">
                    <i class="bi bi-chevron-right"></i>
                  </button>
                </li>
              </ul>
              <div class="text-center mt-2 text-muted" style="font-size: 0.85rem;">
                Showing {{ (currentPage - 1) * pageSize + 1 }}-{{ Math.min(currentPage * pageSize, filteredResults.length) }} of {{ filteredResults.length }}
              </div>
            </nav>
          </template>
        </div>
      </div>
    </div>
  </Teleport>
</template>

<script lang="ts" setup>
import { computed, watch, ref } from 'vue';
import type { ProbeData, MtrResult } from '@/types';
import MtrTable from '@/components/MtrTable.vue';

interface NodeData {
  id: string;
  hostname?: string;
  ip?: string;
  hopNumber: number;
}

const props = defineProps<{
  visible: boolean;
  node?: NodeData | null;
  mtrResults: ProbeData[];
}>();

const emit = defineEmits<{
  (e: 'close'): void;
}>();

const close = () => emit('close');

// Pagination state
const currentPage = ref(1);
const pageSize = 10;

const totalPages = computed(() => Math.ceil(filteredResults.value.length / pageSize));

const paginatedResults = computed(() => {
  const start = (currentPage.value - 1) * pageSize;
  const end = start + pageSize;
  return filteredResults.value.slice(start, end);
});

// Show limited page numbers (e.g., 1 2 3 ... 8 9 10)
const displayedPages = computed(() => {
  const total = totalPages.value;
  const current = currentPage.value;
  const pages: number[] = [];
  
  if (total <= 7) {
    for (let i = 1; i <= total; i++) pages.push(i);
  } else {
    if (current <= 3) {
      pages.push(1, 2, 3, 4, 5);
    } else if (current >= total - 2) {
      for (let i = total - 4; i <= total; i++) pages.push(i);
    } else {
      for (let i = current - 2; i <= current + 2; i++) pages.push(i);
    }
  }
  
  return pages;
});

// Reset page when modal opens or data changes
watch(() => props.visible, (visible) => {
  if (visible) currentPage.value = 1;
});

watch(() => props.mtrResults, () => {
  currentPage.value = 1;
});

// Close on escape key
watch(() => props.visible, (isVisible) => {
  if (isVisible) {
    const handler = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    document.addEventListener('keydown', handler);
    return () => document.removeEventListener('keydown', handler);
  }
});

// Filter results based on selected node (if any)
const filteredResults = computed(() => {
  if (!props.mtrResults || props.mtrResults.length === 0) return [];
  
  // Sort by timestamp, newest first
  const sorted = [...props.mtrResults].sort((a, b) => {
    const timeA = new Date(a.payload?.stop_timestamp || a.created_at).getTime();
    const timeB = new Date(b.payload?.stop_timestamp || b.created_at).getTime();
    return timeB - timeA;
  });
  
  // If a node is selected, filter to those containing that node
  if (props.node && props.node.ip) {
    return sorted.filter(result => {
      const payload = result.payload as MtrResult;
      return payload?.report?.hops?.some(hop => 
        hop.hosts?.some(host =>
          host.ip === props.node?.ip ||
          (props.node?.hostname && host.hostname === props.node?.hostname)
        )
      );
    });
  } else if (props.node && props.node.id?.startsWith('unknown-hop-')) {
    // Unknown hop — match traces that have no hosts at the same hop number
    const hopNum = props.node.hopNumber;
    return sorted.filter(result => {
      const payload = result.payload as MtrResult;
      const hop = payload?.report?.hops?.[hopNum - 1];
      return hop && (!hop.hosts || hop.hosts.length === 0);
    });
  }
  
  return sorted;
});

// Compute route signature for comparison
const getRouteSignature = (result: ProbeData): string => {
  const payload = result.payload as MtrResult;
  if (!payload?.report?.hops) return '';
  
  return payload.report.hops
    .map(hop => hop.hosts?.[0]?.ip || '*')
    .join(' -> ');
};

// Check if route changed from previous
const hasRouteChange = (index: number): boolean => {
  if (index === filteredResults.value.length - 1) return false; // First (oldest) trace has no previous
  
  const currentResult = filteredResults.value[index];
  const previousResult = filteredResults.value[index + 1];
  if (!currentResult || !previousResult) return false;
  
  const current = getRouteSignature(currentResult);
  const previous = getRouteSignature(previousResult);
  
  return current !== previous;
};

// Count route changes
const routeChanges = computed(() => {
  let changes = 0;
  for (let i = 0; i < filteredResults.value.length - 1; i++) {
    if (hasRouteChange(i)) changes++;
  }
  return changes;
});

// Track which diffs are expanded
const expandedDiffs = ref<Record<number, boolean>>({});

const toggleDiff = (index: number) => {
  expandedDiffs.value[index] = !expandedDiffs.value[index];
};

// Get hop IPs as array
const getHopsArray = (result: ProbeData): string[] => {
  const payload = result.payload as MtrResult;
  if (!payload?.report?.hops) return [];
  return payload.report.hops.map(hop => hop.hosts?.[0]?.ip || '*');
};

// Get previous route hops
const getPreviousHops = (index: number): string[] => {
  const previousResult = filteredResults.value[index + 1];
  return previousResult ? getHopsArray(previousResult) : [];
};

// Get current route hops
const getCurrentHops = (index: number): string[] => {
  const currentResult = filteredResults.value[index];
  return currentResult ? getHopsArray(currentResult) : [];
};

// Get CSS class for hop diff highlighting
const getHopDiffClass = (index: number, hopIdx: number, side: 'previous' | 'current'): string => {
  const previousHops = getPreviousHops(index);
  const currentHops = getCurrentHops(index);
  
  if (side === 'previous') {
    const hop = previousHops[hopIdx];
    if (!hop) return '';
    // If this hop doesn't exist in current route at same position, mark as removed
    if (currentHops[hopIdx] !== hop) {
      if (!currentHops.includes(hop)) {
        return 'hop-removed';
      }
      return 'hop-changed';
    }
  } else {
    const hop = currentHops[hopIdx];
    if (!hop) return '';
    // If this hop doesn't exist in previous route at same position, mark as added
    if (previousHops[hopIdx] !== hop) {
      if (!previousHops.includes(hop)) {
        return 'hop-added';
      }
      return 'hop-changed';
    }
  }
  return '';
};

// Time range display - show actual date range
const timeRange = computed(() => {
  if (filteredResults.value.length === 0) return '-';
  
  const oldest = filteredResults.value[filteredResults.value.length - 1];
  const newest = filteredResults.value[0];
  
  if (!oldest || !newest) return '-';
  
  const oldestTime = new Date(oldest.payload?.stop_timestamp || oldest.created_at);
  const newestTime = new Date(newest.payload?.stop_timestamp || newest.created_at);
  
  // Format as "Jan 5 - Jan 8" or "Jan 5, 10:30 - 14:45" for same day
  const formatDate = (d: Date) => d.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  const formatTime = (d: Date) => d.toLocaleTimeString('en-US', { hour: 'numeric', minute: '2-digit' });
  
  const sameDay = oldestTime.toDateString() === newestTime.toDateString();
  
  if (sameDay) {
    return `${formatDate(oldestTime)}, ${formatTime(oldestTime)} - ${formatTime(newestTime)}`;
  } else {
    return `${formatDate(oldestTime)} - ${formatDate(newestTime)}`;
  }
});

const formatTimestamp = (result: ProbeData): string => {
  const timestamp = result.payload?.stop_timestamp || result.created_at;
  return new Date(timestamp).toLocaleString();
};
</script>

<style scoped>
.mtr-modal-overlay {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: var(--nw-backdrop);
  backdrop-filter: blur(4px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1050;
  padding: 2rem;
}

.mtr-modal {
  background: linear-gradient(180deg, var(--nw-surface) 0%, var(--nw-surface-sunken) 100%);
  border-radius: 16px;
  width: 100%;
  max-width: 1100px;
  max-height: 90vh;
  display: flex;
  flex-direction: column;
  box-shadow: 0 25px 80px -12px rgba(0, 0, 0, 0.15), 0 0 0 1px rgba(0, 0, 0, 0.05);
  border: 1px solid var(--nw-border);
}

.mtr-modal-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 1.25rem 1.5rem;
  background: linear-gradient(135deg, var(--nw-surface-sunken) 0%, var(--nw-surface-hover) 100%);
  border-bottom: 1px solid var(--nw-border);
  border-radius: 16px 16px 0 0;
}

.mtr-modal-title {
  margin: 0;
  color: var(--nw-text);
  font-size: 1.15rem;
  font-weight: 600;
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.mtr-modal-title i {
  color: var(--nw-accent);
}

.node-badge {
  background: var(--nw-accent-soft);
  padding: 0.35rem 0.75rem;
  border-radius: 6px;
  font-size: 0.85rem;
  font-weight: 500;
  color: var(--nw-accent-fg);
}

.close-btn {
  background: transparent;
  border: 1px solid transparent;
  color: var(--nw-text-subtle);
  font-size: 1.25rem;
  cursor: pointer;
  padding: 0.5rem;
  border-radius: 8px;
  transition: all 0.2s;
  display: flex;
  align-items: center;
  justify-content: center;
}

.close-btn:hover {
  background: var(--nw-status-critical-soft);
  border-color: var(--nw-status-critical-soft);
  color: var(--nw-status-critical);
}

.mtr-modal-body {
  flex: 1;
  overflow-y: auto;
  padding: 1.25rem 1.5rem;
}

.no-data {
  text-align: center;
  padding: 4rem 2rem;
  color: var(--nw-text-subtle);
}

.no-data i {
  font-size: 3.5rem;
  margin-bottom: 1rem;
  opacity: 0.5;
}

.no-data p {
  font-size: 1rem;
  margin: 0;
}

.summary-bar {
  display: flex;
  gap: 2rem;
  margin-bottom: 1.25rem;
  padding: 1.25rem 1.5rem;
  background: linear-gradient(135deg, var(--nw-surface-sunken) 0%, var(--nw-surface-hover) 100%);
  border-radius: 12px;
  border: 1px solid var(--nw-border);
}

.summary-stat {
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
}

.summary-stat.warning .stat-value {
  color: var(--nw-status-degraded);
}

.stat-value {
  font-size: 1.5rem;
  font-weight: 700;
  color: var(--nw-text);
  font-variant-numeric: tabular-nums;
}

.stat-label {
  font-size: 0.7rem;
  color: var(--nw-text-muted);
  text-transform: uppercase;
  letter-spacing: 0.08em;
  font-weight: 500;
}

.route-change-alert {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.875rem 1.25rem;
  background: var(--nw-status-degraded-soft);
  border: 1px solid color-mix(in srgb, var(--nw-status-degraded) 20%, transparent);
  border-radius: 10px;
  color: var(--nw-status-degraded-fg);
  margin-bottom: 1.25rem;
  font-size: 0.9rem;
}

.route-change-alert i {
  font-size: 1.1rem;
}

.traceroute-list {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.traceroute-item {
  border: 1px solid var(--nw-border);
  border-radius: 12px;
  overflow: hidden;
  transition: all 0.2s;
}

.traceroute-item:hover {
  border-color: var(--nw-accent-ring);
}

.traceroute-item.route-changed {
  border-color: color-mix(in srgb, var(--nw-status-degraded) 30%, transparent);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--nw-status-degraded) 8%, transparent);
}

.traceroute-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 0.65rem 1.25rem;
  background: linear-gradient(135deg, var(--nw-surface-sunken) 0%, var(--nw-surface-hover) 100%);
  border-bottom: 1px solid var(--nw-border);
}

.traceroute-time {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--nw-accent);
  font-size: 0.85rem;
  font-weight: 500;
}

.traceroute-time i {
  opacity: 0.7;
}

.route-change-badge {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.3rem 0.65rem;
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
  border-radius: 6px;
  font-size: 0.75rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
}

/* Route Diff Display */
.route-diff-container {
  margin: 0.75rem 1rem;
  border: 1px solid var(--nw-border-strong);
  border-radius: 8px;
  overflow: hidden;
}

.route-diff-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.6rem 1rem;
  background: var(--nw-surface-sunken);
  color: var(--nw-accent);
  cursor: pointer;
  font-size: 0.85rem;
  font-weight: 500;
  transition: background 0.2s;
}

.route-diff-header:hover {
  background: var(--nw-surface-active);
}

.route-diff-content {
  padding: 1rem;
  background: var(--nw-surface);
}

.route-diff-columns {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 1rem;
}

.route-column {
  background: var(--nw-surface-sunken);
  border-radius: 6px;
  overflow: hidden;
}

.column-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.6rem 0.8rem;
  font-size: 0.8rem;
  font-weight: 600;
  text-transform: uppercase;
}

.route-column.previous .column-header {
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical);
}

.route-column.current .column-header {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

.hop-list {
  padding: 0.5rem;
}

.hop-item {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.4rem 0.6rem;
  border-radius: 4px;
  font-size: 0.8rem;
  font-family: 'Monaco', 'Menlo', monospace;
}

.hop-item:hover {
  background: var(--nw-surface-hover);
}

.hop-number {
  min-width: 20px;
  color: var(--nw-text-subtle);
  font-weight: 600;
}

.hop-ip {
  color: var(--nw-text);
}

/* Diff highlighting */
.hop-added {
  background: var(--nw-status-healthy-soft);
  border-left: 3px solid var(--nw-status-healthy);
}

.hop-added .hop-ip {
  color: var(--nw-status-healthy);
}

.hop-removed {
  background: var(--nw-status-critical-soft);
  border-left: 3px solid var(--nw-status-critical);
}

.hop-removed .hop-ip {
  color: var(--nw-status-critical);
}

.hop-changed {
  background: var(--nw-status-degraded-soft);
  border-left: 3px solid var(--nw-status-degraded);
}

.hop-changed .hop-ip {
  color: var(--nw-status-degraded);
}

/* Deeper shadow in dark mode; colours themselves come from --nw-* tokens */
[data-theme="dark"] .mtr-modal {
  box-shadow: 0 25px 80px -12px rgba(0, 0, 0, 0.6), 0 0 0 1px rgba(122, 162, 247, 0.1);
}

/* ==================== MOBILE RESPONSIVE ==================== */
@media (max-width: 768px) {
  .mtr-modal-overlay {
    padding: 0.5rem;
    align-items: flex-end;
  }

  .mtr-modal {
    max-width: 100%;
    max-height: 90vh;
    border-radius: 12px 12px 0 0;
  }

  .mtr-modal-header {
    padding: 1rem;
  }

  .mtr-modal-title {
    font-size: 1rem;
  }

  .mtr-modal-body {
    padding: 0.75rem 1rem;
  }

  .summary-bar {
    gap: 1rem;
    padding: 0.875rem 1rem;
    flex-wrap: wrap;
  }

  .stat-value {
    font-size: 1.15rem;
  }

  .route-diff-columns {
    grid-template-columns: 1fr;
  }

  .traceroute-header {
    flex-direction: column;
    align-items: flex-start;
    gap: 0.35rem;
    padding: 0.5rem 0.75rem;
  }

  .pagination .page-link {
    padding: 0.5rem 0.75rem;
    min-width: 2.5rem;
    text-align: center;
  }
}
</style>

