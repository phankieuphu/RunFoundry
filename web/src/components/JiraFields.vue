<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  api,
  asksForJiraIssue,
  errorMessage,
  isJiraStep,
  JIRA_ACTIONS,
  needsJiraProject,
  writesToJira,
  type Step,
} from '@/api/client'

// The run-form fields of a workflow with Jira steps: the project that issues
// are created in, the issue key of each step that leaves it to the run, and a
// warning before anything is written to Jira.
const props = defineProps<{ steps: Step[]; disabled?: boolean }>()
const project = defineModel<string>('project', { required: true })
const issues = defineModel<Record<string, string>>('issues', { required: true })

const jiraSteps = computed(() => props.steps.filter(isJiraStep))
const asking = computed(() => jiraSteps.value.filter(asksForJiraIssue))
const fixed = computed(() => jiraSteps.value.filter((step) => step.issue))
const needsProject = computed(() => jiraSteps.value.some(needsJiraProject))
const writes = computed(() =>
  jiraSteps.value.filter(writesToJira).map((step) => ({
    id: step.id,
    action: (JIRA_ACTIONS.find((action) => action.id === step.action)?.label ?? String(step.action)).toLowerCase(),
    where:
      step.action === 'create_issue'
        ? `in project ${step.project || project.value || '(choose one above)'}`
        : `on issue ${step.issue || issues.value[step.id] || '(enter it above)'}`,
  })),
)

const account = ref<{ name: string; site: string } | null>(null)
const accountError = ref('')
const projects = ref<{ key: string; name: string }[] | null>(null)
const projectsError = ref('')

// Loads once, when the workflow turns out to use Jira.
watch(
  () => jiraSteps.value.length > 0,
  async (uses) => {
    if (!uses || account.value || accountError.value) return
    try {
      account.value = await api.jiraAccount()
    } catch (e) {
      accountError.value = errorMessage(e)
      return
    }
    if (!needsProject.value) return
    try {
      projects.value = await api.jiraProjects()
    } catch (e) {
      projectsError.value = errorMessage(e)
    }
  },
  { immediate: true },
)

function setIssue(id: string, value: string) {
  const key = value.trim().toUpperCase()
  const next = { ...issues.value }
  if (key) next[id] = key
  else delete next[id]
  issues.value = next
}
</script>

<template>
  <div v-if="jiraSteps.length" class="jira-fields" data-testid="jira-fields">
    <p v-if="accountError" class="jira-status error" role="alert" data-testid="jira-unavailable">{{ accountError }}</p>
    <p v-else-if="account" class="jira-status" data-testid="jira-account">
      Jira steps use <strong>{{ account.name }}</strong> on {{ account.site }}.
    </p>

    <div v-if="needsProject" class="jira-field">
      <label for="jira-project">Jira project <span class="hint">for created issues</span></label>
      <select
        v-if="projects && projects.length"
        id="jira-project"
        v-model="project"
        required
        :disabled="disabled"
        data-testid="jira-project"
      >
        <option disabled value="">Choose a project</option>
        <option v-for="p in projects" :key="p.key" :value="p.key">{{ p.key }} · {{ p.name }}</option>
      </select>
      <input
        v-else
        id="jira-project"
        :value="project"
        type="text"
        required
        pattern="[A-Za-z][A-Za-z0-9_]*"
        placeholder="Project key, e.g. ABC"
        :disabled="disabled"
        data-testid="jira-project"
        @input="project = ($event.target as HTMLInputElement).value.trim().toUpperCase()"
      />
      <small v-if="projectsError && !accountError" class="hint">Project list unavailable: {{ projectsError }}</small>
    </div>

    <div v-for="step in asking" :key="step.id" class="jira-field">
      <label :for="`jira-issue-${step.id}`">
        Jira issue for step <code>{{ step.id }}</code>
        <span class="hint">{{ step.action === 'add_comment' ? 'to comment on' : 'to read' }}</span>
      </label>
      <input
        :id="`jira-issue-${step.id}`"
        :value="issues[step.id] ?? ''"
        type="text"
        required
        pattern="[A-Za-z][A-Za-z0-9_]*-[1-9][0-9]*"
        placeholder="e.g. ABC-123"
        :disabled="disabled"
        :data-testid="`jira-issue-${step.id}`"
        @input="setIssue(step.id, ($event.target as HTMLInputElement).value)"
      />
    </div>
    <p v-for="step in fixed" :key="step.id" class="hint">
      Step <code>{{ step.id }}</code> {{ step.action === 'add_comment' ? 'comments on' : 'reads' }} {{ step.issue }}.
    </p>

    <div v-if="writes.length" class="write-notice" role="note" data-testid="jira-write-notice">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d="M12 9v4M12 17h.01" />
        <path d="M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z" />
      </svg>
      <div>
        <strong>This run writes to Jira{{ account ? ` as ${account.name}` : '' }}.</strong>
        <ul>
          <li v-for="write in writes" :key="write.id">
            Step <code>{{ write.id }}</code> will {{ write.action }} {{ write.where }}
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<style scoped>
.jira-fields {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.jira-status {
  margin: 0;
  font-size: 0.82rem;
  color: var(--app-muted);
}
.jira-status.error {
  padding: 0.5rem 0.7rem;
  border-radius: 0.5rem;
  background: var(--app-danger-bg, rgba(220, 38, 38, 0.08));
  color: var(--app-danger);
}
.jira-field label {
  display: block;
  margin-bottom: 0.3rem;
  font-size: 0.86rem;
  font-weight: 500;
}
.jira-field select,
.jira-field input {
  margin: 0;
  max-width: 22rem;
  padding: 0.4rem 0.6rem;
  font-size: 0.88rem;
  height: auto;
}
.hint {
  margin: 0;
  font-size: 0.78rem;
  font-weight: 400;
  color: var(--app-muted);
}
label .hint {
  margin-left: 0.35rem;
}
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
