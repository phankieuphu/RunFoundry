<script setup lang="ts">
import { computed } from 'vue'
import { formatRoleLabel, ROLE_DESCRIPTIONS, type UserRole } from '@/api/auth'

const props = withDefaults(
  defineProps<{
    role: UserRole | null | undefined
    compact?: boolean
  }>(),
  {
    compact: false,
  },
)

const label = computed(() => formatRoleLabel(props.role))
const title = computed(() => (props.role ? ROLE_DESCRIPTIONS[props.role] : 'Standard session'))
const variant = computed(() => props.role ?? 'standard')
</script>

<template>
  <span
    :class="['role-badge', variant, { compact }]"
    :title="title"
    data-testid="role-badge"
    :data-role="variant"
  >
    {{ label }}
  </span>
</template>

<style scoped>
.role-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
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
.role-badge.compact {
  padding: 0.08rem 0.42rem;
  font-size: 0.69rem;
}
.role-badge.viewer {
  background: var(--app-surface);
  color: var(--app-muted);
  border-color: var(--app-border);
}
.role-badge.operator {
  background: var(--app-info-bg);
  color: var(--app-info);
  border-color: color-mix(in srgb, var(--app-info) 35%, var(--app-border));
}
.role-badge.supervisor {
  background: var(--app-warning-bg);
  color: var(--app-warning);
  border-color: color-mix(in srgb, var(--app-warning) 35%, var(--app-border));
}
.role-badge.admin {
  background: var(--app-danger-bg);
  color: var(--app-danger);
  border-color: color-mix(in srgb, var(--app-danger) 35%, var(--app-border));
}
</style>
