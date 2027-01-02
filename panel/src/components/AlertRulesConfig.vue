<script lang="ts" setup>
import { ref, onMounted, reactive, computed } from "vue";
import { AgentService, AlertRuleService, ProbeService, type AlertRule, type AlertRuleInput } from "@/services/apiService";
import type { Agent, Probe } from "@/types";
import { describeProbe } from "@/utils/serviceResults";
import { confirmDialog } from "@/composables/useConfirm";
import { errorMessage } from "@/utils/errors";
import { ALERT_METRICS, ALERT_METRIC_GROUPS, alertMetric, describeCondition, describeCooldown, describeScope, metricScope } from "./alertMetrics";

const props = defineProps<{
  workspaceId: number | string;
}>();

const emit = defineEmits<{
  (e: 'updated'): void;
}>();

const state = reactive({
  rules: [] as AlertRule[],
  loading: true,
  saving: false,
  error: null as string | null,
  showForm: false,
  editingRule: null as AlertRule | null,
  agents: [] as Agent[],
  probesByAgent: {} as Record<number, Probe[]>,
  probesLoading: false,
});

type ScopeMode = 'workspace' | 'agent' | 'probe';

const form = reactive<AlertRuleInput & { hasSecondCondition?: boolean; scopeMode: ScopeMode; agent_id: number; probe_id: number; cooldown_minutes: number }>({
  name: '',
  description: '',
  metric: 'packet_loss',
  operator: 'gt',
  threshold: 1,
  severity: 'warning',
  // Compound condition fields
  metric2: undefined,
  operator2: undefined,
  threshold2: undefined,
  logical_op: 'OR',
  hasSecondCondition: false,
  enabled: true,
  notify_panel: true,
  notify_email: false,
  notify_webhook: false,
  notify_resolved: true,
  webhook_url: '',
  webhook_secret: '',
  scopeMode: 'workspace',
  agent_id: 0,
  probe_id: 0,
  cooldown_minutes: 5,
});

const metrics = ALERT_METRICS;

// A second condition is checked on the same ping or simulated-traffic result
// as the first, so both must be metrics those results carry.
const COMPOUND_METRICS = ['packet_loss', 'latency', 'jitter', 'mos'];
const compoundMetrics = ALERT_METRICS.filter(m => COMPOUND_METRICS.includes(m.value));

const operators = [
  { value: 'gt', label: '>' },
  { value: 'gte', label: '≥' },
  { value: 'lt', label: '<' },
  { value: 'lte', label: '≤' },
  { value: 'eq', label: '=' },
];

const logicalOperators = [
  { value: 'OR', label: 'OR' },
  { value: 'AND', label: 'AND' },
];

// What stops the rule being saved, in the order the form asks for it.
const formProblem = computed(() => {
  if (!form.name.trim()) return 'Give the rule a name.';
  if (!(form.threshold >= 0)) return 'The threshold must be zero or more.';
  if (scopeKind.value !== 'workspace') {
    if (form.scopeMode !== 'workspace' && !form.agent_id) return 'Choose the agent this rule applies to.';
    if (form.scopeMode === 'probe' && !form.probe_id) return 'Choose the probe this rule applies to.';
  }
  if (!(form.cooldown_minutes >= 0) || form.cooldown_minutes > 1440) return 'Time between alerts must be between 0 and 1440 minutes.';
  if (form.notify_webhook && !/^https?:\/\/\S+$/i.test((form.webhook_url || '').trim())) return 'Enter the webhook URL, starting with http:// or https://.';
  return '';
});
const isFormValid = computed(() => formProblem.value === '');

const selectedMetricUnit = computed(() => {
  return metrics.find(m => m.value === form.metric)?.unit || '';
});

const selectedMetric = computed(() => alertMetric(form.metric));
const canCompound = computed(() => COMPOUND_METRICS.includes(form.metric));

// ---- Scope: which agents and probes the rule covers ----
const scopeKind = computed(() => metricScope(form.metric));
const scopeModes = computed(() => {
  const all = scopeKind.value === 'agent' ? 'All agents' : 'All probes';
  const modes: { value: ScopeMode; label: string }[] = [
    { value: 'workspace', label: all },
    { value: 'agent', label: 'One agent' },
  ];
  if (scopeKind.value === 'path') modes.push({ value: 'probe', label: 'One probe' });
  return modes;
});

const scopeHint = computed(() => {
  const path = scopeKind.value === 'path';
  if (form.scopeMode === 'probe') return 'Checks this probe only. A two-way probe is checked in each direction, and each direction alerts on its own.';
  if (form.scopeMode === 'agent') {
    return path
      ? 'Checks the probes this agent runs, and the return direction of probes other agents run toward it.'
      : 'Checks this agent only.';
  }
  return path
    ? 'Checks every probe in the workspace. Each probe and direction gets its own alert.'
    : 'Checks every agent in the workspace. Each agent gets its own alert.';
});

// Probes that produce results a rule can be checked against.
const NOT_RULE_TARGETS = ['NETINFO', 'SYSINFO', 'SPEEDTEST', 'SPEEDTEST_SERVERS'];
const scopeProbes = computed(() =>
  (state.probesByAgent[form.agent_id] || []).filter(p => !p.server && !NOT_RULE_TARGETS.includes(p.type)));

const agentName = (id: number) => state.agents.find(a => a.id === id)?.name;

function probeText(p: Probe): string {
  const t: any = p.targets?.[0];
  const toAgent = t?.agent_id ? agentName(t.agent_id) ?? `agent #${t.agent_id}` : '';
  const what = toAgent || describeProbe(p);
  const kind = p.type === 'AGENT' ? 'Agent probe' : p.type;
  return what ? `${kind} to ${what}` : `${kind} #${p.id}`;
}

function probeName(id: number): string | undefined {
  for (const list of Object.values(state.probesByAgent)) {
    const p = list.find(x => x.id === id);
    if (p) return probeText(p);
  }
  return undefined;
}

async function loadAgents() {
  try {
    const all: Agent[] = [];
    for (let offset = 0; ; offset += 200) {
      const page = await AgentService.list(props.workspaceId, { limit: 200, offset });
      all.push(...(page.data || []));
      if (!page.data?.length || all.length >= (page.total || 0)) break;
    }
    state.agents = all.sort((a, b) => a.name.localeCompare(b.name));
  } catch {
    // The picker stays empty; rules still list with agent numbers.
  }
}

async function loadProbes(agentId: number) {
  if (!agentId || state.probesByAgent[agentId]) return;
  try {
    state.probesLoading = true;
    state.probesByAgent[agentId] = (await ProbeService.list(props.workspaceId, agentId)) || [];
  } catch {
    state.probesByAgent[agentId] = [];
  } finally {
    state.probesLoading = false;
  }
}

function pickScope(mode: ScopeMode) {
  form.scopeMode = mode;
  if (mode !== 'probe') form.probe_id = 0;
  if (mode === 'workspace') form.agent_id = 0;
  if (mode === 'probe') loadProbes(form.agent_id);
}

function onAgentPicked() {
  form.probe_id = 0;
  if (form.scopeMode === 'probe') loadProbes(form.agent_id);
}

// A metric that cannot be narrowed that far falls back to the widest scope
// it still supports.
function fitScopeToMetric() {
  if (scopeKind.value === 'workspace') pickScope('workspace');
  else if (scopeKind.value === 'agent' && form.scopeMode === 'probe') pickScope('agent');
}

// Picking a metric starts the rule with a comparison that makes sense for
// it: "below 3.6" for call quality, "over 10 minutes" for a silent path.
// Runs on the user's own change only, so opening a saved rule keeps its values.
function onMetricPicked() {
  const m = selectedMetric.value;
  if (!m) return;
  form.operator = m.operator;
  form.threshold = m.threshold;
  fitScopeToMetric();
  if (!canCompound.value) {
    form.hasSecondCondition = false;
    form.metric2 = undefined;
    form.operator2 = undefined;
    form.threshold2 = undefined;
  }
}

async function loadRules() {
  try {
    state.loading = true;
    state.rules = await AlertRuleService.list(props.workspaceId);
    // Names for the probes that rules are narrowed to.
    const owners = new Set(state.rules.filter(r => r.probe_id && r.agent_id).map(r => r.agent_id!));
    owners.forEach(id => loadProbes(id));
  } catch (e: any) {
    state.error = errorMessage(e, 'Failed to load alert rules');
  } finally {
    state.loading = false;
  }
}

function openCreateForm() {
  state.editingRule = null;
  Object.assign(form, {
    name: '',
    description: '',
    metric: 'packet_loss',
    operator: 'gt',
    threshold: 2,
    severity: 'warning',
    metric2: undefined,
    operator2: undefined,
    threshold2: undefined,
    logical_op: 'OR',
    hasSecondCondition: false,
    enabled: true,
    notify_panel: true,
    notify_email: false,
    notify_webhook: false,
    notify_resolved: true,
    webhook_url: '',
    webhook_secret: '',
    scopeMode: 'workspace',
    agent_id: 0,
    probe_id: 0,
    cooldown_minutes: 5,
  });
  state.showForm = true;
}

// The rules most workspaces want first. Each opens the form filled in, to
// adjust and save.
const suggestions = [
  { metric: 'path_silent', name: 'Path stopped reporting' },
  { metric: 'offline', name: 'Agent offline' },
  { metric: 'packet_loss', name: 'Sustained packet loss' },
  { metric: 'mos', name: 'Poor call quality' },
];

function openSuggested(sug: { metric: string; name: string }) {
  openCreateForm();
  form.name = sug.name;
  form.metric = sug.metric as typeof form.metric;
  onMetricPicked();
}

function openEditForm(rule: AlertRule) {
  state.editingRule = rule;
  const hasCompound = !!rule.metric2;
  Object.assign(form, {
    name: rule.name,
    description: rule.description || '',
    metric: rule.metric,
    operator: rule.operator,
    threshold: rule.threshold,
    severity: rule.severity,
    metric2: rule.metric2,
    operator2: rule.operator2,
    threshold2: rule.threshold2,
    logical_op: rule.logical_op || 'OR',
    hasSecondCondition: hasCompound,
    enabled: rule.enabled,
    notify_panel: rule.notify_panel,
    notify_email: rule.notify_email,
    notify_webhook: rule.notify_webhook,
    notify_resolved: rule.notify_resolved ?? true,
    webhook_url: rule.webhook_url || '',
    webhook_secret: '',
    scopeMode: rule.probe_id ? 'probe' : rule.agent_id ? 'agent' : 'workspace',
    agent_id: rule.agent_id || 0,
    probe_id: rule.probe_id || 0,
    cooldown_minutes: rule.cooldown_minutes ?? 5,
  });
  fitScopeToMetric();
  if (form.scopeMode === 'probe') loadProbes(form.agent_id);
  state.showForm = true;
}

// What is sent to the controller. Scope IDs of 0 clear the scope, and an
// empty secret keeps the one already stored.
function rulePayload(): AlertRuleInput {
  const { hasSecondCondition, scopeMode, webhook_secret, ...rest } = form;
  const narrowed = scopeKind.value !== 'workspace' && scopeMode !== 'workspace';
  const body: AlertRuleInput = {
    ...rest,
    name: form.name.trim(),
    webhook_url: (form.webhook_url || '').trim(),
    agent_id: narrowed ? form.agent_id : 0,
    probe_id: narrowed && scopeMode === 'probe' && scopeKind.value === 'path' ? form.probe_id : 0,
  };
  if (webhook_secret) body.webhook_secret = webhook_secret;
  return body;
}

function closeForm() {
  state.showForm = false;
  state.editingRule = null;
}

async function saveRule() {
  if (!isFormValid.value) return;
  
  try {
    state.saving = true;
    if (state.editingRule) {
      await AlertRuleService.update(props.workspaceId, state.editingRule.id, rulePayload());
    } else {
      await AlertRuleService.create(props.workspaceId, rulePayload());
    }
    await loadRules();
    closeForm();
    emit('updated');
  } catch (e: any) {
    state.error = errorMessage(e, 'Failed to save rule');
  } finally {
    state.saving = false;
  }
}

async function deleteRule(rule: AlertRule) {
  const ok = await confirmDialog({
    title: 'Delete alert rule?',
    message: `"${rule.name}" will stop alerting. Existing alerts it raised are kept.`,
    confirmLabel: 'Delete rule',
    destructive: true,
  });
  if (!ok) return;
  
  try {
    await AlertRuleService.remove(props.workspaceId, rule.id);
    await loadRules();
    emit('updated');
  } catch (e: any) {
    state.error = errorMessage(e, 'Failed to delete rule');
  }
}

async function toggleEnabled(rule: AlertRule) {
  try {
    await AlertRuleService.update(props.workspaceId, rule.id, { enabled: !rule.enabled });
    rule.enabled = !rule.enabled;
  } catch (e: any) {
    state.error = errorMessage(e, 'Failed to update rule');
  }
}

function getMetricIcon(metric: string) {
  return metrics.find(m => m.value === metric)?.icon || 'bi-graph-up';
}

onMounted(() => {
  loadAgents();
  loadRules();
});
</script>

<template>
  <div class="alert-rules-config">
    <!-- The empty state has its own create button; don't show two. -->
    <div v-if="state.loading || state.rules.length > 0" class="d-flex justify-content-end mb-3">
      <button class="btn btn-primary btn-sm" @click="openCreateForm">
        <i class="bi bi-plus-lg me-1"></i>Add Rule
      </button>
    </div>

    <!-- Loading -->
    <div v-if="state.loading" class="text-center py-4">
      <div class="spinner-border spinner-border-sm text-primary"></div>
    </div>

    <!-- Error -->
    <div v-else-if="state.error" class="alert alert-danger">
      {{ state.error }}
      <button class="btn-close float-end" @click="state.error = null"></button>
    </div>

    <!-- Empty State -->
    <div v-else-if="state.rules.length === 0 && !state.showForm" class="empty-state">
      <div class="empty-state-icon">
        <i class="bi bi-bell-slash"></i>
      </div>
      <h6 class="empty-state-title">No alert rules configured</h6>
      <p class="empty-state-text">
        Get notified when your agents experience issues like high packet loss, latency spikes, or go offline.
      </p>
      <button class="btn btn-primary" @click="openCreateForm">
        <i class="bi bi-plus-lg me-1"></i>Create your first rule
      </button>
      <div class="empty-state-suggestions">
        <span class="suggestion-label">Start from:</span>
        <button v-for="sug in suggestions" :key="sug.metric" type="button" class="suggestion-tag" @click="openSuggested(sug)">{{ sug.name }}</button>
      </div>
    </div>

    <!-- Rules List -->
    <div v-else class="rules-list">
      <div 
        v-for="rule in state.rules" 
        :key="rule.id" 
        class="rule-card" 
        :class="{ 
          disabled: !rule.enabled,
          'severity-warning': rule.severity === 'warning',
          'severity-critical': rule.severity === 'critical'
        }"
      >
        <div class="d-flex justify-content-between align-items-start">
          <div class="flex-grow-1">
            <div class="d-flex align-items-center gap-2 mb-1">
              <i :class="getMetricIcon(rule.metric)" class="rule-metric-icon"></i>
              <strong>{{ rule.name }}</strong>
              <span class="badge" :class="rule.severity === 'critical' ? 'bg-danger' : 'bg-warning text-dark'">
                <i :class="rule.severity === 'critical' ? 'bi bi-exclamation-octagon-fill' : 'bi bi-exclamation-triangle-fill'" class="me-1"></i>
                {{ rule.severity }}
              </span>
              <span v-if="!rule.enabled" class="badge bg-secondary">
                <i class="bi bi-pause-fill me-1"></i>Disabled
              </span>
              <span v-if="rule.metric2" class="badge bg-info">
                <i class="bi bi-layers me-1"></i>Compound
              </span>
            </div>
            <div class="rule-condition">
              <code>{{ describeCondition(rule.metric, rule.operator, rule.threshold) }}</code>
              <template v-if="rule.metric2">
                <span class="logical-badge" :class="rule.logical_op === 'AND' ? 'and' : 'or'">{{ rule.logical_op }}</span>
                <code>{{ describeCondition(rule.metric2, rule.operator2, rule.threshold2) }}</code>
              </template>
            </div>
            <div class="rule-scope-line" data-testid="rule-scope-line">
              <span><i class="bi bi-bullseye" aria-hidden="true"></i> {{ describeScope(rule, agentName, probeName) }}</span>
              <span><i class="bi bi-hourglass-split" aria-hidden="true"></i> {{ describeCooldown(rule.cooldown_minutes) }}</span>
            </div>
            <div class="mt-2 rule-channels">
              <span v-if="rule.notify_panel" class="channel-badge panel">
                <i class="bi bi-display"></i> Panel
              </span>
              <span v-if="rule.notify_email" class="channel-badge email">
                <i class="bi bi-envelope"></i> Email
              </span>
              <span v-if="rule.notify_webhook" class="channel-badge webhook">
                <i class="bi bi-send"></i> Webhook
              </span>
              <span v-if="(rule.notify_email || rule.notify_webhook) && rule.notify_resolved" class="channel-badge cleared">
                <i class="bi bi-check2-circle"></i> When cleared
              </span>
            </div>
          </div>
          <div class="btn-group btn-group-sm">
            <button class="btn btn-outline-secondary" @click="toggleEnabled(rule)" :title="rule.enabled ? 'Disable' : 'Enable'" :aria-label="rule.enabled ? 'Disable' : 'Enable'">
              <i :class="rule.enabled ? 'bi bi-pause' : 'bi bi-play'"></i>
            </button>
            <button class="btn btn-outline-secondary" @click="openEditForm(rule)" title="Edit" aria-label="Edit">
              <i class="bi bi-pencil"></i>
            </button>
            <button class="btn btn-outline-danger" @click="deleteRule(rule)" title="Delete" aria-label="Delete">
              <i class="bi bi-trash"></i>
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- Form Modal -->
    <Transition name="modal">
      <div v-if="state.showForm" class="rule-form-overlay" @click.self="closeForm">
        <div class="rule-form-modal">
          <div class="modal-header">
            <h6 class="modal-title">
              <i :class="state.editingRule ? 'bi bi-pencil-square' : 'bi bi-plus-circle'" class="me-2"></i>
              {{ state.editingRule ? 'Edit' : 'Create' }} Alert Rule
            </h6>
            <button class="btn-close btn-close-white" @click="closeForm"></button>
          </div>
          <div class="modal-body">
            <!-- Name -->
            <div class="form-section">
              <div class="form-section-header">
                <i class="bi bi-tag"></i>
                <span>Rule Identity</span>
              </div>
              <div class="mb-3">
                <label class="form-label">Rule Name <span class="text-danger">*</span></label>
                <input v-model="form.name" type="text" class="form-control" placeholder="e.g., High Packet Loss Alert">
              </div>
            </div>

            <!-- Condition Section -->
            <div class="form-section">
              <div class="form-section-header">
                <i class="bi bi-sliders"></i>
                <span>Trigger Condition</span>
              </div>
              
              <div class="condition-box primary">
                <div class="row g-2">
                  <div class="col-12">
                    <label class="form-label">Metric</label>
                    <select v-model="form.metric" class="form-select" @change="onMetricPicked">
                      <optgroup v-for="g in ALERT_METRIC_GROUPS" :key="g.category" :label="g.label">
                        <option v-for="m in metrics.filter(m => m.category === g.category)" :key="m.value" :value="m.value">{{ m.label }}</option>
                      </optgroup>
                    </select>
                  </div>
                  <template v-if="!selectedMetric?.event">
                    <div class="col-5">
                      <label class="form-label">Operator</label>
                      <select v-model="form.operator" class="form-select">
                        <option v-for="o in operators" :key="o.value" :value="o.value">{{ o.label }}</option>
                      </select>
                    </div>
                    <div class="col-7">
                      <label class="form-label">Threshold</label>
                      <div class="input-group">
                        <input v-model.number="form.threshold" type="number" class="form-control" step="0.1" min="0">
                        <span v-if="selectedMetricUnit" class="input-group-text">{{ selectedMetricUnit }}</span>
                      </div>
                    </div>
                  </template>
                  <div v-else class="col-12">
                    <div class="rule-event-note">Fires when it happens. There is no number to set.</div>
                  </div>
                </div>
                <p v-if="selectedMetric" class="rule-hint" data-testid="rule-hint">{{ selectedMetric.hint }}</p>
              </div>

              <!-- Compound Condition Toggle -->
              <div v-if="canCompound" class="compound-toggle">
                <button 
                  type="button" 
                  class="btn btn-sm" 
                  :class="form.hasSecondCondition ? 'btn-outline-primary active' : 'btn-outline-secondary'"
                  @click="form.hasSecondCondition = !form.hasSecondCondition; if (!form.hasSecondCondition) { form.metric2 = undefined; form.operator2 = undefined; form.threshold2 = undefined; }"
                >
                  <i class="bi bi-plus-circle me-1"></i>
                  {{ form.hasSecondCondition ? 'Remove second condition' : 'Add second condition' }}
                </button>
              </div>

              <!-- Secondary Condition -->
              <Transition name="slide">
                <div v-if="form.hasSecondCondition" class="compound-section">
                  <div class="logical-op-toggle">
                    <button 
                      type="button" 
                      class="btn btn-sm" 
                      :class="form.logical_op === 'AND' ? 'btn-primary' : 'btn-outline-secondary'"
                      @click="form.logical_op = 'AND'"
                    >
                      AND
                    </button>
                    <button 
                      type="button" 
                      class="btn btn-sm" 
                      :class="form.logical_op === 'OR' ? 'btn-primary' : 'btn-outline-secondary'"
                      @click="form.logical_op = 'OR'"
                    >
                      OR
                    </button>
                  </div>
                  <div class="condition-box secondary">
                    <div class="row g-2">
                      <div class="col-5">
                        <label class="form-label small text-muted">Second Metric</label>
                        <select v-model="form.metric2" class="form-select form-select-sm">
                          <option v-for="m in compoundMetrics" :key="m.value" :value="m.value">{{ m.label }}</option>
                        </select>
                      </div>
                      <div class="col-3">
                        <label class="form-label small text-muted">Operator</label>
                        <select v-model="form.operator2" class="form-select form-select-sm">
                          <option v-for="o in operators" :key="o.value" :value="o.value">{{ o.label }}</option>
                        </select>
                      </div>
                      <div class="col-4">
                        <label class="form-label small text-muted">Threshold</label>
                        <input v-model.number="form.threshold2" type="number" class="form-control form-control-sm" step="0.1" min="0">
                      </div>
                    </div>
                  </div>
                  <div class="compound-hint">
                    <i class="bi bi-info-circle"></i>
                    {{ form.logical_op === 'OR' ? 'Alert triggers if EITHER condition is met' : 'Alert triggers if BOTH conditions are met' }}
                  </div>
                </div>
              </Transition>
            </div>

            <!-- Scope -->
            <div v-if="scopeKind !== 'workspace'" class="form-section" data-testid="rule-scope">
              <div class="form-section-header">
                <i class="bi bi-bullseye"></i>
                <span>Applies To</span>
              </div>
              <div class="scope-modes" role="radiogroup" aria-label="What the rule applies to">
                <button
                  v-for="m in scopeModes"
                  :key="m.value"
                  type="button"
                  class="scope-mode"
                  :class="{ active: form.scopeMode === m.value }"
                  role="radio"
                  :aria-checked="form.scopeMode === m.value"
                  @click="pickScope(m.value)"
                >{{ m.label }}</button>
              </div>
              <div v-if="form.scopeMode !== 'workspace'" class="row g-2 mt-1">
                <div :class="form.scopeMode === 'probe' ? 'col-sm-5' : 'col-12'">
                  <label class="form-label" for="rule-scope-agent">Agent</label>
                  <select id="rule-scope-agent" v-model.number="form.agent_id" class="form-select" @change="onAgentPicked">
                    <option :value="0" disabled>Choose an agent</option>
                    <option v-if="form.agent_id && !agentName(form.agent_id)" :value="form.agent_id">Agent #{{ form.agent_id }}</option>
                    <option v-for="a in state.agents" :key="a.id" :value="a.id">{{ a.name }}</option>
                  </select>
                </div>
                <div v-if="form.scopeMode === 'probe'" class="col-sm-7">
                  <label class="form-label" for="rule-scope-probe">Probe</label>
                  <select id="rule-scope-probe" v-model.number="form.probe_id" class="form-select" :disabled="!form.agent_id || state.probesLoading">
                    <option :value="0" disabled>{{ !form.agent_id ? 'Choose an agent first' : state.probesLoading ? 'Loading probes' : scopeProbes.length ? 'Choose a probe' : 'This agent has no probes to watch' }}</option>
                    <option v-if="form.probe_id && !scopeProbes.some(p => p.id === form.probe_id)" :value="form.probe_id">Probe #{{ form.probe_id }}</option>
                    <option v-for="p in scopeProbes" :key="p.id" :value="p.id">{{ probeText(p) }}</option>
                  </select>
                </div>
              </div>
              <p class="rule-hint">{{ scopeHint }}</p>
            </div>

            <!-- Cooldown -->
            <div class="form-section">
              <div class="form-section-header">
                <i class="bi bi-hourglass-split"></i>
                <span>Repeat Alerts</span>
              </div>
              <label class="form-label" for="rule-cooldown">Shortest time between alerts for the same {{ scopeKind === 'path' ? 'path' : scopeKind === 'agent' ? 'agent' : 'finding' }}</label>
              <div class="input-group cooldown-input">
                <input id="rule-cooldown" v-model.number="form.cooldown_minutes" type="number" class="form-control" min="0" max="1440" step="1">
                <span class="input-group-text">min</span>
              </div>
              <p class="rule-hint">A problem that clears and comes back inside this time does not raise a second alert, which keeps a flapping link from alerting over and over. Set 0 to alert every time.</p>
            </div>

            <!-- Severity Section -->
            <div class="form-section">
              <div class="form-section-header">
                <i class="bi bi-shield-exclamation"></i>
                <span>Severity Level</span>
              </div>
              <div class="severity-cards">
                <div 
                  class="severity-card warning" 
                  :class="{ active: form.severity === 'warning' }"
                  @click="form.severity = 'warning'"
                >
                  <div class="severity-icon">
                    <i class="bi bi-exclamation-triangle-fill"></i>
                  </div>
                  <div class="severity-content">
                    <div class="severity-label">Warning</div>
                    <div class="severity-desc">Non-critical issue that needs attention</div>
                  </div>
                  <div class="severity-check" v-if="form.severity === 'warning'">
                    <i class="bi bi-check-circle-fill"></i>
                  </div>
                </div>
                <div 
                  class="severity-card critical" 
                  :class="{ active: form.severity === 'critical' }"
                  @click="form.severity = 'critical'"
                >
                  <div class="severity-icon">
                    <i class="bi bi-exclamation-octagon-fill"></i>
                  </div>
                  <div class="severity-content">
                    <div class="severity-label">Critical</div>
                    <div class="severity-desc">Urgent issue requiring immediate action</div>
                  </div>
                  <div class="severity-check" v-if="form.severity === 'critical'">
                    <i class="bi bi-check-circle-fill"></i>
                  </div>
                </div>
              </div>
            </div>

            <!-- Notification Channels -->
            <div class="form-section">
              <div class="form-section-header">
                <i class="bi bi-megaphone"></i>
                <span>Notification Channels</span>
              </div>
              <div class="notification-channels">
                <div class="channel-card" :class="{ active: true, disabled: true }">
                  <div class="channel-icon panel">
                    <i class="bi bi-display"></i>
                  </div>
                  <div class="channel-content">
                    <div class="channel-label">Panel</div>
                    <div class="channel-desc">Always enabled</div>
                  </div>
                  <div class="channel-toggle">
                    <i class="bi bi-check-circle-fill text-success"></i>
                  </div>
                </div>
                <div 
                  class="channel-card" 
                  :class="{ active: form.notify_email }"
                  @click="form.notify_email = !form.notify_email"
                >
                  <div class="channel-icon email">
                    <i class="bi bi-envelope"></i>
                  </div>
                  <div class="channel-content">
                    <div class="channel-label">Email</div>
                    <div class="channel-desc">Notify workspace members</div>
                  </div>
                  <div class="channel-toggle">
                    <i :class="form.notify_email ? 'bi bi-check-circle-fill text-success' : 'bi bi-circle text-muted'"></i>
                  </div>
                </div>
                <div 
                  class="channel-card" 
                  :class="{ active: form.notify_webhook }"
                  @click="form.notify_webhook = !form.notify_webhook"
                >
                  <div class="channel-icon webhook">
                    <i class="bi bi-send"></i>
                  </div>
                  <div class="channel-content">
                    <div class="channel-label">Webhook</div>
                    <div class="channel-desc">Send to external service</div>
                  </div>
                  <div class="channel-toggle">
                    <i :class="form.notify_webhook ? 'bi bi-check-circle-fill text-success' : 'bi bi-circle text-muted'"></i>
                  </div>
                </div>
              </div>

              <!-- Webhook URL (conditional) -->
              <Transition name="slide">
                <div v-if="form.notify_webhook" class="webhook-url-input">
                  <label class="form-label" for="rule-webhook-url">Webhook URL</label>
                  <input id="rule-webhook-url" v-model="form.webhook_url" type="url" class="form-control" placeholder="https://example.com/webhook">
                  <label class="form-label mt-3" for="rule-webhook-secret">Signing secret <span class="optional">optional</span></label>
                  <input
                    id="rule-webhook-secret"
                    v-model="form.webhook_secret"
                    type="password"
                    class="form-control"
                    autocomplete="new-password"
                    :placeholder="state.editingRule?.has_webhook_secret ? 'A secret is set. Leave blank to keep it.' : 'Used to sign each request'"
                  >
                  <p class="rule-hint">With a secret, each request carries an <code>X-NetWatcher-Signature</code> header (HMAC-SHA256 of the body) so the receiver can check it came from here. The body's <code>event</code> field is <code>triggered</code> or <code>resolved</code>.</p>
                </div>
              </Transition>

              <label v-if="form.notify_email || form.notify_webhook" class="cleared-option" data-testid="rule-notify-resolved">
                <input v-model="form.notify_resolved" type="checkbox" class="form-check-input">
                <span>
                  <span class="cleared-title">Also notify when the alert clears</span>
                  <span class="cleared-desc">Sends a second message saying the problem ended and how long it lasted. Alerts resolved by hand in the panel send nothing.</span>
                </span>
              </label>
            </div>

            <!-- Description -->
            <div class="form-section last">
              <div class="form-section-header">
                <i class="bi bi-text-paragraph"></i>
                <span>Description (optional)</span>
              </div>
              <textarea v-model="form.description" class="form-control" rows="2" placeholder="Add notes or context for this alert rule..."></textarea>
            </div>
          </div>
          <div class="modal-footer">
            <span v-if="formProblem" class="form-problem" data-testid="rule-form-problem">{{ formProblem }}</span>
            <button class="btn btn-secondary" @click="closeForm" :disabled="state.saving">
              Cancel
            </button>
            <button class="btn btn-primary" @click="saveRule" :disabled="!isFormValid || state.saving">
              <span v-if="state.saving" class="spinner-border spinner-border-sm me-1"></span>
              <i v-else :class="state.editingRule ? 'bi bi-check-lg' : 'bi bi-plus-lg'" class="me-1"></i>
              {{ state.editingRule ? 'Update Rule' : 'Create Rule' }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
/* Base Layout */
.rules-list {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

/* Empty State */
.empty-state {
  text-align: center;
  padding: 2.5rem 1rem;
  background: linear-gradient(135deg, var(--nw-surface-sunken) 0%, var(--nw-surface) 100%);
  border-radius: 1rem;
  border: 2px dashed var(--nw-border);
}

.empty-state-icon {
  font-size: 3rem;
  color: var(--bs-primary);
  opacity: 0.6;
  margin-bottom: 1rem;
}

.empty-state-title {
  color: var(--nw-text);
  margin-bottom: 0.5rem;
}

.empty-state-text {
  color: var(--nw-text-muted);
  max-width: 320px;
  margin: 0 auto 1.5rem;
  font-size: 0.9rem;
}

.empty-state-suggestions {
  margin-top: 1.5rem;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.suggestion-label {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

button.suggestion-tag {
  cursor: pointer;
}

button.suggestion-tag:hover,
button.suggestion-tag:focus-visible {
  border-color: var(--bs-primary);
  color: var(--bs-primary);
}

.suggestion-tag {
  font-size: 0.7rem;
  padding: 0.25rem 0.5rem;
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 1rem;
  color: var(--nw-text-muted);
}

/* Rule Cards */
.rule-card {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 0.75rem;
  padding: 1rem 1.25rem;
  transition: all 0.2s ease;
  position: relative;
  overflow: hidden;
}

.rule-card::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 4px;
  background: var(--nw-border);
  transition: background 0.2s ease;
}

.rule-card.severity-warning::before {
  background: var(--bs-warning);
}

.rule-card.severity-critical::before {
  background: var(--bs-danger);
}

.rule-card:hover {
  border-color: var(--bs-primary);
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
  transform: translateY(-1px);
}

.rule-card.disabled {
  opacity: 0.6;
}

.rule-metric-icon {
  color: var(--nw-accent);
  font-size: 1.1rem;
}

.rule-condition {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
  margin-top: 0.25rem;
}

.rule-condition code {
  font-size: 0.8rem;
  padding: 0.2rem 0.5rem;
  background: var(--nw-surface-sunken);
  border-radius: 0.25rem;
  color: var(--nw-text);
}

.logical-badge {
  font-size: 0.65rem;
  font-weight: 700;
  padding: 0.15rem 0.4rem;
  border-radius: 0.25rem;
  text-transform: uppercase;
}

.logical-badge.and {
  background: var(--bs-primary);
  color: white;
}

.logical-badge.or {
  background: var(--bs-info);
  color: white;
}

.rule-channels {
  display: flex;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.channel-badge {
  font-size: 0.7rem;
  padding: 0.2rem 0.5rem;
  border-radius: 0.25rem;
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

.channel-badge.panel {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.channel-badge.email {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

.channel-badge.webhook {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded);
}

/* Modal Styles */
.rule-form-overlay {
  position: fixed;
  inset: 0;
  background: var(--nw-backdrop);
  backdrop-filter: blur(4px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1050;
  padding: 1rem;
}

.rule-form-modal {
  background: var(--nw-surface);
  border-radius: 1rem;
  width: 100%;
  max-width: 540px;
  max-height: 90vh;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.3);
}

.modal-header {
  padding: 1.25rem 1.5rem;
  /* Fixed brand gradient under white text: kept literal so it stays readable in both themes */
  background: linear-gradient(135deg, var(--bs-primary) 0%, #4a9eff 100%);
  color: white;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.modal-title {
  margin: 0;
  font-weight: 600;
  display: flex;
  align-items: center;
}

.modal-body {
  padding: 0;
  overflow-y: auto;
  flex: 1;
}

.modal-footer {
  padding: 1rem 1.5rem;
  border-top: 1px solid var(--nw-border);
  display: flex;
  justify-content: flex-end;
  gap: 0.75rem;
  background: var(--nw-surface-sunken);
}

/* Form Sections */
.form-section {
  padding: 1.25rem 1.5rem;
  border-bottom: 1px solid var(--nw-border);
}

.form-section.last {
  border-bottom: none;
}

.form-section-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 1rem;
  font-weight: 600;
  color: var(--nw-text);
  font-size: 0.9rem;
}

.form-section-header i {
  color: var(--nw-accent);
}

/* Condition Boxes */
.condition-box {
  background: var(--nw-surface-sunken);
  border-radius: 0.75rem;
  padding: 1rem;
  border: 1px solid var(--nw-border);
}

.rule-hint {
  margin: 0.6rem 0 0;
  font-size: 0.8125rem;
  line-height: 1.45;
  color: var(--bs-secondary-color);
  max-width: 68ch;
}

.rule-event-note {
  font-size: 0.875rem;
  color: var(--bs-secondary-color);
}

.condition-box.secondary {
  border-left: 3px solid var(--nw-accent);
}

.compound-toggle {
  margin-top: 0.75rem;
  text-align: center;
}

.compound-section {
  margin-top: 0.75rem;
}

.logical-op-toggle {
  display: flex;
  justify-content: center;
  gap: 0.25rem;
  margin-bottom: 0.75rem;
}

.logical-op-toggle .btn {
  min-width: 60px;
  font-weight: 600;
}

.compound-hint {
  margin-top: 0.75rem;
  font-size: 0.8rem;
  color: var(--nw-text-muted);
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 0.75rem;
  background: var(--nw-info-soft);
  border-radius: 0.5rem;
}

/* Severity Cards */
.severity-cards {
  display: flex;
  gap: 0.75rem;
}

.severity-card {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.875rem 1rem;
  border-radius: 0.75rem;
  border: 2px solid var(--nw-border);
  cursor: pointer;
  transition: all 0.2s ease;
  position: relative;
}

.severity-card:hover {
  border-color: var(--nw-border-strong);
}

.severity-card.warning.active {
  border-color: var(--nw-status-degraded);
  background: var(--nw-status-degraded-soft);
}

.severity-card.critical.active {
  border-color: var(--nw-status-critical);
  background: var(--nw-status-critical-soft);
}

.severity-icon {
  font-size: 1.5rem;
}

.severity-card.warning .severity-icon {
  color: var(--nw-status-degraded);
}

.severity-card.critical .severity-icon {
  color: var(--nw-status-critical);
}

.severity-content {
  flex: 1;
}

.severity-label {
  font-weight: 600;
  font-size: 0.9rem;
  color: var(--nw-text);
}

.severity-desc {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

.severity-check {
  position: absolute;
  top: 0.5rem;
  right: 0.5rem;
  font-size: 1rem;
}

.severity-card.warning .severity-check {
  color: var(--nw-status-degraded);
}

.severity-card.critical .severity-check {
  color: var(--nw-status-critical);
}

/* Notification Channels */
.notification-channels {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.channel-card {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.75rem 1rem;
  border-radius: 0.5rem;
  border: 1px solid var(--nw-border);
  cursor: pointer;
  transition: all 0.2s ease;
}

.channel-card:not(.disabled):hover {
  border-color: var(--nw-accent);
  background: var(--nw-surface-hover);
}

.channel-card.active:not(.disabled) {
  border-color: var(--nw-accent);
  background: var(--nw-accent-soft);
}

.channel-card.disabled {
  cursor: default;
  opacity: 0.7;
}

.channel-icon {
  width: 36px;
  height: 36px;
  border-radius: 0.5rem;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1rem;
}

.channel-icon.panel {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.channel-icon.email {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

.channel-icon.webhook {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded);
}

.channel-content {
  flex: 1;
}

.channel-label {
  font-weight: 500;
  font-size: 0.9rem;
  color: var(--nw-text);
}

.channel-desc {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

.rule-scope-line {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 1rem;
  margin-top: 0.4rem;
  font-size: 0.8125rem;
  color: var(--bs-secondary-color);
}

.rule-scope-line i {
  margin-right: 0.2rem;
}

.channel-badge.cleared {
  background: var(--nw-surface-sunken);
  color: var(--bs-secondary-color);
}

.scope-modes {
  display: inline-flex;
  flex-wrap: wrap;
  gap: 0.25rem;
  padding: 0.25rem;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  border-radius: 0.625rem;
}

.scope-mode {
  border: 0;
  background: transparent;
  color: var(--bs-secondary-color);
  font-size: 0.875rem;
  font-weight: 500;
  padding: 0.4rem 0.85rem;
  border-radius: 0.45rem;
  cursor: pointer;
  transition: background-color 0.15s ease, color 0.15s ease;
}

.scope-mode:hover {
  color: var(--nw-text);
}

.scope-mode.active {
  background: var(--nw-accent);
  color: #fff;
}

.scope-mode:focus-visible {
  outline: 2px solid var(--nw-accent);
  outline-offset: 2px;
}

.cooldown-input {
  max-width: 11rem;
}

.optional {
  font-weight: 400;
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
  margin-left: 0.25rem;
}

.cleared-option {
  display: flex;
  align-items: flex-start;
  gap: 0.6rem;
  margin-top: 0.9rem;
  cursor: pointer;
}

.cleared-option .form-check-input {
  margin-top: 0.2rem;
  flex-shrink: 0;
}

.cleared-title {
  display: block;
  font-size: 0.875rem;
  font-weight: 500;
  color: var(--nw-text);
}

.cleared-desc {
  display: block;
  font-size: 0.8125rem;
  line-height: 1.45;
  color: var(--bs-secondary-color);
  max-width: 64ch;
}

.rule-hint code {
  font-size: 0.92em;
  padding: 0.05rem 0.3rem;
  border-radius: 0.25rem;
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  color: inherit;
}

.form-problem {
  flex: 1 1 100%;
  text-align: right;
  margin: 0 0 0.25rem;
  font-size: 0.8125rem;
  color: var(--bs-secondary-color);
}

.webhook-url-input {
  margin-top: 0.75rem;
  padding: 0.75rem;
  background: var(--nw-surface-sunken);
  border-radius: 0.5rem;
}

/* Transitions */
.modal-enter-active {
  animation: modalIn 0.25s ease-out;
}

.modal-leave-active {
  animation: modalOut 0.2s ease-in;
}

@keyframes modalIn {
  from {
    opacity: 0;
  }
  to {
    opacity: 1;
  }
}

@keyframes modalOut {
  from {
    opacity: 1;
  }
  to {
    opacity: 0;
  }
}

.slide-enter-active,
.slide-leave-active {
  transition: all 0.25s ease;
}

.slide-enter-from,
.slide-leave-to {
  opacity: 0;
  transform: translateY(-10px);
}

/* Dark mode: only what the tokens don't already cover. Note :global() here
   unscopes the whole selector, so the form rules apply app-wide in dark mode
   (kept as-is to preserve existing behaviour). */
[data-theme="dark"] .form-label {
  color: var(--nw-text);
}

[data-theme="dark"] .form-text {
  color: var(--nw-text-muted) !important;
}

[data-theme="dark"] .form-control,
[data-theme="dark"] .form-select {
  background: var(--nw-surface-active);
  border-color: var(--nw-border-strong);
  color: var(--nw-text);
}

[data-theme="dark"] .form-control::placeholder {
  color: var(--nw-text-muted);
}

[data-theme="dark"] .form-control:focus,
[data-theme="dark"] .form-select:focus {
  background: var(--nw-surface-active);
  border-color: var(--nw-accent);
  color: var(--nw-text);
}

[data-theme="dark"] .input-group-text {
  background: var(--nw-border-strong);
  border-color: var(--nw-border-strong);
  color: var(--nw-text);
}

[data-theme="dark"] .compound-toggle .btn-outline-secondary,
[data-theme="dark"] .logical-op-toggle .btn-outline-secondary {
  border-color: var(--nw-border-strong);
  color: var(--nw-text-muted);
}

[data-theme="dark"] .compound-toggle .btn-outline-secondary:hover,
[data-theme="dark"] .compound-toggle .btn-outline-primary.active {
  background: var(--nw-accent-solid);
  border-color: var(--nw-accent);
  color: var(--nw-on-accent);
}

/* Cards sit sunken inside the modal in dark mode (transparent in light) */
[data-theme="dark"] .severity-card,
[data-theme="dark"] .channel-card {
  background: var(--nw-surface-sunken);
}

[data-theme="dark"] .suggestion-tag {
  background: var(--nw-surface-active);
  border-color: var(--nw-border-strong);
  color: var(--nw-text);
}
</style>

<!-- Unscoped dark mode styles for modal form elements -->
<style>
[data-theme="dark"] .rule-form-modal .form-control,
[data-theme="dark"] .rule-form-modal .form-select {
  background: var(--nw-surface-active) !important;
  border-color: var(--nw-border-strong) !important;
  color: var(--nw-text) !important;
}

[data-theme="dark"] .rule-form-modal .input-group-text {
  background: var(--nw-border-strong) !important;
  border-color: var(--nw-border-strong) !important;
  color: var(--nw-text) !important;
}

[data-theme="dark"] .rule-form-modal .compound-toggle .btn {
  background: transparent;
  border-color: var(--nw-border-strong);
  color: var(--nw-text-muted);
}

[data-theme="dark"] .rule-form-modal .compound-toggle .btn:hover,
[data-theme="dark"] .rule-form-modal .compound-toggle .btn.active,
[data-theme="dark"] .rule-form-modal .logical-op-toggle .btn.btn-primary {
  background: var(--nw-accent-solid);
  border-color: var(--nw-accent);
  color: var(--nw-on-accent);
}

[data-theme="dark"] .rule-form-modal .logical-op-toggle .btn {
  border-color: var(--nw-border-strong);
  color: var(--nw-text-muted);
}
</style>
