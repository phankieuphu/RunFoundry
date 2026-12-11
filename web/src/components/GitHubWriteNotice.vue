<script setup lang="ts">
import { computed } from 'vue'
import { closesOnGitHub, GITHUB_ACTIONS, writesToGitHub, type Step } from '@/api/client'

// Warns before a run that will create or close issues or pull requests on GitHub.
const props = defineProps<{ steps: Step[]; repo: string }>()

const writes = computed(() =>
  props.steps.filter(writesToGitHub).map((step) => ({
    id: step.id,
    action:
      (GITHUB_ACTIONS.find((action) => action.id === step.action)?.label ?? String(step.action)).toLowerCase() +
      (closesOnGitHub(step.action) && step.number ? ` #${step.number}` : ''),
    repo: step.repo || props.repo || 'the repository you choose',
  })),
)
</script>

<template>
  <div v-if="writes.length" class="write-notice" role="note" data-testid="github-write-notice">
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
      <path d="M12 9v4M12 17h.01" />
      <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" />
    </svg>
    <div>
      <strong>This run writes to GitHub as your gh account.</strong>
      <ul>
        <li v-for="write in writes" :key="write.id">
          Step <code>{{ write.id }}</code> will {{ write.action }} in <code>{{ write.repo }}</code>
        </li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.write-notice {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 13px;
}
.write-notice svg {
  width: 18px;
  height: 18px;
  flex: none;
  margin-top: 1px;
}
.write-notice ul {
  margin: 4px 0 0;
  padding-left: 18px;
}
.write-notice li {
  margin: 0;
  list-style: disc;
}
.write-notice code {
  font-size: 12px;
}
</style>
