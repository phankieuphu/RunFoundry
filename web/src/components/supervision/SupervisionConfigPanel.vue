<script setup lang="ts">
import { computed, ref } from 'vue'
import { api, errorMessage } from '@/api/client'
import {
  REQUESTABLE_CAPABILITIES,
  validateSupervisionConfigLocally,
  type DecisionMode,
  type ExecutionLimits,
  type RetryPolicy,
  type SupervisionConfig,
  type SupervisionRule,
  type ValidationIssue,
} from '@/api/supervision'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import { useAuth } from '@/composables/useAuth'
import ExecutionLimitsEditor from './ExecutionLimitsEditor.vue'
import RetryPolicyEditor from './RetryPolicyEditor.vue'
import SupervisionInstructions from './SupervisionInstructions.vue'
import SupervisionRuleEditor from './SupervisionRuleEditor.vue'

const props = withDefaults(
  defineProps<{
    modelValue: SupervisionConfig
    workflowId?: string
    stepIds?: string[]
    disabled?: boolean
    readOnly?: boolean
    serverErrors?: ValidationIssue[]
    serverWarnings?: ValidationIssue[]
    showWorkflowNote?: boolean
    showValidateButton?: boolean
  }>(),
  {
    workflowId: undefined,
    stepIds: () => [],
    disabled: false,
    readOnly: false,
    serverErrors: () => [],
    serverWarnings: () => [],
    showWorkflowNote: true,
    showValidateButton: true,
  },
)

const { role } = useAuth()
const isLocked = computed(() => props.disabled || props.readOnly)

const emit = defineEmits<{
  'update:modelValue': [config: SupervisionConfig]
  validated: [result: { valid: boolean; errors: ValidationIssue[]; warnings: ValidationIssue[] }]
}>()

const rulesOpen = ref(false)
const advancedOpen = ref(false)
const validating = ref(false)
const validateError = ref('')
const localServerErrors = ref<ValidationIssue[]>([])
const localServerWarnings = ref<ValidationIssue[]>([])
const lastValidatedOk = ref(false)

const localValidation = computed(() => validateSupervisionConfigLocally(props.modelValue, props.stepIds))

const mergedErrors = computed<ValidationIssue[]>(() => {
  const combined = [...localValidation.value.errors, ...localServerErrors.value, ...props.serverErrors]
  const seen = new Set<string>()
  return combined.filter((issue) => {
    const key = `${issue.path}|${issue.code}|${issue.message}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
})

const mergedWarnings = computed<ValidationIssue[]>(() => {
  const combined = [...localValidation.value.warnings, ...localServerWarnings.value, ...props.serverWarnings]
  const seen = new Set<string>()
  return combined.filter((issue) => {
    const key = `${issue.path}|${issue.code}|${issue.message}`
    if (seen.has(key)) return false
    seen.add(key)
    return true
  })
})

const instructionsError = computed(
  () => mergedErrors.value.find((e) => e.path === 'instructions')?.message ?? '',
)

function updateConfig(patch: Partial<SupervisionConfig>) {
  lastValidatedOk.value = false
  localServerErrors.value = []
  validateError.value = ''
  emit('update:modelValue', {
    ...props.modelValue,
    ...patch,
  })
}

function updateRules(rules: SupervisionRule[]) {
  updateConfig({ rules })
}

function updateRetryPolicy(retryPolicy: RetryPolicy) {
  updateConfig({ retryPolicy })
}

function updateLimits(limits: ExecutionLimits) {
  updateConfig({ limits })
}

function toggleCapability(capId: string) {
  const current = new Set(props.modelValue.requestedCapabilities)
  if (current.has(capId)) current.delete(capId)
  else current.add(capId)
  updateConfig({ requestedCapabilities: Array.from(current) })
}

const backoffLabel = computed(() => {
  switch (props.modelValue.retryPolicy.backoff) {
    case 'fixed':
      return 'Fixed'
    case 'linear':
      return 'Linear'
    default:
      return 'Exponential'
  }
})

const fallbackLabel = computed(() =>
  props.modelValue.retryPolicy.fallback === 'stop' ? 'Stop workflow' : 'Ask for help',
)

async function runServerValidation() {
  if (validating.value || isLocked.value) return
  validateError.value = ''
  lastValidatedOk.value = false
  validating.value = true
  try {
    const res = await api.validateSupervision(props.modelValue, props.workflowId)
    localServerErrors.value = res.errors ?? []
    localServerWarnings.value = res.warnings ?? []
    lastValidatedOk.value = res.valid
    emit('validated', res)
  } catch (e) {
    validateError.value = errorMessage(e)
  } finally {
    validating.value = false
  }
}
</script>

<template>
  <div class="supervision-config-panel" data-testid="supervision-config-panel">
    <PermissionNotice
      v-if="readOnly"
      :role="role"
      message="Supervision policy settings are read-only for your role."
      required-role-hint="A Supervisor or Administrator can create or modify supervision policies."
      compact
      data-testid="supervision-policy-readonly-notice"
    />

    <p v-if="showWorkflowNote" class="workflow-note" data-testid="supervision-workflow-note">
      Workflow supervision begins automatically when a workflow run starts from this chat. Safe defaults are pre-selected—rules are optional.
    </p>

    <SupervisionInstructions
      :model-value="modelValue.instructions"
      :disabled="isLocked"
      :error="instructionsError"
      @update:model-value="updateConfig({ instructions: $event })"
    />

    <dl class="retry-summary" data-testid="supervision-retry-summary">
      <div class="summary-item">
        <dt>Automatic retries</dt>
        <dd>{{ modelValue.retryPolicy.maxRetries }}</dd>
      </div>
      <div class="summary-item">
        <dt>Initial delay</dt>
        <dd>{{ modelValue.retryPolicy.initialDelaySeconds }}s</dd>
      </div>
      <div class="summary-item">
        <dt>Backoff</dt>
        <dd>{{ backoffLabel }}</dd>
      </div>
      <div class="summary-item">
        <dt>On exhaustion</dt>
        <dd>{{ fallbackLabel }}</dd>
      </div>
      <div class="summary-item">
        <dt>Rules</dt>
        <dd>{{ modelValue.rules.length }}</dd>
      </div>
    </dl>

    <div class="panel-toggles">
      <button
        type="button"
        :class="['section-toggle', { active: rulesOpen }]"
        :aria-expanded="rulesOpen"
        data-testid="toggle-configure-rules"
        @click="rulesOpen = !rulesOpen"
      >
        {{ rulesOpen ? 'Hide rules' : 'Configure rules' }}
        <span v-if="modelValue.rules.length > 0" class="count-pill">{{ modelValue.rules.length }}</span>
      </button>

      <button
        type="button"
        :class="['section-toggle', { active: advancedOpen }]"
        :aria-expanded="advancedOpen"
        data-testid="toggle-advanced-settings"
        @click="advancedOpen = !advancedOpen"
      >
        {{ advancedOpen ? 'Hide advanced settings' : 'Advanced settings' }}
      </button>

      <button
        v-if="showValidateButton && !readOnly"
        type="button"
        class="section-toggle validate-btn"
        :disabled="isLocked || validating"
        :aria-busy="validating ? 'true' : undefined"
        data-testid="validate-supervision-btn"
        @click="runServerValidation"
      >
        {{ validating ? 'Validating…' : 'Validate policy' }}
      </button>
    </div>

    <div v-if="rulesOpen" class="collapsible-section" data-testid="rules-section">
      <SupervisionRuleEditor
        :model-value="modelValue.rules"
        :step-ids="stepIds"
        :max-loop-iterations="modelValue.limits.maxLoopIterations"
        :disabled="isLocked"
        :errors="mergedErrors"
        @update:model-value="updateRules"
      />
    </div>

    <div v-if="advancedOpen" class="collapsible-section advanced-stack" data-testid="advanced-settings-section">
      <div class="decision-mode-row">
        <label class="sub-heading" for="supervision-decision-mode">Decision strategy</label>
        <select
          id="supervision-decision-mode"
          :value="modelValue.decisionMode"
          :disabled="isLocked"
          class="mode-select"
          data-testid="decision-mode-select"
          @change="updateConfig({ decisionMode: ($event.target as HTMLSelectElement).value as DecisionMode })"
        >
          <option value="hybrid">Deterministic rules first, AI-assisted diagnosis second (Recommended)</option>
          <option value="rules">Deterministic rules only (no AI diagnosis)</option>
        </select>
      </div>

      <RetryPolicyEditor
        :model-value="modelValue.retryPolicy"
        :disabled="isLocked"
        :errors="mergedErrors"
        @update:model-value="updateRetryPolicy"
      />

      <ExecutionLimitsEditor
        :model-value="modelValue.limits"
        :disabled="isLocked"
        :errors="mergedErrors"
        @update:model-value="updateLimits"
      />

      <fieldset class="capabilities-box" :disabled="isLocked" data-testid="capabilities-section">
        <legend class="sub-heading">Requested recovery capabilities</legend>
        <p class="cap-hint">
          Requested capabilities express intent. Automatic conflict resolution is disabled, and the server safety guard enforces effective repository permissions.
        </p>
        <label
          v-for="cap in REQUESTABLE_CAPABILITIES"
          :key="cap.id"
          class="cap-item"
        >
          <input
            type="checkbox"
            :checked="modelValue.requestedCapabilities.includes(cap.id)"
            :data-testid="`capability-${cap.id}`"
            @change="toggleCapability(cap.id)"
          />
          <span class="cap-copy">
            <strong>{{ cap.label }}</strong>
            <span>{{ cap.description }}</span>
          </span>
        </label>
      </fieldset>
    </div>

    <div
      v-if="mergedErrors.length > 0"
      role="alert"
      class="validation-summary error"
      data-testid="supervision-validation-errors"
    >
      <strong>Please fix {{ mergedErrors.length }} configuration {{ mergedErrors.length === 1 ? 'issue' : 'issues' }}:</strong>
      <ul>
        <li v-for="(err, idx) in mergedErrors" :key="idx">
          <code>{{ err.path }}</code>: {{ err.message }}
        </li>
      </ul>
    </div>

    <div
      v-if="mergedWarnings.length > 0"
      role="status"
      class="validation-summary warning"
      data-testid="supervision-validation-warnings"
    >
      <ul>
        <li v-for="(warn, idx) in mergedWarnings" :key="idx">{{ warn.message }}</li>
      </ul>
    </div>

    <p v-if="validateError" role="alert" class="validation-summary error" data-testid="supervision-validate-error">
      Validation check failed: {{ validateError }}
    </p>

    <p
      v-else-if="lastValidatedOk && mergedErrors.length === 0"
      role="status"
      class="validation-summary ok"
      data-testid="supervision-validate-ok"
    >
      Policy validated successfully.
    </p>
  </div>
</template>

<style scoped>
.supervision-config-panel {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  padding: 0.85rem 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
}
.workflow-note {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
  line-height: 1.45;
}
.retry-summary {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(7.2rem, 1fr));
  gap: 0.5rem;
  margin: 0;
  padding: 0.6rem 0.75rem;
  border-radius: 0.55rem;
  background: var(--app-surface);
}
.summary-item {
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
}
.summary-item dt {
  margin: 0;
  font-size: 0.7rem;
  font-weight: 500;
  color: var(--app-muted);
}
.summary-item dd {
  margin: 0;
  font-size: 0.825rem;
  font-weight: 600;
  color: var(--app-text);
}
.panel-toggles {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.section-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  width: auto;
  margin: 0;
  padding: 0.32rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.8rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.section-toggle:hover:not(:disabled) {
  background: var(--app-surface);
}
.section-toggle.active {
  border-color: color-mix(in srgb, var(--app-accent) 45%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
}
.validate-btn {
  margin-left: auto;
}
.count-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.15rem;
  height: 1.15rem;
  padding: 0 0.3rem;
  border-radius: 999px;
  background: var(--app-surface);
  font-size: 0.68rem;
  font-weight: 700;
}
.collapsible-section {
  padding-top: 0.25rem;
}
.advanced-stack {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.decision-mode-row {
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}
.sub-heading {
  margin: 0;
  font-size: 0.8rem;
  font-weight: 600;
  color: var(--app-text);
}
.mode-select {
  margin: 0;
  padding: 0.35rem 0.6rem;
  height: 2.2rem;
  font-size: 0.825rem;
  border-radius: 0.45rem;
}
.capabilities-box {
  margin: 0;
  padding: 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.6rem;
  background: var(--app-bg);
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}
.cap-hint {
  margin: 0;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.cap-item {
  display: flex;
  align-items: flex-start;
  gap: 0.5rem;
  margin: 0;
  cursor: pointer;
}
.cap-item input {
  margin: 0.2rem 0 0;
  width: 0.95rem;
  height: 0.95rem;
  flex: none;
}
.cap-copy {
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
  font-size: 0.78rem;
  color: var(--app-muted);
}
.cap-copy strong {
  color: var(--app-text);
  font-weight: 600;
}
.validation-summary {
  margin: 0;
  padding: 0.55rem 0.75rem;
  border-radius: 0.5rem;
  font-size: 0.78rem;
  line-height: 1.45;
}
.validation-summary ul {
  margin: 0.3rem 0 0;
  padding-left: 1.1rem;
}
.validation-summary.error {
  border: 1px solid color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.validation-summary.warning {
  border: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.validation-summary.ok {
  border: 1px solid color-mix(in srgb, var(--app-success) 45%, var(--app-border));
  background: var(--app-success-bg);
  color: var(--app-success);
}
</style>
