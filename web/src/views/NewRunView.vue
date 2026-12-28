<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  api,
  asksForSignalGroup,
  errorMessage,
  githubActionLabel,
  isGitHubStep,
  isJiraStep,
  isSignalStep,
  jiraActionLabel,
  runStepsOf,
  signalActionLabel,
  type ChatSupervisionPolicy,
  type SignalRunInputs,
  type SupervisionConfig,
  type ValidationIssue,
  type Workflow,
} from '@/api/client'
import { cloneSupervisionConfig, createDefaultSupervisionConfig, validateSupervisionConfigLocally } from '@/api/supervision'
import GitHubWriteNotice from '@/components/GitHubWriteNotice.vue'
import PermissionNotice from '@/components/identity/PermissionNotice.vue'
import JiraFields from '@/components/JiraFields.vue'
import ModelSelector from '@/components/ModelSelector.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import PullRequestFields from '@/components/PullRequestFields.vue'
import RunAccounts from '@/components/RunAccounts.vue'
import RuntimeAccessBanner from '@/components/RuntimeAccessBanner.vue'
import SignalFields from '@/components/SignalFields.vue'
import SupervisionConfigPanel from '@/components/supervision/SupervisionConfigPanel.vue'
import WorkspacePicker from '@/components/WorkspacePicker.vue'
import { useModelPreferences } from '@/composables/useModelPreferences'
import { usePermissions } from '@/composables/usePermissions'
import { loadChatSupervision } from '@/stores/chats'
import { parallelGroups } from '@/lib/parallel'
import {
  composePromptWithFiles,
  formatFileSize,
  PROMPT_FILE_ACCEPT,
  readPromptFile,
  type AttachedPromptFile,
} from '@/lib/promptFile'

const props = defineProps<{ id: string; chatId?: string }>()
const router = useRouter()
const { effectiveModelId } = useModelPreferences()
const {
  isMultiUser,
  role,
  canStartRuns,
  canActivateSupervision,
  canEditSupervisionPolicy,
} = usePermissions()
const startBlockedByRole = computed(() => isMultiUser.value && !canStartRuns.value)
const canToggleSupervise = computed(() => !isMultiUser.value || canActivateSupervision.value)
const policyReadOnly = computed(() => isMultiUser.value && !canEditSupervisionPolicy.value)

const resolvedChatId = computed(() => {
  if (props.chatId?.trim()) return props.chatId.trim()
  if (typeof window === 'undefined') return ''
  try {
    return new URLSearchParams(window.location.search).get('chatId')?.trim() ?? ''
  } catch {
    return ''
  }
})
const inheritedPolicy = ref<ChatSupervisionPolicy | null>(null)
const inheritedPolicyLoading = ref(false)
const inheritedPolicyError = ref('')
const useInheritedPolicy = ref(false)
const customizePolicy = ref(false)
const customPolicyConfig = ref<SupervisionConfig>(createDefaultSupervisionConfig(true))
const policyValidationErrors = ref<ValidationIssue[]>([])

const workflow = ref<Workflow | null>(null)
const loadError = ref('')
const brief = ref('')
const attachedFiles = ref<AttachedPromptFile[]>([])
const fileError = ref('')
const dragging = ref(false)
const workspace = ref('')
const githubRepo = ref('')
const githubAccount = ref('')
const profiles = ref<Record<string, string>>({})
const pullRequests = ref<Record<string, number | undefined>>({})
const jiraProject = ref('')
const jiraIssues = ref<Record<string, string>>({})
const signalGroups = ref<Record<string, string>>({})
const signalAllowWrites = ref(false)
// The supervisor is on by default; unticking turns it off for this run.
const supervise = ref(true)
// The supervisor only decides about agent steps; a workflow may turn it on itself.
const hasAgentSteps = computed(() =>
  runSteps.value.some((step) => !isGitHubStep(step) && !isJiraStep(step) && !isSignalStep(step)),
)
const runSteps = computed(() => (workflow.value ? runStepsOf(workflow.value) : []))
// The repository source only matters when a GitHub step has no repo of its own.
const needsRepo = computed(
  () => runSteps.value.some((step) => isGitHubStep(step) && !step.repo),
)
const signalSteps = computed(() => runSteps.value.filter(isSignalStep))
const requiredSignalGroupSteps = computed(() => signalSteps.value.filter(asksForSignalGroup))
const hasRequiredSignalGroups = computed(() =>
  requiredSignalGroupSteps.value.every((step) => Boolean(signalGroups.value[step.id])),
)
// Steps that wait for the same steps start together; the preview stacks them.
const stepGroups = computed(() => (workflow.value ? parallelGroups(workflow.value.steps, (step) => step.needs) : []))
const submitting = ref(false)
const canStart = computed(
  () =>
    !submitting.value &&
    !startBlockedByRole.value &&
    (brief.value.trim() !== '' || attachedFiles.value.length > 0) &&
    hasRequiredSignalGroups.value,
)

function stepKind(step: Workflow['steps'][number]): string {
  if (step.uses) return `runs ${step.uses}`
  if (isJiraStep(step)) return `jira ${jiraActionLabel(step)}`
  if (isSignalStep(step)) return `signal ${signalActionLabel(step)}`
  return isGitHubStep(step) ? `github ${githubActionLabel(step)}` : step.provider
}
const submitError = ref('')
const briefEl = ref<HTMLTextAreaElement>()
const fileInput = ref<HTMLInputElement>()

onMounted(async () => {
  const chatId = resolvedChatId.value
  const chatPolicyPromise = chatId
    ? (async () => {
        inheritedPolicyLoading.value = true
        inheritedPolicyError.value = ''
        try {
          const policy = await loadChatSupervision(chatId)
          if (policy && policy.config.enabled) {
            inheritedPolicy.value = policy
            useInheritedPolicy.value = true
            customPolicyConfig.value = cloneSupervisionConfig(policy.config)
          }
        } catch (e) {
          inheritedPolicyError.value = errorMessage(e)
        } finally {
          inheritedPolicyLoading.value = false
        }
      })()
    : Promise.resolve()

  try {
    workflow.value = await api.workflow(props.id)
  } catch (e) {
    loadError.value = errorMessage(e)
  }
  await chatPolicyPromise
  briefEl.value?.focus()
})

async function addFiles(list: FileList | File[]) {
  fileError.value = ''
  for (const file of Array.from(list)) {
    try {
      const read = await readPromptFile(file)
      const existing = attachedFiles.value.findIndex((f) => f.name === read.name)
      if (existing >= 0) {
        attachedFiles.value.splice(existing, 1, read)
      } else {
        attachedFiles.value.push(read)
      }
    } catch (e) {
      fileError.value = e instanceof Error ? e.message : 'Could not read file.'
    }
  }
}

function openFilePicker() {
  if (submitting.value) return
  fileInput.value?.click()
}

async function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  if (input.files && input.files.length > 0) {
    await addFiles(input.files)
  }
  input.value = ''
}

function removeFile(id: string) {
  attachedFiles.value = attachedFiles.value.filter((f) => f.id !== id)
  fileError.value = ''
}

function insertIntoBrief(file: AttachedPromptFile) {
  brief.value = brief.value.trim() ? `${brief.value.trimEnd()}\n\n${file.content}` : file.content
  removeFile(file.id)
  briefEl.value?.focus()
}

function onDragOver(event: DragEvent) {
  if (event.dataTransfer?.types.includes('Files')) {
    event.preventDefault()
    dragging.value = true
  }
}

function onDragLeave(event: DragEvent) {
  const current = event.currentTarget as HTMLElement | null
  const related = event.relatedTarget as Node | null
  if (!current || !related || !current.contains(related)) {
    dragging.value = false
  }
}

async function onDrop(event: DragEvent) {
  dragging.value = false
  if (submitting.value) return
  const files = event.dataTransfer?.files
  if (files && files.length > 0) {
    event.preventDefault()
    await addFiles(files)
  }
}

async function start() {
  if (!canStart.value) return
  submitting.value = true
  submitError.value = ''
  fileError.value = ''
  try {
    const composedBrief = composePromptWithFiles(brief.value, attachedFiles.value)
    const numbers: Record<string, number> = {}
    for (const [step, n] of Object.entries(pullRequests.value)) if (n) numbers[step] = n
    const signalPayload: SignalRunInputs | undefined = signalSteps.value.length
      ? {
          signalGroups: Object.keys(signalGroups.value).length ? signalGroups.value : undefined,
          signalAllowWrites: signalAllowWrites.value,
        }
      : undefined
    const base = [
      props.id,
      { brief: composedBrief },
      workspace.value,
      {
        ...(githubAccount.value ? { account: githubAccount.value } : {}),
        repo: needsRepo.value ? githubRepo.value : undefined,
        pullRequests: numbers,
      },
      { project: jiraProject.value, issues: jiraIssues.value },
      signalPayload,
    ] as const
    // Only chosen profiles are sent: none keeps every provider's default sign-in.
    const chosenProfiles = Object.keys(profiles.value).length ? profiles.value : undefined
    const chosenModelId = hasAgentSteps.value ? (effectiveModelId.value ?? undefined) : undefined
    const runOptions: {
      supervise?: boolean
      modelId?: string
      chatId?: string
      supervisionConfigRevision?: number
      supervision?: SupervisionConfig
    } = {}
    if (!supervise.value || !canToggleSupervise.value) {
      if (!supervise.value) runOptions.supervise = false
    } else if (customizePolicy.value && !policyReadOnly.value) {
      const check = validateSupervisionConfigLocally(
        customPolicyConfig.value,
        runSteps.value.map((s) => s.id),
      )
      if (!check.valid) {
        policyValidationErrors.value = check.errors
        submitError.value = 'Fix the supervision policy errors before starting this run.'
        return
      }
      policyValidationErrors.value = []
      runOptions.supervise = true
      runOptions.supervision = customPolicyConfig.value
    } else if (useInheritedPolicy.value && inheritedPolicy.value) {
      runOptions.chatId = inheritedPolicy.value.chatId
      runOptions.supervise = true
      runOptions.supervisionConfigRevision = inheritedPolicy.value.revision
    }
    if (chosenModelId) runOptions.modelId = chosenModelId
    const hasRunOptions = Object.keys(runOptions).length > 0

    const { id } = hasRunOptions
      ? await api.startRun(...base, chosenProfiles, runOptions)
      : await api.startRun(...base, ...(chosenProfiles ? [chosenProfiles] : []))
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
      <RuntimeAccessBanner class="banner-row" />

      <PermissionNotice
        v-if="startBlockedByRole"
        :role="role"
        title="Read-only access"
        message="Your current role allows you to inspect workflows and runs, but cannot start new workflow runs."
        required-role-hint="An Operator, Supervisor, or Administrator can start supervised runs."
        variant="warning"
        class="banner-row"
        data-testid="new-run-permission-notice"
      />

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
            :github-account="githubAccount"
            :disabled="submitting"
          />
        </div>
        <RunAccounts
          v-model:account="githubAccount"
          v-model:profiles="profiles"
          :steps="runStepsOf(workflow)"
          :disabled="submitting"
          class="field"
        />
        <div v-if="hasAgentSteps" class="field model-field">
          <ModelSelector
            id="new-run-model-select"
            :workflow-steps="runSteps"
            :disabled="submitting"
          />
        </div>
        <div v-if="hasAgentSteps && canToggleSupervise" class="field supervise-field">
          <div class="supervise-head-row">
            <label class="supervise-checkbox" for="new-run-supervise">
              <input id="new-run-supervise" v-model="supervise" type="checkbox" :disabled="submitting || startBlockedByRole" data-testid="supervise" />
              <span>Supervise this run</span>
            </label>
            <button
              v-if="supervise"
              type="button"
              class="customize-policy-btn"
              :aria-expanded="customizePolicy"
              :disabled="submitting"
              data-testid="new-run-customize-policy"
              @click="customizePolicy = !customizePolicy"
            >
              {{
                customizePolicy
                  ? 'Hide policy editor'
                  : policyReadOnly
                    ? 'View supervision policy'
                    : 'Configure supervision policy'
              }}
            </button>
          </div>
          <p class="supervise-hint" data-testid="supervise-hint">
            <template v-if="supervise">
              When an agent step fails or warns, {{ workflow.supervisor?.provider || 'Claude' }} reads its reply and
              retries it with an instruction, accepts it, or stops and asks you. It never bypasses branch protections or
              reviews. Untick to handle failures yourself.
            </template>
            <template v-else>Failed and warning steps wait for you.</template>
          </p>

          <p v-if="inheritedPolicyLoading" aria-busy="true" class="supervise-hint" data-testid="new-run-policy-loading">
            Loading inherited chat supervision policy…
          </p>
          <p v-else-if="inheritedPolicyError" role="alert" class="field-error" data-testid="new-run-policy-error">
            Could not load chat supervision policy: {{ inheritedPolicyError }}
          </p>
          <div
            v-else-if="supervise && inheritedPolicy"
            class="inherited-policy-box"
            data-testid="new-run-inherited-policy"
          >
            <label class="supervise-checkbox">
              <input v-model="useInheritedPolicy" type="checkbox" :disabled="submitting || customizePolicy" data-testid="new-run-use-inherited" />
              <span>
                Use chat policy (revision {{ inheritedPolicy.revision }})
              </span>
            </label>
            <p v-if="inheritedPolicy.config.instructions" class="supervise-hint">
              Instructions: {{ inheritedPolicy.config.instructions }}
            </p>
            <p class="supervise-hint">
              Retries: {{ inheritedPolicy.config.retryPolicy.maxRetries }} ·
              Rules: {{ inheritedPolicy.config.rules.length }}
            </p>
          </div>

          <SupervisionConfigPanel
            v-if="supervise && customizePolicy"
            v-model="customPolicyConfig"
            :workflow-id="workflow.id"
            :step-ids="runSteps.map((s) => s.id)"
            :disabled="submitting"
            :read-only="policyReadOnly"
            :server-errors="policyValidationErrors"
            :show-workflow-note="false"
            class="new-run-policy-panel"
          />
        </div>
        <div v-if="runStepsOf(workflow).some((step) => step.action === 'read_pull_request')" class="field">
          <PullRequestFields v-model="pullRequests" :steps="runStepsOf(workflow)" :repo="githubRepo" :disabled="submitting" />
        </div>
        <GitHubWriteNotice :steps="runStepsOf(workflow)" :repo="githubRepo" />
        <JiraFields
          v-model:project="jiraProject"
          v-model:issues="jiraIssues"
          :steps="runSteps"
          :disabled="submitting"
          class="field"
        />
        <SignalFields
          v-if="signalSteps.length"
          v-model:groups="signalGroups"
          v-model:allow-writes="signalAllowWrites"
          :steps="runSteps"
          :disabled="submitting"
          class="field"
        />
        <div
          :class="['field', 'brief-field', { dragging }]"
          @dragover="onDragOver"
          @dragleave="onDragLeave"
          @drop="onDrop"
        >
          <input
            ref="fileInput"
            type="file"
            class="file-input-hidden"
            :accept="PROMPT_FILE_ACCEPT"
            multiple
            data-testid="new-run-file-input"
            @change="onFileChange"
          />
          <div class="field-head">
            <label for="new-run-brief">Brief</label>
            <div class="field-head-right">
              <button
                type="button"
                class="attach-btn"
                title="Attach a text, Markdown, or code file as the prompt"
                :disabled="submitting"
                data-testid="new-run-attach-file"
                @click="openFilePicker"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48" />
                </svg>
                <span>Attach file</span>
              </button>
              <span class="field-hint">Passed as <code v-pre>{{ input.brief }}</code></span>
            </div>
          </div>

          <div v-if="attachedFiles.length" class="attached-list" data-testid="new-run-attachments">
            <div
              v-for="file in attachedFiles"
              :key="file.id"
              class="attached-chip"
              data-testid="new-run-attached-file"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
              </svg>
              <span class="attached-name">{{ file.name }}</span>
              <span class="attached-size">{{ formatFileSize(file.size) }}</span>
              <button
                type="button"
                class="attached-action"
                title="Load file text into the editor so you can modify it"
                data-testid="new-run-insert-file"
                @click="insertIntoBrief(file)"
              >
                Edit in brief
              </button>
              <button
                type="button"
                class="attached-remove"
                :aria-label="`Remove ${file.name}`"
                title="Remove file"
                data-testid="new-run-remove-file"
                @click="removeFile(file.id)"
              >
                ×
              </button>
            </div>
          </div>

          <textarea
            id="new-run-brief"
            ref="briefEl"
            v-model="brief"
            name="brief"
            class="brief-textarea"
            data-testid="new-run-brief"
            rows="8"
            :required="attachedFiles.length === 0"
            :placeholder="attachedFiles.length ? 'Optional extra instructions (your attached file will be sent as the prompt)…' : 'Describe the goal, context, or content for this workflow run — or drop/attach a file…'"
            :aria-invalid="submitError || fileError ? true : undefined"
            @keydown="onKeydown"
          ></textarea>
          <p v-if="fileError" role="alert" class="field-error" data-testid="new-run-file-error">{{ fileError }}</p>
          <p v-if="submitError" role="alert" class="field-error" data-testid="new-run-error">{{ submitError }}</p>
        </div>

        <footer class="form-footer">
          <span class="shortcut-hint">Tip: Press ⌘/Ctrl + Enter to start · Drop a file to attach as prompt</span>
          <div class="form-actions">
            <RouterLink to="/workflows" class="btn-secondary">Cancel</RouterLink>
            <button
              type="submit"
              class="btn-primary"
              data-testid="new-run-submit"
              :aria-busy="submitting"
              :disabled="!canStart"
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
.banner-row {
  margin-bottom: 1rem;
}
.model-field {
  border-bottom: 1px solid color-mix(in srgb, var(--app-border) 60%, transparent);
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
.file-input-hidden {
  display: none;
}
.brief-field {
  transition: background-color 0.15s ease;
}
.brief-field.dragging {
  background: color-mix(in srgb, var(--app-accent) 6%, var(--app-card-bg));
}
.brief-field.dragging .brief-textarea {
  border-style: dashed;
  border-color: var(--app-accent);
}
.field-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
}
.field-head-right {
  display: flex;
  align-items: center;
  gap: 0.65rem;
}
.field-head label {
  margin: 0;
  font-size: 0.875rem;
  font-weight: 600;
  color: var(--app-text);
}
.attach-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  width: auto;
  margin: 0;
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}
.attach-btn:hover:not(:disabled) {
  background: var(--app-surface);
  border-color: color-mix(in srgb, var(--app-accent) 50%, var(--app-border));
}
.attach-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.attach-btn svg {
  width: 0.85rem;
  height: 0.85rem;
  flex: none;
}
.attached-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
  margin-bottom: 0.6rem;
}
.attached-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  max-width: 100%;
  padding: 0.25rem 0.45rem 0.25rem 0.55rem;
  border: 1px solid color-mix(in srgb, var(--app-accent) 35%, var(--app-border));
  border-radius: 0.5rem;
  background: color-mix(in srgb, var(--app-accent) 10%, var(--app-surface));
  font-size: 0.8rem;
  color: var(--app-text);
}
.attached-chip svg {
  width: 0.9rem;
  height: 0.9rem;
  flex: none;
  color: var(--app-accent);
}
.attached-name {
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 16rem;
}
.attached-size {
  color: var(--app-muted);
  font-size: 0.72rem;
  flex: none;
}
.attached-action {
  width: auto;
  margin: 0 0 0 0.15rem;
  padding: 0.12rem 0.42rem;
  border: 1px solid var(--app-border);
  border-radius: 0.35rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.72rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.attached-action:hover {
  background: var(--app-surface);
}
.attached-remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.2rem;
  height: 1.2rem;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.95rem;
  line-height: 1;
  cursor: pointer;
  box-shadow: none;
}
.attached-remove:hover {
  background: var(--app-surface-hover);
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
.supervise-field {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.supervise-head-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}
.customize-policy-btn {
  width: auto;
  margin: 0;
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.78rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.customize-policy-btn:hover:not(:disabled) {
  background: var(--app-surface);
}
.inherited-policy-box {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  margin-top: 0.25rem;
  padding: 0.6rem 0.75rem;
  border: 1px solid var(--app-border);
  border-radius: 0.55rem;
  background: var(--app-surface);
}
.new-run-policy-panel {
  margin-top: 0.35rem;
}
.supervise-checkbox {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.86rem;
  font-weight: 500;
  color: var(--app-text);
  cursor: pointer;
}
.supervise-checkbox input[type='checkbox'] {
  margin: 0;
  width: 1rem;
  height: 1rem;
  flex: none;
}
.supervise-hint {
  margin: 0;
  font-size: 0.76rem;
  color: var(--app-muted);
}
</style>
