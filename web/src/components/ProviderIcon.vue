<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  provider: string
  size?: 'sm' | 'md'
}>()

const kind = computed(() => {
  const name = props.provider.trim().toLowerCase()
  if (name.includes('claude')) return 'claude'
  if (name.includes('codex') || name.includes('openai') || name.includes('gpt')) return 'codex'
  if (name.includes('antigravity') || name.includes('gemini')) return 'antigravity'
  return 'generic'
})
</script>

<template>
  <span :class="['provider-icon', kind, size === 'md' ? 'md' : 'sm']" :title="provider" aria-hidden="true">
    <!-- Claude: starburst spark -->
    <svg v-if="kind === 'claude'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
      <path d="M12 3v18" />
      <path d="M3 12h18" />
      <path d="m5.6 5.6 12.8 12.8" />
      <path d="m18.4 5.6-12.8 12.8" />
    </svg>
    <!-- Codex: code terminal hex -->
    <svg v-else-if="kind === 'codex'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <polyline points="8 7 3 12 8 17" />
      <polyline points="16 7 21 12 16 17" />
      <line x1="14" y1="5" x2="10" y2="19" />
    </svg>
    <!-- Antigravity: 4-point star -->
    <svg v-else-if="kind === 'antigravity'" viewBox="0 0 24 24" fill="currentColor">
      <path d="M12 2.5 14.6 9.4 21.5 12l-6.9 2.6L12 21.5l-2.6-6.9L2.5 12l6.9-2.6L12 2.5Z" />
    </svg>
    <!-- Generic AI node -->
    <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <rect x="6" y="6" width="12" height="12" rx="3" />
      <path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4" />
    </svg>
  </span>
</template>

<style scoped>
.provider-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: 0.375rem;
  flex: none;
}
.provider-icon.sm {
  width: 1.15rem;
  height: 1.15rem;
}
.provider-icon.sm svg {
  width: 0.72rem;
  height: 0.72rem;
}
.provider-icon.md {
  width: 1.5rem;
  height: 1.5rem;
}
.provider-icon.md svg {
  width: 0.9rem;
  height: 0.9rem;
}
.claude {
  color: #d97757;
  background: rgba(217, 119, 87, 0.14);
}
.codex {
  color: var(--app-success);
  background: var(--app-success-bg);
}
.antigravity {
  color: var(--app-info);
  background: var(--app-info-bg);
}
.generic {
  color: var(--app-muted);
  background: var(--app-surface);
}
</style>
