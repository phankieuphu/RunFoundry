<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, errorMessage, isGitHubStep, type PullRequestSummary, type Step } from '@/api/client'

// Asks for the pull request number of each GitHub step that leaves it to the
// run, suggesting the open pull requests of the repository the step reads.
const props = defineProps<{ steps: Step[]; repo: string; disabled?: boolean }>()
const numbers = defineModel<Record<string, number | undefined>>({ required: true })

const githubSteps = computed(() => props.steps.filter((step) => isGitHubStep(step) && step.action === 'read_pull_request'))
const asking = computed(() => githubSteps.value.filter((step) => !step.number))
const fixed = computed(() => githubSteps.value.filter((step) => step.number))

function repoOf(step: Step): string {
  return step.repo || props.repo
}

// Open pull requests by repository; a failed lookup only loses suggestions.
const pulls = ref<Record<string, PullRequestSummary[]>>({})
const pullErrors = ref<Record<string, string>>({})

watch(
  () => [...new Set(asking.value.map(repoOf).filter(Boolean))],
  async (repos) => {
    for (const repo of repos) {
      if (pulls.value[repo] || pullErrors.value[repo]) continue
      try {
        pulls.value[repo] = await api.githubPulls(repo)
      } catch (e) {
        pullErrors.value[repo] = errorMessage(e)
      }
    }
  },
  { immediate: true },
)

function setNumber(id: string, value: string) {
  const n = Number.parseInt(value, 10)
  numbers.value = { ...numbers.value, [id]: Number.isFinite(n) && n > 0 ? n : undefined }
}

function listId(step: Step): string {
  return `pulls-${step.id}`
}
</script>

<template>
  <div v-if="githubSteps.length" class="pr-fields" data-testid="pull-request-fields">
    <div v-for="step in asking" :key="step.id" class="pr-field">
      <label :for="`pr-${step.id}`">
        Pull request for step <code>{{ step.id }}</code>
        <span v-if="repoOf(step)" class="pr-repo">in {{ repoOf(step) }}</span>
        <span v-else class="pr-repo missing">choose a repository above</span>
      </label>
      <div class="pr-input-row">
        <span class="hash" aria-hidden="true">#</span>
        <input
          :id="`pr-${step.id}`"
          type="number"
          min="1"
          step="1"
          inputmode="numeric"
          required
          placeholder="Number"
          :list="repoOf(step) ? listId(step) : undefined"
          :value="numbers[step.id] ?? ''"
          :disabled="disabled"
          :data-testid="`pull-request-${step.id}`"
          @input="setNumber(step.id, ($event.target as HTMLInputElement).value)"
        />
        <datalist v-if="repoOf(step)" :id="listId(step)">
          <option v-for="pr in pulls[repoOf(step)] ?? []" :key="pr.number" :value="pr.number">
            {{ pr.title }}{{ pr.draft ? ' (draft)' : '' }} · @{{ pr.author }}
          </option>
        </datalist>
      </div>
      <small v-if="repoOf(step) && pulls[repoOf(step)]?.length === 0" class="pr-hint">No open pull requests; enter any number.</small>
      <small v-else-if="repoOf(step) && pullErrors[repoOf(step)]" class="pr-hint">
        Suggestions unavailable: {{ pullErrors[repoOf(step)] }}
      </small>
    </div>
    <p v-for="step in fixed" :key="step.id" class="pr-fixed">
      Step <code>{{ step.id }}</code> reads pull request #{{ step.number }} from {{ repoOf(step) || 'the chosen repository' }}.
    </p>
  </div>
</template>

<style scoped>
.pr-fields {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.pr-field label {
  display: block;
  margin-bottom: 0.3rem;
  font-size: 0.86rem;
  font-weight: 500;
}
.pr-repo {
  margin-left: 0.35rem;
  font-weight: 400;
  color: var(--app-muted);
}
.pr-repo.missing {
  color: var(--app-danger);
}
.pr-input-row {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  max-width: 14rem;
}
.hash {
  color: var(--app-muted);
}
.pr-input-row input {
  margin: 0;
  padding: 0.4rem 0.6rem;
  font-size: 0.88rem;
  height: auto;
}
.pr-hint,
.pr-fixed {
  margin: 0.25rem 0 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}
</style>
