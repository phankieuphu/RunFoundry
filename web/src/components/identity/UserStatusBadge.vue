<script setup lang="ts">
import { computed } from 'vue'
import type { UserStatus } from '@/api/auth'

const props = defineProps<{
  status: UserStatus
}>()

const STATUS_META: Record<UserStatus, { label: string; description: string }> = {
  active: { label: 'Active', description: 'Account can sign in and access permitted features' },
  pending: { label: 'Pending', description: 'Account provisioned, awaiting initial password setup' },
  disabled: { label: 'Disabled', description: 'Access revoked by an administrator' },
  locked: { label: 'Locked', description: 'Temporarily locked after repeated sign-in failures' },
}

const meta = computed(() => STATUS_META[props.status] ?? { label: props.status, description: props.status })
</script>

<template>
  <span
    :class="['status-badge', status]"
    :title="meta.description"
    data-testid="user-status-badge"
    :data-status="status"
  >
    <span class="status-dot" aria-hidden="true"></span>
    <span>{{ meta.label }}</span>
  </span>
</template>

<style scoped>
.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.14rem 0.52rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-text);
  font-size: 0.74rem;
  font-weight: 600;
  line-height: 1.3;
  white-space: nowrap;
}
.status-dot {
  width: 0.45rem;
  height: 0.45rem;
  border-radius: 50%;
  background: currentColor;
  flex: none;
}
.status-badge.active {
  background: var(--app-success-bg);
  color: var(--app-success);
  border-color: color-mix(in srgb, var(--app-success) 35%, var(--app-border));
}
.status-badge.pending {
  background: var(--app-info-bg);
  color: var(--app-info);
  border-color: color-mix(in srgb, var(--app-info) 35%, var(--app-border));
}
.status-badge.locked {
  background: var(--app-warning-bg);
  color: var(--app-warning);
  border-color: color-mix(in srgb, var(--app-warning) 35%, var(--app-border));
}
.status-badge.disabled {
  background: var(--app-danger-bg);
  color: var(--app-danger);
  border-color: color-mix(in srgb, var(--app-danger) 35%, var(--app-border));
}
</style>
