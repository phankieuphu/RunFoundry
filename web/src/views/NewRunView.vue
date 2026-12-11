<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorMessage, githubActionLabel, isGitHubStep, isJiraStep, jiraActionLabel, runStepsOf, type Workflow } from '@/api/client'
import GitHubWriteNotice from '@/components/GitHubWriteNotice.vue'
import JiraFields from '@/components/JiraFields.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import PullRequestFields from '@/components/PullRequestFields.vue'
import WorkspacePicker from '@/components/WorkspacePicker.vue'
import { parallelGroups } from '@/lib/parallel'

const props = defineProps<{ id: string }>()
const router = useRouter()

const workflow = ref<Workflow | null>(null)
const loadError = ref('')
const brief = ref('')
const workspace = ref('')
const githubRepo = ref('')
const pullRequests = ref<Record<string, number | undefined>>({})
const jiraProject = ref('')
const jiraIssues = ref<Record<string, string>>({})
// The repository source only matters when a GitHub step has no repo of its own.
const needsRepo = computed(
  () => (workflow.value ? runStepsOf(workflow.value) : []).some((step) => isGitHubStep(step) && !step.repo),
)
// Steps that wait for the same steps start together; the preview stacks them.
const stepGroups = computed(() => (workflow.value ? parallelGroups(workflow.value.steps, (step) => step.needs) : []))
const submitting = ref(false)

function stepKind(step: Workflow['steps'][number]): string {
  if (step.uses) return `runs ${step.uses}`
  if (isJiraStep(step)) return `jira ${jiraActionLabel(step)}`
  return isGitHubStep(step) ? `github ${githubActionLabel(step)}` : step.provider
}
const submitError = ref('')
const briefEl = ref<HTMLTextAreaElement>()

onMounted(async () => {
  try {
    workflow.value = await api.workflow(props.id)
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  briefEl.value?.focus()
})

async function start() {
  if (submitting.value || !brief.value.trim()) return
  submitting.value = true
  submitError.value = ''
  try {
    const numbers: Record<string, number> = {}
    for (const [step, n] of Object.entries(pullRequests.value)) if (n) numbers[step] = n
    const { id } = await api.startRun(props.id, { brief: brief.value }, workspace.value, {
      repo: needsRepo.value ? githubRepo.value : undefined,
      pullRequests: numbers,
    }, { project: jiraProject.value, issues: jiraIssues.value })
    await router.push({ name: 'run', params: { id } })
  } catch (e) {
    submitError.value = errorMessage(e)
  } finally {
    submitting.value = false
  }
}

function onKeydown(event: KeyboardEvent) {
  if ((event.metaKey || event.ctrlKey) && event.key === 'Enter' && !event.isComposing) {
    event.preventDefault()
    start()
  }
}
</script>

<template>
  <Teleport defer to="#topbar-title">
    <div class="topbar-slot">
      <RouterLink to="/workflows" class="topbar-crumb">Workflows</RouterLink>
      <span class="topbar-sep" aria-hidden="true">/</span>
      <span class="topbar-heading">{{ id }}</span>
    </div>
  </Teleport>

  <div class="page new-run-page" data-testid="new-run-page">
    <nav class="breadcrumb" aria-label="breadcrumb">
      <RouterLink to="/workflows" class="back-link">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="m15 18-6-6 6-6" />
        </svg>
        Back to workflows
      </RouterLink>
    </nav>

    <div v-if="loadError" role="alert" class="alert-box" data-testid="new-run-load-error">
      Could not load workflow: {{ loadError }}
    </div>
    <p v-else-if="!workflow" aria-busy="true" class="muted loading-note" data-testid="new-run-loading">Loading workflow…</p>

    <template v-else>
      <header class="page-head">
        <div class="title-row">
          <span class="wf-logo" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
              <rect x="3" y="3" width="7" height="7" rx="1.5" />
              <rect x="14" y="14" width="7" height="7" rx="1.5" />
              <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
            </svg>
          </span>
          <h1 data-testid="new-run-title">{{ workflow.id }}</h1>
          <span class="version-badge">v{{ workflow.version }}</span>
        </div>
        <p class="subtitle">
          Provide an input brief to execute {{ workflow.steps.length }} step{{ workflow.steps.length === 1 ? '' : 's' }}.
        </p>
      </header>

      <div class="pipeline-card">
        <span class="pipeline-label">Pipeline</span>
        <ol class="pipeline-steps" data-testid="new-run-steps">
          <template v-for="(group, g) in stepGroups" :key="group.join()">
            <li :class="['step-group', { parallel: group.length > 1 }]" :title="group.length > 1 ? 'These steps run at the same time' : undefined">
              <span v-for="idx in group" :key="idx" class="step-chip">
                <span class="step-num">{{ idx + 1 }}</span>
                <ProviderIcon :provider="workflow.steps[idx]!.uses ? 'workflow' : workflow.steps[idx]!.provider" size="sm" />
                <span class="step-name">{{ workflow.steps[idx]!.id }}</span>
                <span class="step-provider">· {{ stepKind(workflow.steps[idx]!) }}</span>
              </span>
            </li>
            <li v-if="g < stepGroups.length - 1" class="step-arrow" aria-hidden="true">→</li>
          </template>
        </ol>
      </div>

      <form class="form-card" data-testid="new-run-form" @submit.prevent="start">
        <div class="field workspace-field-wrap">
          <WorkspacePicker
            v-model="workspace"
            v-model:github="githubRepo"
            :github-steps="needsRepo"
            :disabled="submitting"
          />
        </div>
        <div v-if="runStepsOf(workflow).some((step) => step.action === 'read_pull_request')" class="field">
          <PullRequestFields v-model="pullRequests" :steps="runStepsOf(workflow)" :repo="githubRepo" :disabled="submitting" />
        </div>
        <GitHubWriteNotice :steps="runStepsOf(workflow)" :repo="githubRepo" />
        <JiraFields
          v-model:project="jiraProject"
          v-model:issues="jiraIssues"
          :steps="runStepsOf(workflow)"
          :disabled="submitting"
          class="field"
        />
        <div class="field">
          <div class="field-head">
            <label for="new-run-brief">Brief</label>
            <span class="field-hint">Passed as <code v-pre>{{ input.brief }}</code></span>
          </div>
          <textarea
            id="new-run-brief"
            ref="briefEl"
            v-model="brief"
            name="brief"
            class="brief-textarea"
            data-testid="new-run-brief"
            rows="8"
            required
            placeholder="Describe the goal, context, or content for this workflow run…"
            :aria-invalid="submitError ? true : undefined"
            @keydown="onKeydown"
          ></textarea>
          <p v-if="submitError" role="alert" class="field-error" data-testid="new-run-error">{{ submitError }}</p>
        </div>

        <footer class="form-footer">
          <span class="shortcut-hint">Tip: Press ⌘/Ctrl + Enter to start</span>
          <div class="form-actions">
            <RouterLink to="/workflows" class="btn-secondary">Cancel</RouterLink>
            <button
              type="submit"
              class="btn-primary"
              data-testid="new-run-submit"
              :aria-busy="submitting"
              :disabled="submitting || !brief.trim()"
            >
              <svg v-if="!submitting" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                <path d="M8 5.14v14l11-7-11-7Z" />
              </svg>
              <span>{{ submitting ? 'Starting…' : 'Start run' }}</span>
            </button>
          </div>
        </footer>
      </form>
    </template>
  </div>
</template>

<style scoped>
.topbar-slot {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
}
.topbar-crumb {
  color: var(--app-muted);
  text-decoration: none;
  font-size: 0.875rem;
}
.topbar-crumb:hover {
  color: var(--app-text);
  text-decoration: underline;
}
.topbar-sep {
  color: var(--app-muted);
  font-size: 0.875rem;
}
.topbar-heading {
  font-weight: 600;
  font-size: 0.925rem;
  color: var(--app-text);
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.new-run-page {
  max-width: 48rem;
  padding-top: 1rem;
}

.breadcrumb {
  margin-bottom: 0.875rem;
}
.back-link {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.8125rem;
  font-weight: 500;
  color: var(--app-muted);
  text-decoration: none;
}
.back-link:hover {
  color: var(--app-text);
}
.back-link svg {
  width: 0.95rem;
  height: 0.95rem;
}

.loading-note {
  padding: 2rem 0;
  text-align: center;
}
.alert-box {
  margin-bottom: 1rem;
  padding: 0.7rem 0.95rem;
  border-radius: 0.625rem;
  border: 1px solid color-mix(in srgb, var(--app-danger) 40%, var(--app-border));
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.85rem;
}

.page-head {
  margin-bottom: 1rem;
}
.title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.55rem;
}
.wf-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: 0.5rem;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-accent);
}
.wf-logo svg {
  width: 1.05rem;
  height: 1.05rem;
}
.title-row h1 {
  margin: 0;
  font-size: 1.35rem;
  font-weight: 600;
  letter-spacing: -0.015em;
}
.version-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.375rem;
  background: var(--app-surface);
  border: 1px solid var(--app-border);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.72rem;
}
.subtitle {
  margin: 0.4rem 0 0;
  font-size: 0.875rem;
  color: var(--app-muted);
}

.pipeline-card {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  padding: 0.85rem 1rem;
  margin-bottom: 1rem;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-sidebar-bg);
}
.pipeline-label {
  font-size: 0.72rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--app-muted);
}
.pipeline-steps {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.4rem;
}
.step-group {
  list-style: none;
  margin: 0;
  display: inline-flex;
}
.step-group.parallel {
  flex-direction: column;
  align-items: flex-start;
  gap: 0.3rem;
  padding: 0.3rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.75rem;
}
.step-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.25rem 0.6rem 0.25rem 0.35rem;
  border-radius: 999px;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  font-size: 0.8rem;
}
.step-num {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.15rem;
  height: 1.15rem;
  border-radius: 50%;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.68rem;
  font-weight: 600;
}
.step-name {
  font-weight: 500;
  color: var(--app-text);
}
.step-provider {
  color: var(--app-muted);
  font-size: 0.76rem;
}
.step-arrow {
  list-style: none;
  margin: 0;
  color: var(--app-muted);
  font-size: 0.78rem;
}

.form-card {
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  overflow: hidden;
  box-shadow: var(--app-shadow-sm);
}
.field {
  padding: 1.15rem 1.25rem 1rem;
}
.workspace-field-wrap {
  padding-bottom: 0;
}
.field-head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
}
.field-head label {
  margin: 0;
  font-size: 0.875rem;
  font-weight: 600;
  color: var(--app-text);
}
.field-hint {
  font-size: 0.75rem;
  color: var(--app-muted);
}
.field-hint code {
  padding: 0.1rem 0.35rem;
  font-size: 0.72rem;
}
.brief-textarea {
  width: 100%;
  margin: 0;
  padding: 0.75rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.925rem;
  line-height: 1.6;
  resize: vertical;
  box-shadow: none;
}
.brief-textarea:focus {
  border-color: var(--app-info);
  box-shadow: var(--app-ring);
}
.field-error {
  margin: 0.5rem 0 0;
  font-size: 0.8125rem;
  color: var(--app-danger);
}

.form-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  padding: 0.8rem 1.25rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.shortcut-hint {
  font-size: 0.75rem;
  color: var(--app-muted);
}
.form-actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.48rem 0.95rem;
  border-radius: 0.5rem;
  font-size: 0.84rem;
  font-weight: 500;
  line-height: 1.35;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover:not(:disabled) {
  opacity: 0.9;
}
.btn-primary:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.btn-primary svg {
  width: 0.85rem;
  height: 0.85rem;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
</style>
