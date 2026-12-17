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
  if (name === 'github') return 'github'
  if (name === 'jira') return 'jira'
  if (name === 'signal') return 'signal'
  if (name === 'workflow') return 'workflow'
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
    <!-- GitHub steps: octocat outline -->
    <svg v-else-if="kind === 'github'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M9 19c-4.3 1.4-4.3-2.5-6-3m12 5v-3.5c0-1 .1-1.4-.5-2 2.8-.3 5.5-1.4 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.2 4.2 0 0 0-.1-3.2s-1.1-.3-3.5 1.3a12.3 12.3 0 0 0-6.2 0C6.5 2.8 5.4 3.1 5.4 3.1a4.2 4.2 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.5c0 4.6 2.7 5.7 5.5 6-.6.6-.6 1.2-.5 2V21" />
    </svg>
    <!-- Jira steps: a ticket -->
    <svg v-else-if="kind === 'jira'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M3 8a2 2 0 0 0 2-2h14a2 2 0 0 0 2 2v8a2 2 0 0 0-2 2H5a2 2 0 0 0-2-2Z" />
      <path d="M9 10h6M9 14h4" />
    </svg>
    <!-- Signal steps: chat bubble -->
    <svg v-else-if="kind === 'signal'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5Z" />
    </svg>
    <!-- Run workflow steps: a workflow inside a box -->
    <svg v-else-if="kind === 'workflow'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <rect x="3" y="3" width="18" height="18" rx="3" />
      <circle cx="8" cy="12" r="1.6" />
      <circle cx="16" cy="12" r="1.6" />
      <path d="M9.6 12h4.8" />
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
.jira {
  color: #2f6fd6;
  background: rgba(47, 111, 214, 0.12);
}
.signal {
  color: #3a76f0;
  background: rgba(58, 118, 240, 0.14);
}
.generic {
  color: var(--app-muted);
  background: var(--app-surface);
}
</style>
