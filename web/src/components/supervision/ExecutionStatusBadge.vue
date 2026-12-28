<script setup lang="ts">
import { computed } from 'vue'
import type { ExecutionStatus } from '@/api/supervision'

const props = withDefaults(
  defineProps<{
    status: ExecutionStatus
    compact?: boolean
  }>(),
  {
    compact: false,
  },
)

const LABELS: Record<ExecutionStatus, string> = {
  pending: 'Pending',
  running: 'Running',
  retrying: 'Retrying',
  waiting: 'Waiting',
  paused: 'Paused',
  stopped: 'Stopped',
  completed: 'Completed',
  failed: 'Failed',
}

const label = computed(() => LABELS[props.status] ?? props.status)
</script>

<template>
  <span
    :class="['exec-badge', status, { compact }]"
    :data-execution-status="status"
    data-testid="execution-status-badge"
  >
    <svg
      v-if="status === 'running'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <polygon points="10 8 16 12 10 16 10 8" fill="currentColor" stroke="none" />
    </svg>
    <svg
      v-else-if="status === 'retrying'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M3 12a9 9 0 1 0 3-6.7L3 8" />
      <path d="M3 3v5h5" />
    </svg>
    <svg
      v-else-if="status === 'waiting'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <path d="M12 7v5l3 2" />
    </svg>
    <svg
      v-else-if="status === 'paused'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <path d="M10 9v6M14 9v6" />
    </svg>
    <svg
      v-else-if="status === 'completed'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <path d="m9 12 2 2 4-4" />
    </svg>
    <svg
      v-else-if="status === 'stopped'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <rect x="9" y="9" width="6" height="6" fill="currentColor" stroke="none" />
    </svg>
    <svg
      v-else-if="status === 'failed'"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <path d="m15 9-6 6M9 9l6 6" />
    </svg>
    <svg
      v-else
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="9" />
      <circle cx="12" cy="12" r="2" fill="currentColor" stroke="none" />
    </svg>
    <span>{{ label }}</span>
  </span>
</template>

<style scoped>
.exec-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.32rem;
  padding: 0.18rem 0.55rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.76rem;
  font-weight: 600;
  line-height: 1.2;
  white-space: nowrap;
}
.exec-badge.compact {
  padding: 0.12rem 0.45rem;
  font-size: 0.72rem;
}
.exec-badge svg {
  width: 0.85rem;
  height: 0.85rem;
  flex: none;
}
.exec-badge.running {
  border-color: color-mix(in srgb, var(--app-info) 45%, var(--app-border));
  background: var(--app-info-bg);
  color: var(--app-info);
}
.exec-badge.retrying,
.exec-badge.waiting,
.exec-badge.paused {
  border-color: color-mix(in srgb, var(--app-warning) 45%, var(--app-border));
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.exec-badge.completed {
  border-color: color-mix(in srgb, var(--app-success) 45%, var(--app-border));
  background: var(--app-success-bg);
  color: var(--app-success);
}
.exec-badge.failed {
  border-color: color-mix(in srgb, var(--app-danger) 45%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.exec-badge.stopped {
  border-color: var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
}
</style>
