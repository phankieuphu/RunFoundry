<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  api,
  ApiError,
  asksForSignalGroup,
  errorMessage,
  isGitHubStep,
  isSignalStep,
  runStepsOf,
  SIGN_IN_HINT,
  signalActionLabel,
  type AIModel,
  type SignalRunInputs,
  type SupervisionConfig,
  type ValidationIssue,
  type Workflow,
} from '@/api/client'
import { createDefaultSupervisionConfig, validateSupervisionConfigLocally } from '@/api/supervision'
import GitHubWriteNotice from '@/components/GitHubWriteNotice.vue'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import JiraFields from '@/components/JiraFields.vue'
import ChatComposer from '@/components/ChatComposer.vue'
import ModelSelector from '@/components/ModelSelector.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import PullRequestFields from '@/components/PullRequestFields.vue'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import SignalFields from '@/components/SignalFields.vue'
import SuperviseToggle from '@/components/supervision/SuperviseToggle.vue'
import SupervisionConfigPanel from '@/components/supervision/SupervisionConfigPanel.vue'
import WorkspacePicker from '@/components/WorkspacePicker.vue'
import { useModelPreferences } from '@/composables/useModelPreferences'
import { usePermissions } from '@/composables/usePermissions'
import { useRuntimeInfo } from '@/composables/useRuntimeInfo'
import { pickProvider, settings } from '@/stores/settings'
import { refreshChats, setChatSupervisionSummary } from '@/stores/chats'

const router = useRouter()
const { effectiveModelId } = useModelPreferences()
const {
  isMultiUser,
  role,
  canStartRuns,
  canActivateSupervision,
  canEditSupervisionPolicy,
} = usePermissions()
const { state: runtimeState, loadRuntimeInfo } = useRuntimeInfo()
const showSuperviseControls = computed(() => !isMultiUser.value || canActivateSupervision.value)
const policyReadOnly = computed(() => isMultiUser.value && !canEditSupervisionPolicy.value)
const workflowStartBlocked = computed(
  () => Boolean(workflow.value) && isMultiUser.value && !canStartRuns.value,
)
const providers = ref<string[]>([])
const provider = ref('')
const workflows = ref<Workflow[]>([])
// '' means no workflow: chat with the provider directly.
const workflowId = ref('')
const message = ref('')
// Supervise mode draft configuration for New Chat (disabled by default).
const supervisionConfig = ref<SupervisionConfig>(createDefaultSupervisionConfig(false))
const supervisionErrors = ref<ValidationIssue[]>([])
const supervisionWarnings = ref<ValidationIssue[]>([])
const requiresSignInForSupervision = computed(() => runtimeState.info?.signedIn === false)
// Optional folder for the agents when the message starts a workflow run.
const workspace = ref('')
// GitHub repository and pull request numbers for workflows with GitHub steps.
const githubRepo = ref('')
const pullRequests = ref<Record<string, number | undefined>>({})
// Jira project and issue keys for workflows with Jira steps.
const jiraProject = ref('')
const jiraIssues = ref<Record<string, string>>({})
// Signal groups and explicit write confirmation for workflows with Signal steps.
const signalGroups = ref<Record<string, string>>({})
const signalAllowWrites = ref(false)
const loading = ref(true)
const loadError = ref('')
const sending = ref(false)
const sendError = ref('')
const composer = ref<InstanceType<typeof ChatComposer>>()

const workflow = computed(() => workflows.value.find((w) => w.id === workflowId.value))
// Steps the run executes, including those of workflows it runs.
const runSteps = computed(() => (workflow.value ? runStepsOf(workflow.value) : []))
const readsPullRequests = computed(() => runSteps.value.some((step) => isGitHubStep(step) && step.action === 'read_pull_request'))
const needsRepo = computed(
  () => runSteps.value.some((step) => isGitHubStep(step) && !step.repo),
)
const signalSteps = computed(() => runSteps.value.filter(isSignalStep))
const requiredSignalGroupSteps = computed(() => signalSteps.value.filter(asksForSignalGroup))
const workflowStepIds = computed(() => runSteps.value.map((step) => step.id))

function setSuperviseEnabled(enabled: boolean) {
  supervisionConfig.value = {
    ...supervisionConfig.value,
    enabled,
  }
  if (!enabled) {
    supervisionErrors.value = []
    supervisionWarnings.value = []
  }
}

function extractValidationIssues(error: unknown): ValidationIssue[] {
  if (!(error instanceof ApiError) || !error.details || typeof error.details !== 'object') return []
  const details = error.details as { errors?: unknown }
  if (!Array.isArray(details.errors)) return []
  return details.errors.filter(
    (item): item is ValidationIssue =>
      Boolean(item) &&
      typeof item === 'object' &&
      typeof (item as ValidationIssue).path === 'string' &&
      typeof (item as ValidationIssue).message === 'string',
  )
}

watch(workflowId, () => {
  signalGroups.value = {}
  signalAllowWrites.value = false
})

onMounted(async () => {
  void loadRuntimeInfo()
  try {
    const [info, catalog] = await Promise.all([api.info(), api.workflows()])
    providers.value = info.providers
    provider.value = pickProvider(settings.chatProvider, info.providers)
    workflows.value = catalog
  } catch (e) {
    loadError.value = errorMessage(e)
  } finally {
    loading.value = false
  }
  composer.value?.focus()
})

function onModelChange(_modelId: string, model: AIModel | null) {
  if (!workflow.value && model && providers.value.includes(model.provider)) {
    provider.value = model.provider
  }
}

async function send(content: string) {
  sending.value = true
  sendError.value = ''
  supervisionErrors.value = []
  supervisionWarnings.value = []
  try {
    if (supervisionConfig.value.enabled) {
      const localCheck = validateSupervisionConfigLocally(
        supervisionConfig.value,
        workflow.value ? workflowStepIds.value : undefined,
      )
      supervisionWarnings.value = localCheck.warnings
      if (!localCheck.valid) {
        supervisionErrors.value = localCheck.errors
        sendError.value = 'Fix the supervision configuration errors before continuing.'
        return
      }
    }

    const chosenModelId = effectiveModelId.value ?? undefined
    if (workflow.value) {
      if (workflowStartBlocked.value) {
        sendError.value = 'Your current role does not allow starting workflow runs.'
        return
      }
      const missingSignalStep = requiredSignalGroupSteps.value.find((step) => !signalGroups.value[step.id])
      if (missingSignalStep) {
        sendError.value = `Select a Signal group for step "${missingSignalStep.id}" before starting this workflow.`
        return
      }
      // The message becomes the workflow's brief.
      const numbers: Record<string, number> = {}
      for (const [step, n] of Object.entries(pullRequests.value)) if (n) numbers[step] = n
      const signalPayload: SignalRunInputs | undefined = signalSteps.value.length
        ? {
            signalGroups: Object.keys(signalGroups.value).length ? signalGroups.value : undefined,
            signalAllowWrites: signalAllowWrites.value,
          }
        : undefined
      const runOptions: { modelId?: string; supervise?: boolean; supervision?: SupervisionConfig } = {}
      if (chosenModelId) runOptions.modelId = chosenModelId
      if (supervisionConfig.value.enabled && showSuperviseControls.value) {
        runOptions.supervise = true
        if (!policyReadOnly.value) {
          runOptions.supervision = supervisionConfig.value
        }
      }
      const hasRunOptions = Object.keys(runOptions).length > 0
      const { id } = hasRunOptions
        ? await api.startRun(
            workflow.value.id,
            { brief: content },
            workspace.value,
            {
              repo: needsRepo.value ? githubRepo.value : undefined,
              pullRequests: numbers,
            },
            { project: jiraProject.value, issues: jiraIssues.value },
            signalPayload,
            undefined,
            runOptions,
          )
        : await api.startRun(
            workflow.value.id,
            { brief: content },
            workspace.value,
            {
              repo: needsRepo.value ? githubRepo.value : undefined,
              pullRequests: numbers,
            },
            { project: jiraProject.value, issues: jiraIssues.value },
            signalPayload,
          )
      await router.push({ name: 'run', params: { id } })
    } else {
      const created =
        supervisionConfig.value.enabled && showSuperviseControls.value && !policyReadOnly.value
          ? await api.createChat(provider.value, content, supervisionConfig.value)
          : await api.createChat(provider.value, content)
      if (created.supervision) {
        setChatSupervisionSummary(created.id, created.supervision)
      }
      refreshChats()
      await router.push({ name: 'chat', params: { id: created.id } })
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) {
      sendError.value = SIGN_IN_HINT
    } else {
      const issues = extractValidationIssues(e)
      if (issues.length > 0) supervisionErrors.value = issues
      sendError.value = errorMessage(e)
    }
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <div class="home" data-testid="chats-page">
    <div class="hero">
      <h1 class="greeting" data-testid="chats-greeting">
        <img class="logo" src="/favicon.svg" alt="" aria-hidden="true" width="36" height="36" />
        {{ workflow ? `Run ${workflow.id}` : 'What can I help with?' }}
      </h1>

      <p v-if="loading" data-testid="chats-loading" aria-busy="true" class="muted center">Loading…</p>
      <p v-else-if="loadError" role="alert" class="error center" data-testid="chats-load-error">Could not load: {{ loadError }}</p>
      <template v-else>
        <RuntimeAccessBanner class="workspace-row" />
        <div class="model-row">
          <ModelSelector
            id="chats-model-select"
            :workflow-steps="workflow ? runSteps : undefined"
            :disabled="sending"
            @change="onModelChange"
          />
        </div>
        <WorkspacePicker
          v-if="workflow"
          v-model="workspace"
          v-model:github="githubRepo"
          :github-steps="needsRepo"
          class="workspace-row"
          :disabled="sending"
        />
        <PullRequestFields
          v-if="workflow && readsPullRequests"
          v-model="pullRequests"
          :steps="runSteps"
          :repo="githubRepo"
          class="workspace-row"
          :disabled="sending"
        />
        <GitHubWriteNotice v-if="workflow" :steps="runSteps" :repo="githubRepo" class="workspace-row" />
        <JiraFields
          v-if="workflow"
          v-model:project="jiraProject"
          v-model:issues="jiraIssues"
          :steps="runSteps"
          :disabled="sending"
          class="workspace-row"
        />
        <SignalFields
          v-if="workflow && signalSteps.length"
          v-model:groups="signalGroups"
          v-model:allow-writes="signalAllowWrites"
          :steps="runSteps"
          :disabled="sending"
          class="workspace-row"
        />
        <PermissionNotice
          v-if="workflowStartBlocked"
          :role="role"
          message="Your current role allows you to inspect runs, not start new workflow runs."
          required-role-hint="An Operator, Supervisor, or Administrator can start supervised runs."
          compact
          class="workspace-row"
          data-testid="chats-run-permission-notice"
        />
        <ChatComposer
          ref="composer"
          v-model="message"
          :busy="sending || workflowStartBlocked"
          :placeholder="workflow ? `Describe the brief for ${workflow.id}…` : 'Ask anything'"
          :submit-label="workflow ? 'Run workflow' : 'Start chat'"
          :show-supervise-toggle="showSuperviseControls"
          :supervise-enabled="showSuperviseControls && supervisionConfig.enabled"
          @update:supervise-enabled="setSuperviseEnabled"
          @send="send"
        >
          <template #tools>
            <label class="pill" title="Workflow">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="3" width="7" height="7" rx="1.5" />
                <rect x="14" y="14" width="7" height="7" rx="1.5" />
                <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
              </svg>
              <select v-model="workflowId" name="workflow" aria-label="Workflow" data-testid="chats-workflow-select">
                <option value="">No workflow</option>
                <option v-for="w in workflows" :key="w.id" :value="w.id">{{ w.id }}</option>
              </select>
            </label>
            <label v-if="!workflow" class="pill provider-pill" title="Provider">
              <ProviderIcon v-if="provider" :provider="provider" size="sm" class="pill-provider-icon" />
              <select v-model="provider" name="provider" aria-label="Provider" data-testid="chats-provider-select" required>
                <option v-for="id in providers" :key="id" :value="id">{{ id }}</option>
              </select>
            </label>
          </template>
        </ChatComposer>

        <section
          v-if="showSuperviseControls"
          class="supervise-card"
          aria-label="Supervise mode"
          data-testid="chats-supervision-section"
        >
          <SuperviseToggle
            :model-value="supervisionConfig.enabled"
            :disabled="sending"
            :requires-sign-in="requiresSignInForSupervision"
            @update:model-value="setSuperviseEnabled"
          />
          <SupervisionConfigPanel
            v-if="supervisionConfig.enabled"
            v-model="supervisionConfig"
            :workflow-id="workflow?.id"
            :step-ids="workflowStepIds"
            :disabled="sending"
            :read-only="policyReadOnly"
            :server-errors="supervisionErrors"
            :server-warnings="supervisionWarnings"
            class="supervise-panel-inner"
          />
        </section>

        <p v-if="sendError" role="alert" class="error center" data-testid="chats-send-error">{{ sendError }}</p>
        <ol v-else-if="workflow" class="steps" aria-label="Workflow steps" data-testid="chats-workflow-steps">
          <template v-for="(step, index) in workflow.steps" :key="step.id">
            <li>
              <span class="step-index">{{ index + 1 }}</span>
              <ProviderIcon :provider="step.uses ? 'workflow' : step.provider" size="sm" />
              <span class="step-name">{{ step.id }}</span>
              <span class="muted">
                · {{ step.uses ? `runs ${step.uses}` : isSignalStep(step) ? `signal ${signalActionLabel(step)}` : step.provider }}
              </span>
            </li>
            <li v-if="index < workflow.steps.length - 1" class="step-sep" aria-hidden="true">→</li>
          </template>
        </ol>
        <template v-else>
          <div v-if="workflows.length" class="quick-workflows" aria-label="Quick start a workflow">
            <span class="quick-label">Or run a workflow:</span>
            <button
              v-for="w in workflows.slice(0, 4)"
              :key="w.id"
              type="button"
              class="quick-chip"
              @click="workflowId = w.id; composer?.focus()"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="3" y="3" width="7" height="7" rx="1.5" />
                <rect x="14" y="14" width="7" height="7" rx="1.5" />
                <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
              </svg>
              <span>{{ w.id }}</span>
              <span class="quick-steps">{{ w.steps.length }}</span>
            </button>
          </div>
          <p class="hint muted center" data-testid="chats-hint">Enter to send · Shift+Enter for a new line</p>
        </template>
      </template>
    </div>
  </div>
</template>

<style scoped>
.workspace-row {
  width: 100%;
  margin-bottom: 0.75rem;
}
.supervise-card {
  width: 100%;
  margin-top: 0.85rem;
  padding: 0.75rem 0.95rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}
.supervise-panel-inner {
  border: 0;
  padding: 0.5rem 0 0;
  border-top: 1px solid var(--app-border);
  border-radius: 0;
  background: transparent;
}
.model-row {
  width: 100%;
  margin-bottom: 0.75rem;
  padding: 0.6rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.75rem;
  background: var(--app-card-bg);
}
.home {
  min-height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1rem 1.25rem 12vh;
  background: radial-gradient(
    ellipse 68% 48% at 50% 14%,
    color-mix(in srgb, var(--app-accent) 11%, transparent),
    transparent 72%
  );
}
.hero {
  width: 100%;
  max-width: var(--app-content-width);
}
.greeting {
  margin: 0 0 1.75rem;
  text-align: center;
  font-size: 1.875rem;
  font-weight: 500;
  letter-spacing: -0.01em;
  color: var(--app-text);
}
.logo {
  display: inline-block;
  width: 2.1rem;
  height: 2.1rem;
  margin-right: 0.5rem;
  border-radius: 0.55rem;
  vertical-align: -0.45rem;
  box-shadow: 0 2px 10px rgba(37, 99, 235, 0.35);
}
.center {
  text-align: center;
}
.error {
  margin-top: 0.75rem;
  color: var(--app-danger);
}
.hint {
  margin-top: 0.75rem;
  font-size: 0.75rem;
}

/* Compact pill-shaped selects in the composer toolbar. */
.pill {
  position: relative;
  display: inline-flex;
  align-items: center;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  color: var(--app-muted);
  font-size: 0.8125rem;
}
.pill:hover {
  background: var(--app-surface);
  color: var(--app-text);
}
.pill svg {
  position: absolute;
  left: 0.625rem;
  width: 0.9375rem;
  height: 0.9375rem;
  pointer-events: none;
}
.pill-provider-icon {
  position: absolute;
  left: 0.45rem;
  pointer-events: none;
}
.provider-pill select {
  padding-left: 1.95rem;
}
.pill select {
  width: auto;
  height: 2rem;
  margin: 0;
  padding: 0 1.75rem 0 1.875rem;
  border: 0;
  border-radius: 999px;
  background-color: transparent;
  background-position: center right 0.5rem;
  background-size: 0.875rem auto;
  color: inherit;
  font-size: inherit;
  box-shadow: none;
  cursor: pointer;
}
.pill select:focus {
  box-shadow: none;
}

.quick-workflows {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 0.45rem;
  margin-top: 1.15rem;
}
.quick-label {
  font-size: 0.75rem;
  color: var(--app-muted);
  margin-right: 0.15rem;
}
.quick-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.3rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.quick-chip:hover {
  background: var(--app-surface);
  border-color: color-mix(in srgb, var(--app-text) 20%, var(--app-border));
}
.quick-chip svg {
  width: 0.85rem;
  height: 0.85rem;
  color: var(--app-muted);
}
.quick-steps {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.15rem;
  height: 1.15rem;
  padding: 0 0.3rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.6875rem;
  font-weight: 600;
}

.steps {
  list-style: none;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 0.4rem;
  margin: 1rem 0 0;
  padding: 0;
  font-size: 0.8125rem;
}
.steps li {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  margin: 0;
  padding: 0.25rem 0.7rem 0.25rem 0.375rem;
  border: 1px solid var(--app-border);
  border-radius: 999px;
  background: var(--app-card-bg);
  list-style: none;
}
.steps li.step-sep {
  border: 0;
  padding: 0 0.1rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
}
.step-name {
  font-weight: 500;
}
.step-index {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  background: var(--app-surface);
  font-size: 0.6875rem;
  font-weight: 600;
}
</style>
