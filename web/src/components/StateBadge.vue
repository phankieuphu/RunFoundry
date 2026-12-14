<script setup lang="ts">
import type { RunState } from '@/api/client'

defineProps<{ state: RunState | 'pending' | 'blocked' }>()
</script>

<template>
  <span :class="['state', state]" data-testid="state-badge" :data-state="state">
    <span class="dot" aria-hidden="true"></span>
    {{ state }}
  </span>
</template>

<style scoped>
.state {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  border-radius: 999px;
  padding: 0.15rem 0.6rem;
  font-weight: 500;
  font-size: 0.75rem;
  line-height: 1.35;
  text-transform: capitalize;
  color: var(--app-muted);
  background: var(--app-surface);
  border: 1px solid var(--app-border);
}
.dot {
  width: 0.4375rem;
  height: 0.4375rem;
  border-radius: 50%;
  background: currentColor;
  flex: none;
}
.running {
  color: var(--app-info);
  background: var(--app-info-bg);
  border-color: transparent;
}
.running .dot {
  animation: pulse-dot 1.8s ease-in-out infinite;
}
.succeeded {
  color: var(--app-success);
  background: var(--app-success-bg);
  border-color: transparent;
}
.failed {
  color: var(--app-danger);
  background: var(--app-danger-bg);
  border-color: transparent;
}
.interrupted,
.paused {
  color: var(--app-warning);
  background: var(--app-warning-bg);
  border-color: transparent;
}
/* Waiting on a step that failed: nothing will happen without a retry. */
.blocked {
  color: var(--app-danger);
  border-style: dashed;
}

@keyframes pulse-dot {
  0%,
  100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.45;
    transform: scale(0.8);
  }
}
</style>
