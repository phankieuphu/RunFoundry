<script setup lang="ts">
import { computed, ref } from 'vue'
import { formatRoleLabel } from '@/api/auth'
import { formatFailureCategory, type ExecutionCommand } from '@/api/supervision'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import { useAuth } from '@/composables/useAuth'
import { usePermissions } from '@/composables/usePermissions'
import { useSupervision } from '@/composables/useSupervision'
import StopExecutionDialog from './StopExecutionDialog.vue'

const props = defineProps<{
  runId: string
}>()

const { getExecutionState, submitCommand } = useSupervision()
const { isMultiUser, role } = useAuth()
const { canAuthorizeRemediation } = usePermissions()

const state = computed(() => getExecutionState(props.runId))
const execution = computed(() => state.value.execution)
const intervention = computed(() => execution.value?.intervention ?? null)

const stopDialogOpen = ref(false)
const resolutionNote = ref('')

const allowedCommands = computed(() => new Set<ExecutionCommand>(execution.value?.allowedCommands ?? []))
const isBusy = computed(() => state.value.commandPending !== null)

const RESOLUTION_LABELS: Record<string, string> = {
  recheck_approval: 'Recheck and resume',
  recheck_ci: 'Recheck CI and resume',
  recheck_conflicts: 'Recheck conflicts and resume',
  acknowledge_and_continue: 'Acknowledge and continue',
  retry_step: 'Retry failed step',
  resume: 'Resume execution',
  authorize_remediation: 'Authorize corrective action',
  authorize_fix: 'Authorize automated fix',
  assume_responsibility: 'Assume responsibility and resume',
}

function labelForResolution(code: string): string {
  return RESOLUTION_LABELS[code] ?? code.replace(/_/g, ' ').replace(/^\w/, (c) => c.toUpperCase())
}

const prUrl = computed(() => {
  const details = intervention.value?.details
  if (!details) return null
  const candidate = details.prUrl ?? details.pullRequestUrl ?? details.url
  if (typeof candidate === 'string' && /^https:\/\/github\.com\/[^\s]+$/.test(candidate)) {
    return candidate
  }
  return null
})

const evidenceEntries = computed(() => {
  const details = intervention.value?.details
  if (!details) return []
  return Object.entries(details)
    .filter(([key, val]) => val !== null && val !== undefined && key !== 'prUrl' && key !== 'pullRequestUrl' && key !== 'url')
    .map(([key, val]) => ({
      label: key
        .replace(/([A-Z])/g, ' $1')
        .replace(/_/g, ' ')
        .replace(/^\w/, (c) => c.toUpperCase()),
      value: Array.isArray(val) ? val.join(', ') : typeof val === 'object' ? JSON.stringify(val) : String(val),
    }))
})

const deadlineLabel = computed(() => {
  const iso = intervention.value?.deadlineAt
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
})

const canResolve = computed(
  () => allowedCommands.value.has('resolve') || allowedCommands.value.has('resume'),
)

const hasAnyAction = computed(() => allowedCommands.value.size > 0)

const isRemediationIntervention = computed(() => {
  const reason = intervention.value?.reason ?? ''
  return (
    reason === 'authorization_revoked' ||
    reason === 'remediation_authorization_required' ||
    (intervention.value?.availableResolutions ?? []).some(
      (r) => r === 'authorize_remediation' || r === 'authorize_fix' || r === 'assume_responsibility',
    )
  )
})

const roleRestrictionMessage = computed(() => {
  const roleName = formatRoleLabel(role.value)
  if (isRemediationIntervention.value && !canAuthorizeRemediation.value) {
    return `Your ${roleName} role cannot authorize corrective actions or assume responsibility for revoked operations.`
  }
  return `Your ${roleName} role allows you to inspect this run.`
})

const roleRestrictionHint = computed(() => {
  if (isRemediationIntervention.value) {
    return 'A Supervisor or Administrator can review and authorize this pause.'
  }
  return 'An Operator or Supervisor can resolve the pause.'
})

async function handleResolution(resolution: string) {
  if (!intervention.value || isBusy.value) return
  const command: ExecutionCommand = allowedCommands.value.has('resolve') ? 'resolve' : 'resume'
  await submitCommand(props.runId, {
    command,
    interventionId: intervention.value.id,
    resolution,
    stepId: execution.value?.currentStepId ?? undefined,
    reason: resolutionNote.value.trim() || undefined,
  })
}

async function handleResume() {
  if (isBusy.value) return
  await submitCommand(props.runId, {
    command: 'resume',
    interventionId: intervention.value?.id,
    stepId: execution.value?.currentStepId ?? undefined,
    reason: resolutionNote.value.trim() || undefined,
  })
}

async function handleContinue() {
  if (isBusy.value) return
  await submitCommand(props.runId, {
    command: 'continue',
    stepId: execution.value?.currentStepId ?? undefined,
    reason: resolutionNote.value.trim() || undefined,
  })
}

async function handleRetry() {
  if (isBusy.value) return
  await submitCommand(props.runId, {
    command: 'retry',
    stepId: execution.value?.currentStepId ?? undefined,
    reason: resolutionNote.value.trim() || undefined,
  })
}

async function handleConfirmStop(reason: string) {
  const res = await submitCommand(props.runId, {
    command: 'stop',
    stepId: execution.value?.currentStepId ?? undefined,
    reason: reason || undefined,
  })
  if (res) stopDialogOpen.value = false
}
</script>

<template>
  <section
    v-if="intervention && execution"
    class="intervention-panel"
    role="region"
    aria-label="Action required"
    data-testid="intervention-panel"
  >
    <header class="panel-head">
      <div class="head-title">
        <span class="warn-icon" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <circle cx="12" cy="12" r="9" />
            <path d="M12 8v4" />
            <path d="M12 16h.01" />
          </svg>
        </span>
        <div>
          <h3>Action required</h3>
          <span class="reason-chip" data-testid="intervention-reason">
            {{ formatFailureCategory(intervention.reason) }}
          </span>
        </div>
      </div>

      <span v-if="deadlineLabel" class="deadline-tag" data-testid="intervention-deadline">
        Deadline: {{ deadlineLabel }}
      </span>
    </header>

    <p class="intervention-message" role="alert" data-testid="intervention-message">
      {{ intervention.message }}
    </p>

    <dl v-if="evidenceEntries.length > 0" class="evidence-list" data-testid="intervention-evidence">
      <div v-for="entry in evidenceEntries" :key="entry.label" class="evidence-row">
        <dt>{{ entry.label }}</dt>
        <dd>{{ entry.value }}</dd>
      </div>
    </dl>

    <div v-if="hasAnyAction" class="note-row">
      <label class="note-label" :for="`intervention-note-${intervention.id}`">
        Resolution note (optional)
      </label>
      <input
        :id="`intervention-note-${intervention.id}`"
        v-model="resolutionNote"
        type="text"
        class="note-input"
        placeholder="Record context for the audit trail…"
        :disabled="isBusy"
        data-testid="intervention-note-input"
      />
    </div>

    <PermissionNotice
      v-if="isMultiUser && !canResolve && !allowedCommands.has('retry') && !allowedCommands.has('continue')"
      :role="role"
      :message="roleRestrictionMessage"
      :required-role-hint="roleRestrictionHint"
      compact
      data-testid="intervention-permission-notice"
    />

    <div class="action-bar" role="group" aria-label="Intervention actions" data-testid="intervention-actions">
      <a
        v-if="prUrl"
        :href="prUrl"
        target="_blank"
        rel="noopener noreferrer"
        class="action-btn secondary"
        data-testid="intervention-view-pr"
      >
        View PR
      </a>

      <template v-if="intervention.availableResolutions.length > 0 && canResolve">
        <button
          v-for="resCode in intervention.availableResolutions"
          :key="resCode"
          type="button"
          class="action-btn primary"
          :disabled="isBusy"
          :aria-busy="isBusy ? 'true' : undefined"
          :data-testid="`intervention-resolution-${resCode}`"
          @click="handleResolution(resCode)"
        >
          {{ isBusy ? 'Checking…' : labelForResolution(resCode) }}
        </button>
      </template>

      <button
        v-else-if="allowedCommands.has('resume')"
        type="button"
        class="action-btn primary"
        :disabled="isBusy"
        :aria-busy="state.commandPending === 'resume' ? 'true' : undefined"
        data-testid="intervention-resume-btn"
        @click="handleResume"
      >
        {{ state.commandPending === 'resume' ? 'Resuming…' : 'Resume execution' }}
      </button>

      <button
        v-if="allowedCommands.has('retry')"
        type="button"
        class="action-btn secondary"
        :disabled="isBusy"
        data-testid="intervention-retry-btn"
        @click="handleRetry"
      >
        Retry step
      </button>

      <button
        v-if="allowedCommands.has('continue')"
        type="button"
        class="action-btn secondary"
        :disabled="isBusy"
        data-testid="intervention-continue-btn"
        @click="handleContinue"
      >
        Continue
      </button>

      <button
        v-if="allowedCommands.has('stop')"
        type="button"
        class="action-btn danger"
        :disabled="isBusy"
        data-testid="intervention-stop-btn"
        @click="stopDialogOpen = true"
      >
        Stop
      </button>
    </div>

    <p v-if="!isMultiUser && !canResolve && !allowedCommands.has('retry') && !allowedCommands.has('continue')" class="unavailable-note" data-testid="intervention-unavailable-note">
      Resuming is currently unavailable until the blocking condition is resolved or required permissions are granted.
    </p>

    <p v-if="state.staleNotice" role="status" class="notice-banner" data-testid="intervention-stale-notice">
      {{ state.staleNotice }}
    </p>
    <p v-if="state.commandError" role="alert" class="error-banner" data-testid="intervention-error">
      {{ state.commandError }}
    </p>

    <StopExecutionDialog
      :open="stopDialogOpen"
      :busy="state.commandPending === 'stop'"
      :error="stopDialogOpen ? (state.commandError ?? '') : ''"
      :current-step-id="execution.currentStepId"
      @confirm="handleConfirmStop"
      @cancel="stopDialogOpen = false"
    />
  </section>
</template>

<style scoped>
.intervention-panel {
  display: flex;
  flex-direction: column;
  gap: 0.7rem;
  padding: 0.95rem 1.05rem;
  border: 1px solid color-mix(in srgb, var(--app-warning) 50%, var(--app-border));
  border-radius: 0.75rem;
  background: var(--app-warning-bg);
  box-shadow: var(--app-shadow-sm);
}
.panel-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 0.5rem;
}
.head-title {
  display: flex;
  align-items: flex-start;
  gap: 0.55rem;
}
.warn-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.9rem;
  height: 1.9rem;
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-warning);
  flex: none;
}
.warn-icon svg {
  width: 1.1rem;
  height: 1.1rem;
}
h3 {
  margin: 0;
  font-size: 0.96rem;
  font-weight: 700;
  color: var(--app-text);
}
.reason-chip {
  display: inline-block;
  margin-top: 0.18rem;
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  background: var(--app-card-bg);
  color: var(--app-warning);
  font-size: 0.72rem;
  font-weight: 600;
}
.deadline-tag {
  padding: 0.15rem 0.5rem;
  border-radius: 0.4rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-size: 0.74rem;
  font-weight: 500;
}
.intervention-message {
  margin: 0;
  font-size: 0.875rem;
  line-height: 1.5;
  color: var(--app-text);
}
.evidence-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(10rem, 1fr));
  gap: 0.5rem;
  margin: 0;
  padding: 0.6rem 0.75rem;
  border-radius: 0.55rem;
  background: var(--app-card-bg);
  border: 1px solid var(--app-border);
}
.evidence-row dt {
  margin: 0;
  font-size: 0.72rem;
  color: var(--app-muted);
}
.evidence-row dd {
  margin: 0.1rem 0 0;
  font-size: 0.82rem;
  font-weight: 600;
  color: var(--app-text);
  overflow-wrap: anywhere;
}
.note-row {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.note-label {
  margin: 0;
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-text);
}
.note-input {
  width: 100%;
  margin: 0;
  padding: 0.38rem 0.6rem;
  border-radius: 0.45rem;
  background: var(--app-card-bg);
  font-size: 0.82rem;
}
.action-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.action-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: auto;
  margin: 0;
  padding: 0.42rem 0.85rem;
  border-radius: 0.5rem;
  font-size: 0.82rem;
  font-weight: 600;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
}
.action-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.action-btn.primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.action-btn.secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.action-btn.danger {
  border: 1px solid color-mix(in srgb, var(--app-danger) 50%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.unavailable-note {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
.notice-banner,
.error-banner {
  margin: 0;
  padding: 0.45rem 0.65rem;
  border-radius: 0.45rem;
  font-size: 0.78rem;
}
.notice-banner {
  background: var(--app-card-bg);
  color: var(--app-warning);
}
.error-banner {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
</style>
