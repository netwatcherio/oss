<script lang="ts" setup>
import { ref, onMounted, onUnmounted, computed } from 'vue';
import { useRoute } from 'vue-router';
import { PublicShareService } from '@/services/apiService';
import { since } from '@/time';
import {primaryProbe, groupProbesByTarget, groupReverseProbesByOwner, type ProbeGroupByTarget } from '@/utils/probeGrouping';
import { themeService, type Theme } from '@/services/themeService';
import PageContainer from '@/components/PageContainer.vue';

const route = useRoute();
const token = computed(() => route.params.token as string);

// Session storage key for password
const getSessionKey = () => `share_password_${token.value}`;

// State
const loading = ref(true);
const error = ref<string | null>(null);
const requiresPassword = ref(false);
const passwordInput = ref('');
const passwordError = ref<string | null>(null);
const expired = ref(false);
const expiresAt = ref<string | null>(null);
const allowSpeedtest = ref(false);
const authenticatedPassword = ref<string | null>(null); // Store password after successful auth

// Agent data
const agent = ref<any>(null);
const probes = ref<any[]>([]);
const reverseProbes = ref<any[]>([]);
const agentNames = ref<Record<string | number, string>>({});  // Cache for agent names

// Computed: grouped probes by target (like Agent.vue).
// We still filter out agent groups that target this very agent — that case
// is now handled by the dedicated reverse-probes section below (driven by
// the backend's `reverse_probes` field, with redacted owner names).
const targetGroups = computed<ProbeGroupByTarget[]>(() => {
    if (!probes.value || probes.value.length === 0) return [];
    // Exclude DNS probes from the normal probe list — they have a dedicated DNS section
    const nonDnsProbes = probes.value.filter((p: any) => p.type !== 'DNS');
    const result = groupProbesByTarget(nonDnsProbes, { excludeDefaults: true, excludeServers: true });

    const currentAgentId = agent.value?.id;
    return result.groups.filter(g => {
        if (g.kind !== 'agent') return true;
        return Number(g.id) !== currentAgentId;
    });
});

// Reverse-probe groups (probes configured on OTHER agents in this workspace
// that target this agent). Owners are redacted server-side — public viewers
// don't have auth context to see other agent identities, but they DO get
// the bidirectional flag so they can tell whether return-path tests run.
const reverseGroups = computed<ProbeGroupByTarget[]>(() => {
    if (!reverseProbes.value || reverseProbes.value.length === 0) return [];
    return groupReverseProbesByOwner(reverseProbes.value);
});

// Check if agent has DNS probes
const hasDnsProbes = computed(() => {
    return probes.value.some((p: any) => p.type === 'DNS');
});

// Format expiry as human-readable relative time
function formatExpiry(dateStr: string): string {
    const expires = new Date(dateStr);
    const now = new Date();
    const diffMs = expires.getTime() - now.getTime();
    
    if (diffMs <= 0) return 'expired';
    
    const diffMinutes = Math.floor(diffMs / (1000 * 60));
    const diffHours = Math.floor(diffMs / (1000 * 60 * 60));
    const diffDays = Math.floor(diffMs / (1000 * 60 * 60 * 24));
    
    if (diffDays > 0) return `in ${diffDays} day${diffDays > 1 ? 's' : ''}`;
    if (diffHours > 0) return `in ${diffHours} hour${diffHours > 1 ? 's' : ''}`;
    if (diffMinutes > 0) return `in ${diffMinutes} minute${diffMinutes > 1 ? 's' : ''}`;
    return 'in less than a minute';
}

// Password submission
async function submitPassword() {
    passwordError.value = null;
    try {
        const result = await PublicShareService.getAgent(token.value, passwordInput.value);
        agent.value = result.agent;
        probes.value = result.probes || [];
        reverseProbes.value = result.reverse_probes || [];
        expiresAt.value = result.expires_at;
        allowSpeedtest.value = result.allow_speedtest;
        authenticatedPassword.value = passwordInput.value; // Store for subsequent requests
        requiresPassword.value = false;
        
        // Cache password in sessionStorage for this session
        sessionStorage.setItem(getSessionKey(), passwordInput.value);
        
        // Fetch agent names for AGENT-type probe groups
        await fetchAgentNames();
    } catch (err: any) {
        if (err.message === 'INVALID_PASSWORD') {
            passwordError.value = 'Incorrect password. Please try again.';
        } else {
            error.value = err.message || 'Failed to access shared agent';
        }
    }
}

// Format date
function formatDate(dateStr: string): string {
    return new Date(dateStr).toLocaleString();
}

// Get status based on last_seen_at (not updated_at)
function getAgentStatus(agent: any): 'online' | 'stale' | 'offline' {
    if (!agent?.last_seen_at) return 'offline';
    const lastSeen = new Date(agent.last_seen_at);
    const now = new Date();
    const diffMinutes = (now.getTime() - lastSeen.getTime()) / (1000 * 60);
    if (diffMinutes < 5) return 'online';
    if (diffMinutes < 30) return 'stale';
    return 'offline';
}

// Get status color
function getStatusColor(status: string): string {
    switch (status) {
        case 'online': return 'var(--nw-status-healthy)';
        case 'stale': return 'var(--nw-status-degraded)';
        default: return 'var(--nw-status-critical)';
    }
}

// Get status label
function getStatusLabel(status: string): string {
    switch (status) {
        case 'online': return 'Online';
        case 'stale': return 'Stale';
        default: return 'Offline';
    }
}

// Load shared agent data
async function loadAgent() {
    loading.value = true;
    error.value = null;
    
    try {
        // First check if password is required
        const info = await PublicShareService.getInfo(token.value);
        
        if (info.expired) {
            expired.value = true;
            expiresAt.value = info.expires_at;
            loading.value = false;
            return;
        }
        
        if (info.has_password) {
            // Check if we have a cached password in sessionStorage
            const cachedPassword = sessionStorage.getItem(getSessionKey());
            if (cachedPassword) {
                // Try to use cached password
                try {
                    const result = await PublicShareService.getAgent(token.value, cachedPassword);
                    agent.value = result.agent;
                    probes.value = result.probes || [];
                    reverseProbes.value = result.reverse_probes || [];
                    expiresAt.value = result.expires_at;
                    allowSpeedtest.value = result.allow_speedtest;
                    authenticatedPassword.value = cachedPassword;
                    
                    // Fetch agent names for AGENT-type probe groups
                    await fetchAgentNames();
                    loading.value = false;
                    return;
                } catch {
                    // Cached password invalid, clear it
                    sessionStorage.removeItem(getSessionKey());
                }
            }
            requiresPassword.value = true;
            expiresAt.value = info.expires_at;
            loading.value = false;
            return;
        }
        
        // No password required, load directly
        const result = await PublicShareService.getAgent(token.value);
        agent.value = result.agent;
        probes.value = result.probes || [];
        reverseProbes.value = result.reverse_probes || [];
        expiresAt.value = result.expires_at;
        allowSpeedtest.value = result.allow_speedtest;
        
        // Fetch agent names for AGENT-type probe groups
        await fetchAgentNames();
    } catch (err: any) {
        if (err.message === 'PASSWORD_REQUIRED') {
            requiresPassword.value = true;
        } else if (err.message === 'LINK_EXPIRED') {
            expired.value = true;
        } else if (err.message === 'LINK_NOT_FOUND') {
            error.value = 'This share link does not exist or has been revoked.';
        } else {
            error.value = err.message || 'Failed to load shared agent';
        }
    } finally {
        loading.value = false;
    }
}

// Fetch agent names for AGENT-type probe groups IN PARALLEL
async function fetchAgentNames() {
    // Collect unique agent IDs from AGENT-type probes
    const agentIds = new Set<number>();
    
    for (const p of probes.value) {
        if (p.type === 'AGENT' && p.targets) {
            for (const t of p.targets) {
                if (t.agent_id) agentIds.add(t.agent_id);
            }
        }
        // Also check if this probe belongs to another agent (reverse probe)
        if (p.agent_id && p.agent_id !== agent.value?.id) {
            agentIds.add(p.agent_id);
        }
    }
    
    // Filter out already-cached IDs
    const uncachedIds = Array.from(agentIds).filter(id => !agentNames.value[id]);
    
    if (uncachedIds.length === 0) return;
    
    // Fetch all names in parallel
    const fetchPromises = uncachedIds.map(agentId => 
        PublicShareService.getAgentName(
            token.value, 
            agentId, 
            authenticatedPassword.value || undefined
        )
        .then(result => ({ agentId, name: result.name, success: true }))
        .catch(() => ({ agentId, name: `Agent #${agentId}`, success: false }))
    );
    
    const results = await Promise.all(fetchPromises);
    
    // Update cache with results
    for (const { agentId, name } of results) {
        agentNames.value[agentId] = name;
    }
}

// Theme toggle
const currentTheme = ref<Theme>(themeService.getTheme());
let themeUnsubscribe: (() => void) | null = null;

function toggleTheme() {
    themeService.toggle();
}

onMounted(() => {
    // Subscribe to theme changes
    themeUnsubscribe = themeService.onThemeChange((theme) => {
        currentTheme.value = theme;
    });
    loadAgent();
});

onUnmounted(() => {
    if (themeUnsubscribe) {
        themeUnsubscribe();
        themeUnsubscribe = null;
    }
});
</script>

<template>
    <div class="shared-agent-page" :data-theme="currentTheme">
        <!-- Header -->
        <header class="shared-header">
            <PageContainer size="full">
                <div class="header-content">
                    <div class="brand">
                        <i class="bi bi-eye"></i>
                        <span class="brand-text">NetWatcher</span>
                        <span class="badge">Shared View</span>
                    </div>
                    <div class="header-actions">
                        <button class="theme-toggle-btn" @click="toggleTheme" :title="currentTheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'" :aria-label="currentTheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'">
                            <i :class="currentTheme === 'dark' ? 'bi bi-sun' : 'bi bi-moon'"></i>
                        </button>
                    </div>
                </div>
            </PageContainer>
        </header>
        
        <main class="shared-main">
            <PageContainer size="default">
                <!-- Loading State -->
                <div v-if="loading" class="loading-state">
                    <i class="bi bi-arrow-repeat spin"></i>
                    <p>Loading shared agent...</p>
                </div>
                
                <!-- Error State -->
                <div v-else-if="error" class="error-state">
                    <i class="bi bi-exclamation-triangle"></i>
                    <h2>Unable to Access</h2>
                    <p>{{ error }}</p>
                </div>
                
                <!-- Expired State -->
                <div v-else-if="expired" class="expired-state">
                    <i class="bi bi-clock-history"></i>
                    <h2>Link Expired</h2>
                    <p>This share link expired on {{ expiresAt ? formatDate(expiresAt) : 'an unknown date' }}.</p>
                    <p class="subtext">Contact the link owner to request a new share link.</p>
                </div>
                
                <!-- Password Required -->
                <div v-else-if="requiresPassword" class="password-state">
                    <div class="password-card">
                        <i class="bi bi-lock"></i>
                        <h2>Password Protected</h2>
                        <p>This share link requires a password to access.</p>
                        
                        <form @submit.prevent="submitPassword" class="password-form">
                            <div v-if="passwordError" class="password-error">
                                <i class="bi bi-exclamation-circle"></i>
                                {{ passwordError }}
                            </div>
                            <input 
                                type="password" 
                                v-model="passwordInput"
                                placeholder="Enter password"
                                class="password-input"
                                autofocus
                            />
                            <button type="submit" class="password-btn" :disabled="!passwordInput">
                                <i class="bi bi-unlock"></i>
                                Access Agent
                            </button>
                        </form>
                    </div>
                </div>
                
                <!-- Agent Data -->
                <div v-else-if="agent" class="agent-content">
                    <!-- Expiry Warning -->
                    <div v-if="expiresAt" class="expiry-notice">
                        <i class="bi bi-clock"></i>
                        This link expires {{ formatExpiry(expiresAt) }}
                    </div>
                    
                    <!-- Speedtest Capability Notice -->
                    <div v-if="allowSpeedtest" class="speedtest-notice">
                        <i class="bi bi-speedometer2"></i>
                        Short-term share: Speedtest capability enabled
                    </div>
                    
                    <!-- Agent Header -->
                    <div class="agent-header">
                        <div class="agent-info">
                            <h1>{{ agent.name }}</h1>
                            <p v-if="agent.description">{{ agent.description }}</p>
                            <p v-if="agent.location" class="location">
                                <i class="bi bi-geo-alt"></i>
                                {{ agent.location }}
                            </p>
                        </div>
                        <div class="agent-status" :style="{ '--status-color': getStatusColor(getAgentStatus(agent)) }">
                            <span class="status-dot"></span>
                            {{ getStatusLabel(getAgentStatus(agent)) }}
                        </div>
                    </div>
                    
                    <!-- Agent Details Card -->
                    <div class="info-grid">
                        <div class="info-card">
                            <div class="info-label">Public IP</div>
                            <div class="info-value">{{ agent.public_ip || 'N/A' }}</div>
                        </div>
                        <div class="info-card">
                            <div class="info-label">Version</div>
                            <div class="info-value">{{ agent.version || 'N/A' }}</div>
                        </div>
                        <div class="info-card">
                            <div class="info-label">Last Seen</div>
                            <div class="info-value">{{ agent.last_seen_at ? since(agent.last_seen_at, true) : 'Never' }}</div>
                        </div>
                        <div class="info-card">
                            <div class="info-label">Status</div>
                            <div class="info-value">{{ agent.initialized ? 'Initialized' : 'Pending Setup' }}</div>
                        </div>
                    </div>
                    
                    <!-- Probes Section - Grouped like Agent.vue -->
                    <div class="probes-section">
                        <h2>
                            <i class="bi bi-diagram-3"></i>
                            Active Probes
                            <span class="probe-count">{{ probes.length }}</span>
                        </h2>
                        
                        <div v-if="targetGroups.length === 0 && probes.length === 0" class="no-probes">
                            <i class="bi bi-inbox"></i>
                            <p>No probes configured for this agent.</p>
                        </div>
                        
                        <!-- Grouped Probes Display (static cards like Agent.vue) -->
                        <div v-else-if="targetGroups.length > 0" class="probes-grid">
                            <router-link 
                                v-for="g in targetGroups" 
                                :key="g.key" 
                                :to="{ name: 'sharedProbe', params: { token, probeId: primaryProbe(g.probes)?.id } }"
                                class="probe-card"
                            >
                                <div class="probe-link">
                                    <div class="probe-header">
                                        <div class="probe-icon">
                                            <i :class="g.kind === 'agent' ? 'bi bi-robot' 
                                                : g.kind === 'host' ? 'bi bi-diagram-2' 
                                                : 'bi bi-cpu'"></i>
                                        </div>
                                    </div>
                                    
                                    <div class="probe-content">
                                        <h6 class="probe-title">
                                            <span v-if="g.kind==='host'">{{ g.label }}</span>
                                            <span v-else-if="g.kind==='agent'">{{ agentNames[g.id] || `Agent #${g.id}` }}</span>
                                            <span v-else>Local Probes</span>
                                        </h6>
                                        
                                        <div class="probe-types">
                                            <span v-for="t in g.types" :key="t" class="probe-type-badge" :class="t.toLowerCase()">
                                                {{ t }} ({{ g.perType[t]?.count || 0 }})
                                            </span>
                                        </div>
                                        
                                        <div class="probe-stats">
                                            <div class="probe-stat">
                                                <i class="bi bi-collection"></i>
                                                <span>{{ g.countProbes }} probe{{ g.countProbes !== 1 ? 's' : '' }}</span>
                                            </div>
                                        </div>
                                    </div>
                                    
                                    <i class="bi bi-chevron-right probe-arrow"></i>
                                </div>
                            </router-link>
                        </div>
                        
                        <!-- Fallback: Individual probes if grouping returns empty -->
                        <div v-else class="probes-grid">
                            <div v-for="probe in probes" :key="probe.id" class="probe-card">
                                <div class="probe-header">
                                    <span class="probe-type" :class="probe.type?.toLowerCase()">
                                        {{ probe.type }}
                                    </span>
                                    <span v-if="!probe.enabled" class="probe-disabled">
                                        Disabled
                                    </span>
                                </div>
                                <div class="probe-name">Probe #{{ probe.id }}</div>
                                <div v-if="probe.targets && probe.targets.length > 0" class="probe-targets">
                                    <span v-for="(target, idx) in probe.targets.slice(0, 3)" :key="idx" class="target-badge">
                                        {{ target.target || (target.agent_id ? `Agent #${target.agent_id}` : 'N/A') }}
                                    </span>
                                    <span v-if="probe.targets.length > 3" class="more-targets">
                                        +{{ probe.targets.length - 3 }} more
                                    </span>
                                </div>
                                <div class="probe-meta">
                                    <span><i class="bi bi-clock"></i> {{ probe.interval_sec || probe.interval || '?' }}s interval</span>
                                </div>
                            </div>
                        </div>
                    </div>

                    <!-- Reverse Probes (configured on other agents, targeting this one).
                         On public share links the owner is redacted to "Another agent".
                         Bidirectional flag is preserved so the viewer knows whether
                         return-path tests are actually running for them. -->
                    <div v-if="reverseGroups.length > 0" class="probes-section reverse-probes-section">
                        <h2>
                            <i class="bi bi-link-45deg"></i>
                            Probes Targeting This Agent
                            <span class="probe-count">{{ reverseGroups.length }}</span>
                        </h2>
                        <p class="section-subtitle">
                            Configured on other agents in this workspace. Owner names are hidden on this public share.
                        </p>
                        <div class="probes-grid">
                            <div
                                v-for="g in reverseGroups"
                                :key="g.key"
                                class="probe-card reverse-probe-card"
                            >
                                <div class="probe-link reverse-probe-link">
                                    <div class="probe-header">
                                        <div class="probe-icon reverse-icon">
                                            <i class="bi bi-link-45deg"></i>
                                        </div>
                                    </div>
                                    <div class="probe-content">
                                        <h6 class="probe-title">
                                            <span class="reverse-owner-label">Configured on</span>
                                            <span class="reverse-owner-name">{{ g.reverseOwner?.agentName }}</span>
                                        </h6>
                                        <div class="probe-types">
                                            <span
                                                v-for="t in g.types"
                                                :key="t"
                                                class="probe-type-badge"
                                                :class="t.toLowerCase()"
                                            >
                                                {{ t }} ({{ g.perType[t]?.count || 0 }})
                                            </span>
                                        </div>
                                        <div class="probe-stats">
                                            <div class="probe-stat">
                                                <i :class="g.reverseOwner?.bidirectional ? 'bi bi-arrow-left-right' : 'bi bi-arrow-right'"></i>
                                                <span v-if="g.reverseOwner?.bidirectional">Bidirectional — return-path tests run automatically</span>
                                                <span v-else>One-way — this agent is not running return-path tests</span>
                                            </div>
                                        </div>
                                    </div>
                                </div>
                            </div>
                        </div>
                    </div>
                    
                    <!-- DNS Monitoring Section -->
                    <div v-if="hasDnsProbes" class="dns-section">
                        <h2>
                            <i class="bi bi-globe2"></i>
                            DNS Monitoring
                        </h2>
                        <router-link :to="{ name: 'sharedDNS', params: { token } }" class="dns-card">
                            <div class="dns-card-content">
                                <div class="dns-card-icon">
                                    <i class="bi bi-globe2"></i>
                                </div>
                                <div class="dns-card-info">
                                    <h6>DNS Dashboard</h6>
                                    <p>View DNS probe results, response times, and resolver status</p>
                                </div>
                                <i class="bi bi-chevron-right dns-card-arrow"></i>
                            </div>
                        </router-link>
                    </div>

                    <!-- Footer Notice -->
                    <div class="shared-footer">
                        <p>
                            <i class="bi bi-info-circle"></i>
                            This is a read-only view. Data updates may be delayed.
                        </p>
                    </div>
                </div>
            </PageContainer>
        </main>
    </div>
</template>

<style scoped>
.shared-agent-page {
    min-height: 100vh;
    background: var(--bs-body-bg);
    color: var(--bs-body-color);
}

.shared-header {
    background: var(--bs-tertiary-bg);
    border-bottom: 1px solid var(--bs-border-color);
    padding: 1rem 0;
}

.header-content {
    display: flex;
    align-items: center;
    justify-content: space-between;
}

.header-actions {
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.theme-toggle-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    height: 44px;
    min-width: 44px;
    min-height: 44px;
    border: none;
    background: var(--bs-body-bg);
    color: var(--bs-body-color);
    border-radius: 8px;
    cursor: pointer;
    transition: all 0.2s;
}

.theme-toggle-btn:hover {
    background: var(--bs-border-color);
}

.theme-toggle-btn i {
    font-size: 1.125rem;
}

.brand {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 1.25rem;
    font-weight: 600;
}

.brand i {
    color: var(--bs-primary);
}

.brand .badge {
    background: linear-gradient(135deg, #3b82f6, #10b981); /* brand gradient */
    color: white;
    padding: 0.25rem 0.625rem;
    border-radius: 4px;
    font-size: 0.7rem;
    font-weight: 600;
    text-transform: uppercase;
    letter-spacing: 0.5px;
}

.shared-main {
    padding: 2rem 0;
}

/* Loading State */
.loading-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 4rem 2rem;
    text-align: center;
    color: var(--bs-secondary-color);
}

.loading-state i {
    font-size: 2.5rem;
    margin-bottom: 1rem;
}

/* Error / Expired States */
.error-state, .expired-state {
    text-align: center;
    padding: 4rem 2rem;
}

.error-state i, .expired-state i {
    font-size: 4rem;
    margin-bottom: 1.5rem;
    color: var(--nw-status-critical);
}

.expired-state i {
    color: var(--nw-status-degraded);
}

.error-state h2, .expired-state h2 {
    font-size: 1.5rem;
    margin-bottom: 0.75rem;
}

.error-state p, .expired-state p {
    color: var(--bs-secondary-color);
    max-width: 400px;
    margin: 0 auto;
}

.subtext {
    margin-top: 1rem !important;
    font-size: 0.875rem;
}

/* Password State */
.password-state {
    display: flex;
    justify-content: center;
    padding: 3rem 1rem;
}

.password-card {
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 12px;
    padding: 2.5rem;
    text-align: center;
    max-width: 400px;
    width: 100%;
    box-shadow: var(--bs-box-shadow);
}

.password-card i {
    font-size: 3rem;
    color: var(--bs-primary);
    margin-bottom: 1rem;
}

.password-card h2 {
    font-size: 1.25rem;
    margin-bottom: 0.5rem;
}

.password-card p {
    color: var(--bs-secondary-color);
    font-size: 0.875rem;
    margin-bottom: 1.5rem;
}

.password-form {
    display: flex;
    flex-direction: column;
    gap: 1rem;
}

.password-error {
    background: var(--nw-status-critical-soft);
    color: var(--nw-status-critical);
    padding: 0.75rem;
    border-radius: 8px;
    font-size: 0.875rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.password-input {
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 8px;
    padding: 0.875rem 1rem;
    color: var(--bs-body-color);
    font-size: 1rem;
}

.password-input:focus {
    outline: none;
    border-color: var(--bs-primary);
    box-shadow: var(--nw-focus-ring);
}

.password-btn {
    background: var(--bs-primary);
    color: white;
    border: none;
    border-radius: 8px;
    padding: 0.875rem;
    font-weight: 500;
    cursor: pointer;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    transition: all 0.2s;
}

.password-btn:hover:not(:disabled) {
    opacity: 0.9;
    transform: translateY(-1px);
}

.password-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
}

/* Agent Content */
.expiry-notice {
    background: var(--nw-status-degraded-soft);
    border: 1px solid color-mix(in srgb, var(--nw-status-degraded) 30%, transparent);
    color: var(--nw-status-degraded);
    padding: 0.75rem 1rem;
    border-radius: 8px;
    margin-bottom: 1rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.875rem;
}

.speedtest-notice {
    background: var(--nw-status-healthy-soft);
    border: 1px solid color-mix(in srgb, var(--nw-status-healthy) 30%, transparent);
    color: var(--nw-status-healthy);
    padding: 0.75rem 1rem;
    border-radius: 8px;
    margin-bottom: 1.5rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.875rem;
}

.agent-header {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 1.5rem;
    margin-bottom: 2rem;
    flex-wrap: wrap;
}

.agent-info h1 {
    font-size: 2rem;
    font-weight: 700;
    margin-bottom: 0.5rem;
}

.agent-info p {
    color: var(--bs-secondary-color);
    margin-bottom: 0.25rem;
}

.agent-info .location {
    display: flex;
    align-items: center;
    gap: 0.375rem;
}

.agent-status {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    background: var(--bs-tertiary-bg);
    padding: 0.5rem 1rem;
    border-radius: 999px;
    font-weight: 500;
    flex-shrink: 0;
}

.status-dot {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--status-color);
    box-shadow: 0 0 8px var(--status-color);
}

/* Info Grid */
.info-grid {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 1rem;
    margin-bottom: 2rem;
}

@media (min-width: 640px) {
    .info-grid {
        grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    }
}

.info-card {
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 10px;
    padding: 1rem 1.25rem;
}

.info-label {
    font-size: 0.75rem;
    color: var(--bs-secondary-color);
    text-transform: uppercase;
    letter-spacing: 0.5px;
    margin-bottom: 0.375rem;
}

.info-value {
    font-size: 1rem;
    font-weight: 500;
}

/* Probes Section */
.probes-section h2 {
    font-size: 1.25rem;
    font-weight: 600;
    margin-bottom: 1.25rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.probe-count {
    background: var(--bs-primary);
    color: white;
    padding: 0.125rem 0.5rem;
    border-radius: 4px;
    font-size: 0.8rem;
    font-weight: 500;
}

.no-probes {
    text-align: center;
    padding: 3rem;
    color: var(--bs-secondary-color);
    background: var(--bs-tertiary-bg);
    border-radius: 12px;
    border: 1px dashed var(--bs-border-color);
}

/* --- Reverse probes (configured elsewhere, targeting this agent) --- */
.reverse-probes-section {
    margin-top: 1.5rem;
    padding-top: 1.25rem;
    border-top: 1px dashed var(--bs-border-color);
}

.reverse-probes-section .section-subtitle {
    color: var(--bs-secondary-color);
    font-size: 0.9rem;
    margin: 0 0 1rem 0;
}

.reverse-probe-card {
    border-style: dashed;
    cursor: default;
}

.reverse-probe-link {
    cursor: default;
    text-decoration: none;
    color: inherit;
}

.reverse-icon {
    color: var(--bs-info);
}

.reverse-owner-label {
    display: block;
    font-size: 0.7rem;
    font-weight: 500;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--bs-secondary);
}

.reverse-owner-name {
    display: block;
    color: var(--bs-body-color);
}


.no-probes i {
    font-size: 2.5rem;
    margin-bottom: 0.75rem;
}

.probes-grid {
    display: grid;
    gap: 1rem;
    grid-template-columns: 1fr;
}

@media (min-width: 640px) {
    .probes-grid {
        grid-template-columns: repeat(2, 1fr);
    }
}

@media (min-width: 1024px) {
    .probes-grid {
        grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    }
}

.probe-card {
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 8px;
    transition: all 0.2s;
    overflow: hidden;
    text-decoration: none;
    color: inherit;
    display: block;
    cursor: pointer;
}

.probe-card:hover {
    border-color: var(--bs-primary);
    box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
    transform: translateY(-2px);
}

.probe-link {
    display: flex;
    align-items: center;
    gap: 1rem;
    padding: 1rem;
    min-height: 80px;
}

.probe-header {
    flex-shrink: 0;
}

.probe-icon {
    width: 2.5rem;
    height: 2.5rem;
    background: var(--bs-primary);
    color: white;
    border-radius: 8px;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 1.125rem;
}

.probe-content {
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    min-width: 0;
}

.probe-title {
    margin: 0;
    font-size: 1rem;
    font-weight: 600;
    line-height: 1.4;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
}

.probe-types {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem;
}

.probe-type-badge {
    display: inline-block;
    padding: 0.125rem 0.5rem;
    background: var(--bs-tertiary-bg);
    color: var(--bs-secondary-color);
    border-radius: 4px;
    font-size: 0.75rem;
    font-weight: 500;
}

.probe-type-badge.inactive {
    background: var(--nw-status-critical-soft);
    color: var(--nw-status-critical);
}

.probe-type-badge.ping { background: var(--nw-status-healthy-soft); color: var(--nw-status-healthy-fg); }
.probe-type-badge.mtr { background: var(--nw-accent-soft); color: var(--nw-accent-fg); }
.probe-type-badge.trafficsim { background: var(--nw-status-blocked-soft); color: var(--nw-status-blocked-fg); }
.probe-type-badge.agent { background: rgba(236, 72, 153, 0.2); color: #db2777; } /* pink: no token */

.probe-stats {
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    margin-top: 0.5rem;
}

.probe-stat {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.813rem;
    color: var(--bs-secondary-color);
}

.probe-stat i {
    font-size: 0.75rem;
    width: 1rem;
}

.probe-arrow {
    color: var(--bs-secondary-color);
    font-size: 1rem;
    margin-left: auto;
    flex-shrink: 0;
}

/* Mobile Card Adjustments */
@media (max-width: 639px) {
    .agent-header {
        flex-direction: column;
        gap: 1rem;
    }
    
    .agent-status {
        align-self: flex-start;
    }
    
    .probe-link {
        padding: 0.875rem;
    }
    
    .probe-icon {
        width: 2.25rem;
        height: 2.25rem;
        font-size: 1rem;
    }
}

/* Footer */
.shared-footer {
    margin-top: 3rem;
    padding-top: 1.5rem;
    border-top: 1px solid var(--bs-border-color);
    text-align: center;
}

.shared-footer p {
    color: var(--bs-secondary-color);
    font-size: 0.875rem;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
}

/* Spin Animation */
@keyframes spin {
    from { transform: rotate(0deg); }
    to { transform: rotate(360deg); }
}

.spin {
    animation: spin 1s linear infinite;
}

/* Reduced Motion */
@media (prefers-reduced-motion: reduce) {
    .spin {
        animation: none;
    }
    
    .probe-card,
    .password-btn,
    .theme-toggle-btn {
        transition: none;
    }
}

/* DNS Section */
.dns-section {
    margin-top: 2rem;
}

.dns-section h2 {
    font-size: 1.25rem;
    font-weight: 600;
    margin-bottom: 1rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.dns-section h2 i {
    color: var(--bs-primary);
}

.dns-card {
    display: block;
    text-decoration: none;
    color: inherit;
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 10px;
    transition: all 0.2s;
}

.dns-card:hover {
    border-color: var(--bs-primary);
    transform: translateY(-2px);
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
}

.dns-card-content {
    display: flex;
    align-items: center;
    gap: 1rem;
    padding: 1.25rem;
}

.dns-card-icon {
    width: 48px;
    height: 48px;
    border-radius: 10px;
    background: rgba(var(--bs-primary-rgb), 0.1);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
}

.dns-card-icon i {
    font-size: 1.25rem;
    color: var(--bs-primary);
}

.dns-card-info {
    flex: 1;
}

.dns-card-info h6 {
    margin: 0;
    font-weight: 600;
    font-size: 1rem;
}

.dns-card-info p {
    margin: 0.25rem 0 0;
    font-size: 0.8rem;
    color: var(--bs-secondary-color);
}

.dns-card-arrow {
    color: var(--bs-secondary-color);
    font-size: 1rem;
    flex-shrink: 0;
}

/* Dark mode support via data-theme attribute */
[data-theme="dark"] .password-card,
[data-theme="dark"] .info-card,
[data-theme="dark"] .probe-card {
    background: var(--bs-dark);
}

[data-theme="dark"] .shared-header {
    background: rgba(0, 0, 0, 0.2);
}

[data-theme="dark"] .dns-card {
    background: var(--bs-dark);
}
</style>