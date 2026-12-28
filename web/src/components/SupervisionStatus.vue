<script setup lang="ts">
import { computed, watch } from 'vue'
import type { Supervision } from '@/api/client'
import ExecutionStatusBadge from '@/components/supervision/ExecutionStatusBadge.vue'
import { useSupervision } from '@/composables/useSupervision'

const props = withDefaults(
  defineProps<{
    runId: string
    /** Optional initial/synced supervision payload (e.g. from Run snapshot). */
    supervision?: Supervision | null
    /** Show a link to open the Run view (used inside NetChat). */
    showViewRun?: boolean
    compact?: boolean
  }>(),
  {
    supervision: null,
    showViewRun: false,
    compact: false,
  },
)

const { getState, getExecutionState, applySupervision, formatSupervisionReason } = useSupervision()

watch(
  () => props.supervision,
  (next) => {
    if (next) applySupervision(next)
  },
  { immediate: true },
)

const supervisionState = computed(() => getState(props.runId))
const execution = computed(() => getExecutionState(props.runId).execution)

const effectiveStatus = computed(() => {
  if (supervisionState.value.pending && supervisionState.value.status === 'inactive') {
    return 'starting'
  }
  return supervisionState.value.status
})

const label = computed(() => {
  switch (effectiveStatus.value) {
    case 'starting':
      return 'Starting supervision…'
    case 'active':
      return 'Supervision: Active'
    case 'waiting_for_user':
      return 'Waiting for your input'
    case 'completed':
      return 'Supervision: Completed'
    case 'failed':
      return 'Supervision: Failed'
    default:
      return 'Supervision: Inactive'
  }
})

const detail = computed(() => {
  switch (effectiveStatus.value) {
    case 'starting':
      return 'Activating the AI supervisor for this run.'
    case 'active':
      return 'The supervisor will review failed and warning steps.'
    case 'waiting_for_user':
      return 'The supervisor paused and needs your decision before continuing.'
    case 'completed':
      return 'Supervision finished for this run.'
    case 'failed':
      return supervisionState.value.error || formatSupervisionReason(supervisionState.value.errorCode) || 'Supervision could not be started.'
    default:
      if (!supervisionState.value.eligible && supervisionState.value.reason) {
        return formatSupervisionReason(supervisionState.value.reason)
      }
      return ''
  }
})

const visible = computed(() => {
  if (supervisionState.value.pending) return true
  if (supervisionState.value.status !== 'inactive') return true
  if (execution.value !== null) return true
  return false
})
</script>

<template>
  <div
    v-if="visible"
    :class="['supervision-status', effectiveStatus, { compact }]"
    :role="effectiveStatus === 'failed' ? 'alert' : 'status'"
    :aria-live="effectiveStatus === 'failed' ? 'assertive' : 'polite'"
    :data-status="effectiveStatus"
    data-testid="supervision-status"
  >
    <div class="status-main">
      <span class="status-icon" aria-hidden="true">
        <svg v-if="effectiveStatus === 'active'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10Z" />
          <path d="m9 12 2 2 4-4" />
        </svg>
        <svg v-else-if="effectiveStatus === 'starting'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M12 2v4M12 18v4M4.93 4.93l2.83 2.83M16.24 16.24l2.83 2.83M2 12h4M18 12h4" />
        </svg>
        <svg v-else-if="effectiveStatus === 'waiting_for_user'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="9" />
          <path d="M12 8v4" />
          <path d="M12 16h.01" />
        </svg>
        <svg v-else-if="effectiveStatus === 'completed'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="9" />
          <path d="m9 12 2 2 4-4" />
        </svg>
        <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="9" />
          <path d="m15 9-6 6M9 9l6 6" />
        </svg>
      </span>
      <div class="status-copy">
        <div class="status-heading-row">
          <strong class="status-label" data-testid="supervision-status-label">{{ label }}</strong>
          <ExecutionStatusBadge v-if="execution" :status="execution.status" compact />
        </div>
        <p v-if="detail && !compact" class="status-detail" data-testid="supervision-status-detail">{{ detail }}</p>
      </div>
    </div>

    <RouterLink
      v-if="showViewRun"
      :to="{ name: 'run', params: { id: runId } }"
      class="view-run-link"
      data-testid="supervision-view-run"
    >
      View Run
    </RouterLink>
  </div>
</template>

<style scoped>
.supervision-status {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.65rem;
  padding: 0.6rem 0.85rem;
  border-radius: 0.625rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  font-size: 0.825rem;
  line-height: 1.4;
}
.supervision-status.compact {
  padding: 0.35rem 0.65rem;
  font-size: 0.78rem;
}
.supervision-status.active {
  border-color: color-mix(in srgb, var(--app-success) 38%, var(--app-border));
  background: var(--app-success-bg);
}
.supervision-status.starting {
  border-color: color-mix(in srgb, var(--app-info) 38%, var(--app-border));
  background: var(--app-info-bg);
}
.supervision-status.waiting_for_user {
  border-color: color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
}
.supervision-status.failed {
  border-color: color-mix(in srgb, var(--app-danger) 42%, var(--app-border));
  background: var(--app-danger-bg);
}
.status-main {
  display: flex;
  align-items: flex-start;
  gap: 0.55rem;
  min-width: 0;
  flex: 1;
}
.status-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  margin-top: 0.1rem;
  color: var(--app-muted);
}
.supervision-status.active .status-icon,
.supervision-status.active .status-label {
  color: var(--app-success);
}
.supervision-status.starting .status-icon,
.supervision-status.starting .status-label {
  color: var(--app-info);
}
.supervision-status.waiting_for_user .status-icon,
.supervision-status.waiting_for_user .status-label {
  color: var(--app-warning);
}
.supervision-status.failed .status-icon,
.supervision-status.failed .status-label {
  color: var(--app-danger);
}
.status-icon svg {
  width: 1rem;
  height: 1rem;
}
.status-copy {
  min-width: 0;
}
.status-heading-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.45rem;
}
.status-label {
  display: block;
  font-weight: 600;
  color: var(--app-text);
}
.status-detail {
  margin: 0.1rem 0 0;
  color: var(--app-text);
  font-size: 0.8rem;
}
.view-run-link {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  padding: 0.3rem 0.7rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  text-decoration: none;
  white-space: nowrap;
}
.view-run-link:hover {
  background: var(--app-surface-hover);
  text-decoration: none;
}
</style>
