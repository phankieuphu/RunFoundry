<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { formatRoleLabel } from '@/api/auth'
import type { ExecutionCommand, ExecutionStatus } from '@/api/supervision'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import { useAuth } from '@/composables/useAuth'
import { useSupervision } from '@/composables/useSupervision'
import ExecutionStatusBadge from './ExecutionStatusBadge.vue'
import StopExecutionDialog from './StopExecutionDialog.vue'

const props = withDefaults(
  defineProps<{
    runId: string
    maxRetries?: number
    compact?: boolean
  }>(),
  {
    maxRetries: 3,
    compact: false,
  },
)

const { getExecutionState, submitCommand, loadExecution } = useSupervision()
const { isMultiUser, role, permissionRevision } = useAuth()

const state = computed(() => getExecutionState(props.runId))
const execution = computed(() => state.value.execution)
const stopDialogOpen = ref(false)
const now = ref(Date.now())
let tickTimer: ReturnType<typeof setInterval> | undefined

// Refetch caller-specific allowedCommands whenever permissions change, even if
// the workflow execution revision itself did not change.
watch(permissionRevision, (next, prev) => {
  if (next !== prev && props.runId && execution.value) {
    void loadExecution(props.runId)
  }
})

// Keep live announcement scoped to significant status transitions (never countdown ticks).
const statusAnnouncement = ref('')
watch(
  () => execution.value?.status,
  (next, prev) => {
    if (next && next !== prev) {
      statusAnnouncement.value = `Supervised execution status: ${next}.`
    }
  },
)

watch(
  () => execution.value?.nextAttemptAt,
  (nextAt) => {
    if (tickTimer) {
      clearInterval(tickTimer)
      tickTimer = undefined
    }
    if (nextAt) {
      now.value = Date.now()
      tickTimer = setInterval(() => {
        now.value = Date.now()
      }, 1000)
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (tickTimer) clearInterval(tickTimer)
})

const nextAttemptCountdown = computed(() => {
  const target = execution.value?.nextAttemptAt
  if (!target) return ''
  const ms = new Date(target).getTime() - now.value
  if (Number.isNaN(ms)) return ''
  if (ms <= 0) return 'Due now'
  const sec = Math.ceil(ms / 1000)
  if (sec < 60) return `In ${sec} second${sec === 1 ? '' : 's'}`
  const mins = Math.floor(sec / 60)
  const rem = sec % 60
  return rem > 0 ? `In ${mins}m ${rem}s` : `In ${mins}m`
})

const allowed = computed(() => new Set<ExecutionCommand>(execution.value?.allowedCommands ?? []))
const pendingCommand = computed(() => state.value.commandPending)
const isBusy = computed(() => pendingCommand.value !== null)

const isTerminal = computed(() => {
  const s: ExecutionStatus | undefined = execution.value?.status
  return s === 'stopped' || s === 'completed' || s === 'failed'
})

const showReadOnlyNotice = computed(
  () => isMultiUser.value && !isTerminal.value && allowed.value.size === 0,
)

const readOnlyMessage = computed(() => {
  const roleName = formatRoleLabel(role.value)
  return `Your ${roleName} role allows you to inspect this run.`
})

async function runCommand(command: ExecutionCommand, reason?: string) {
  const res = await submitCommand(props.runId, {
    command,
    stepId: execution.value?.currentStepId ?? undefined,
    reason: reason || undefined,
  })
  if (command === 'stop' && res) {
    stopDialogOpen.value = false
  }
}

async function onConfirmStop(reason: string) {
  await runCommand('stop', reason)
}

function refreshNow() {
  void loadExecution(props.runId)
}
</script>

<template>
  <section
    v-if="execution"
    :class="['execution-card', { compact }]"
    aria-label="Supervised execution"
    data-testid="execution-controls"
  >
    <div
      v-if="state.connectionState !== 'connected'"
      role="status"
      class="connection-banner"
      data-testid="execution-connection-banner"
    >
      <span>
        {{ state.connectionState === 'reconnecting'
          ? 'Connection lost — reconnecting to live updates. Showing last-known state.'
          : 'Live updates unavailable — polling for updates. Showing last-known state.' }}
      </span>
      <button type="button" class="refresh-link" @click="refreshNow">Refresh now</button>
    </div>

    <header class="card-head">
      <div class="head-left">
        <h3 class="card-title">Supervision</h3>
        <span class="rev-tag" :title="`Execution revision ${execution.revision}`">rev {{ execution.revision }}</span>
      </div>
      <ExecutionStatusBadge :status="execution.status" :compact="compact" />
    </header>

    <dl class="exec-metrics">
      <div v-if="execution.currentStepId" class="metric-row">
        <dt>Current step</dt>
        <dd data-testid="execution-current-step"><code>{{ execution.currentStepId }}</code></dd>
      </div>
      <div v-if="execution.retryCount > 0 || execution.status === 'retrying'" class="metric-row">
        <dt>Retry attempt</dt>
        <dd data-testid="execution-retry-count">{{ execution.retryCount }} of {{ maxRetries }}</dd>
      </div>
      <div v-if="execution.loopIteration > 0" class="metric-row">
        <dt>Loop iteration</dt>
        <dd data-testid="execution-loop-iteration">{{ execution.loopIteration }}</dd>
      </div>
      <div v-if="nextAttemptCountdown && (execution.status === 'retrying' || execution.status === 'waiting')" class="metric-row">
        <dt>{{ execution.status === 'waiting' ? 'Next check' : 'Next attempt' }}</dt>
        <dd data-testid="execution-next-attempt">{{ nextAttemptCountdown }}</dd>
      </div>
    </dl>

    <p v-if="pendingCommand === 'stop'" role="status" class="pending-banner" data-testid="execution-stopping-indicator">
      Stopping supervised workflow… waiting for server confirmation.
    </p>
    <p v-else-if="pendingCommand === 'resume'" role="status" class="pending-banner" data-testid="execution-resuming-indicator">
      Resuming supervised workflow… rechecking prerequisites.
    </p>

    <div
      v-if="allowed.size > 0"
      class="command-bar"
      role="group"
      aria-label="Execution controls"
      data-testid="execution-command-bar"
    >
      <button
        v-if="allowed.has('resume')"
        type="button"
        class="cmd-btn primary"
        :disabled="isBusy"
        :aria-busy="pendingCommand === 'resume' ? 'true' : undefined"
        data-testid="exec-cmd-resume"
        @click="runCommand('resume')"
      >
        {{ pendingCommand === 'resume' ? 'Resuming…' : 'Resume' }}
      </button>

      <button
        v-if="allowed.has('retry')"
        type="button"
        class="cmd-btn primary"
        :disabled="isBusy"
        :aria-busy="pendingCommand === 'retry' ? 'true' : undefined"
        data-testid="exec-cmd-retry"
        @click="runCommand('retry')"
      >
        {{ pendingCommand === 'retry' ? 'Retrying…' : 'Retry step' }}
      </button>

      <button
        v-if="allowed.has('continue')"
        type="button"
        class="cmd-btn secondary"
        :disabled="isBusy"
        :aria-busy="pendingCommand === 'continue' ? 'true' : undefined"
        data-testid="exec-cmd-continue"
        @click="runCommand('continue')"
      >
        {{ pendingCommand === 'continue' ? 'Continuing…' : 'Continue' }}
      </button>

      <button
        v-if="allowed.has('stop')"
        type="button"
        class="cmd-btn danger"
        :disabled="isBusy"
        :aria-busy="pendingCommand === 'stop' ? 'true' : undefined"
        data-testid="exec-cmd-stop"
        @click="stopDialogOpen = true"
      >
        {{ pendingCommand === 'stop' ? 'Stopping…' : 'Stop workflow' }}
      </button>
    </div>
    <p v-else-if="isTerminal" class="terminal-note" data-testid="execution-terminal-note">
      <template v-if="execution.status === 'completed'">Supervised execution completed successfully.</template>
      <template v-else-if="execution.status === 'stopped'">Supervised execution was stopped.</template>
      <template v-else>Supervised execution ended in a failed state.</template>
    </p>
    <PermissionNotice
      v-else-if="showReadOnlyNotice"
      :role="role"
      :message="readOnlyMessage"
      required-role-hint="An Operator or Supervisor can stop, retry, or resume this workflow."
      compact
      data-testid="execution-readonly-notice"
    />

    <p v-if="state.staleNotice" role="status" class="notice-banner" data-testid="execution-stale-notice">
      {{ state.staleNotice }}
    </p>
    <p v-if="state.commandError" role="alert" class="error-banner" data-testid="execution-command-error">
      {{ state.commandError }}
    </p>

    <span class="sr-only" aria-live="polite" data-testid="execution-live-status">{{ statusAnnouncement }}</span>

    <StopExecutionDialog
      :open="stopDialogOpen"
      :busy="pendingCommand === 'stop'"
      :error="stopDialogOpen ? (state.commandError ?? '') : ''"
      :current-step-id="execution.currentStepId"
      @confirm="onConfirmStop"
      @cancel="stopDialogOpen = false"
    />
  </section>
</template>

<style scoped>
.execution-card {
  display: flex;
  flex-direction: column;
  gap: 0.7rem;
  padding: 0.85rem 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow-sm);
}
.execution-card.compact {
  padding: 0.7rem 0.85rem;
}
.connection-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.45rem 0.65rem;
  border-radius: 0.5rem;
  border: 1px solid color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.78rem;
}
.refresh-link {
  width: auto;
  margin: 0;
  padding: 0.15rem 0.5rem;
  border: 1px solid currentColor;
  border-radius: 0.35rem;
  background: transparent;
  color: inherit;
  font-size: 0.74rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.head-left {
  display: flex;
  align-items: center;
  gap: 0.45rem;
}
.card-title {
  margin: 0;
  font-size: 0.92rem;
  font-weight: 600;
  color: var(--app-text);
}
.rev-tag {
  padding: 0.08rem 0.4rem;
  border-radius: 0.35rem;
  background: var(--app-surface);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
}
.exec-metrics {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(9.5rem, 1fr));
  gap: 0.55rem;
  margin: 0;
}
.metric-row {
  display: flex;
  flex-direction: column;
  gap: 0.12rem;
}
.metric-row dt {
  margin: 0;
  font-size: 0.72rem;
  color: var(--app-muted);
}
.metric-row dd {
  margin: 0;
  font-size: 0.84rem;
  font-weight: 600;
  color: var(--app-text);
}
.command-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.cmd-btn {
  width: auto;
  margin: 0;
  padding: 0.38rem 0.8rem;
  border-radius: 0.45rem;
  font-size: 0.8rem;
  font-weight: 600;
  cursor: pointer;
  box-shadow: none;
}
.cmd-btn:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
.cmd-btn.primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.cmd-btn.secondary {
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  color: var(--app-text);
}
.cmd-btn.danger {
  border: 1px solid color-mix(in srgb, var(--app-danger) 50%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.pending-banner,
.notice-banner,
.error-banner {
  margin: 0;
  padding: 0.45rem 0.65rem;
  border-radius: 0.45rem;
  font-size: 0.78rem;
}
.pending-banner {
  background: var(--app-info-bg);
  color: var(--app-info);
}
.notice-banner {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.error-banner {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.terminal-note {
  margin: 0;
  font-size: 0.8rem;
  color: var(--app-muted);
}
.sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  white-space: nowrap;
}
</style>
