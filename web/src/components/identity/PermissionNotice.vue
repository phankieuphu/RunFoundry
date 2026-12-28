<script setup lang="ts">
import { computed } from 'vue'
import { formatRoleLabel, type UserRole } from '@/api/auth'
import RoleBadge from './RoleBadge.vue'

const props = withDefaults(
  defineProps<{
    role?: UserRole | null
    title?: string
    message: string
    requiredRoleHint?: string
    variant?: 'info' | 'warning'
    compact?: boolean
  }>(),
  {
    role: null,
    title: '',
    requiredRoleHint: '',
    variant: 'info',
    compact: false,
  },
)

const roleLabel = computed(() => (props.role ? formatRoleLabel(props.role) : ''))
</script>

<template>
  <div
    :class="['permission-notice', variant, { compact }]"
    role="status"
    data-testid="permission-notice"
  >
    <span class="notice-icon" aria-hidden="true">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
        <rect x="4" y="11" width="16" height="10" rx="2" />
        <path d="M8 11V7a4 4 0 0 1 8 0v4" />
      </svg>
    </span>
    <div class="notice-body">
      <div v-if="title || role" class="notice-head">
        <strong v-if="title">{{ title }}</strong>
        <RoleBadge v-if="role" :role="role" compact />
        <span v-else-if="roleLabel" class="sr-only">{{ roleLabel }}</span>
      </div>
      <p class="notice-message">{{ message }}</p>
      <p v-if="requiredRoleHint" class="notice-hint">{{ requiredRoleHint }}</p>
    </div>
  </div>
</template>

<style scoped>
.permission-notice {
  display: flex;
  align-items: flex-start;
  gap: 0.65rem;
  padding: 0.7rem 0.85rem;
  border-radius: 0.6rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-text);
  font-size: 0.82rem;
  line-height: 1.45;
}
.permission-notice.compact {
  padding: 0.55rem 0.72rem;
  font-size: 0.78rem;
}
.permission-notice.info {
  border-color: color-mix(in srgb, var(--app-info) 35%, var(--app-border));
  background: var(--app-info-bg);
}
.permission-notice.warning {
  border-color: color-mix(in srgb, var(--app-warning) 40%, var(--app-border));
  background: var(--app-warning-bg);
}
.notice-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.5rem;
  height: 1.5rem;
  flex: none;
  color: var(--app-muted);
}
.permission-notice.info .notice-icon {
  color: var(--app-info);
}
.permission-notice.warning .notice-icon {
  color: var(--app-warning);
}
.notice-icon svg {
  width: 1rem;
  height: 1rem;
}
.notice-body {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
  min-width: 0;
}
.notice-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}
.notice-message,
.notice-hint {
  margin: 0;
}
.notice-hint {
  color: var(--app-muted);
  font-size: 0.77rem;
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
