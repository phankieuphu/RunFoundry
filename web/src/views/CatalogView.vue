<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorMessage, GITHUB, JIRA, SIGNAL, type EditableStep, type OnWarning, type RunState, type Supervisor, type RunSummary, type Workflow, type WorkflowDraft } from '@/api/client'
import {
  groupOf,
  insertAfterGroup,
  insertParallel,
  moveStepToTarget,
  removeStep as removeGraphStep,
  type DropTarget,
} from '@/lib/parallel'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import ProviderIcon from '@/components/ProviderIcon.vue'
import { pickProvider, settings } from '@/stores/settings'
import WorkflowEditor, { type DraftStep } from '@/components/WorkflowEditor.vue'

const router = useRouter()

const workflows = ref<Workflow[]>([])
const runs = ref<RunSummary[]>([])
const loading = ref(true)
const error = ref('')
const actionError = ref('')
const actingRunId = ref('')

const selectedWorkflowId = ref('')
const statusFilter = ref<'all' | RunState>('all')
const searchQuery = ref('')
const autoRefresh = ref<'10' | '30' | 'off'>('30')

const pickerOpen = ref(false)
const workflowMenuId = ref('')
const adding = ref(false)
const editId = ref('')
const draftId = ref('')
const draftSteps = ref<DraftStep[]>([])
const draftRetries = ref(0)
// Workflow-level settings the editor has no fields for; kept so saving does not drop them.
const draftOnWarning = ref<OnWarning | undefined>()
const draftSupervisor = ref<Supervisor | undefined>()
const liveAgent = ref(false)
const providers = ref<string[]>([])
const editReady = ref(false)
let nextStepKey = 0

const editYaml = computed(() => {
  const lines = ['version: 1', `id: ${JSON.stringify(draftId.value.trim())}`]
  if (draftRetries.value > 0) lines.push(`retries: ${draftRetries.value}`)
  if (draftOnWarning.value) lines.push(`on_warning: ${JSON.stringify(draftOnWarning.value)}`)
  const supervisor = draftSupervisor.value
  if (supervisor) {
    const fields = [
      supervisor.provider && `provider: ${JSON.stringify(supervisor.provider)}`,
      supervisor.profile && `profile: ${JSON.stringify(supervisor.profile)}`,
      supervisor.model && `model: ${JSON.stringify(supervisor.model)}`,
      supervisor.effort && `effort: ${JSON.stringify(supervisor.effort)}`,
      supervisor.maxInterventions && `max_interventions: ${supervisor.maxInterventions}`,
    ].filter(Boolean)
    lines.push(fields.length ? 'supervisor:' : 'supervisor: {}', ...fields.map((field) => `  ${field}`))
  }
  lines.push('steps:')
  for (const step of draftSteps.value) {
    lines.push(`  - id: ${JSON.stringify(step.id.trim())}`)
    if (step.uses !== undefined) {
      // A Run workflow step has no provider, prompt or timeout of its own.
      lines.push(`    uses: ${JSON.stringify(step.uses)}`)
      if (step.brief?.trim()) lines.push('    with:', `      brief: ${JSON.stringify(step.brief)}`)
    } else if (step.provider === GITHUB) {
      lines.push(`    provider: ${JSON.stringify(step.provider)}`)
      lines.push(`    action: ${JSON.stringify(step.action ?? '')}`)
      if (step.repo?.trim()) lines.push(`    repo: ${JSON.stringify(step.repo.trim())}`)
      if (step.action === 'read_pull_request') {
        if (step.number) lines.push(`    number: ${step.number}`)
      } else if (step.action === 'close_issue' || step.action === 'close_pull_request') {
        lines.push(`    number: ${step.number ?? 0}`)
        if (step.action === 'close_issue' && step.reason) lines.push(`    reason: ${JSON.stringify(step.reason)}`)
      } else {
        lines.push(`    title: ${JSON.stringify(step.title ?? '')}`)
        if (step.body?.trim()) lines.push(`    body: ${JSON.stringify(step.body)}`)
        if (step.labels?.length) lines.push(`    labels: ${JSON.stringify(step.labels)}`)
        if (step.action === 'create_pull_request') {
          lines.push(`    head: ${JSON.stringify(step.head?.trim() ?? '')}`)
          if (step.base?.trim()) lines.push(`    base: ${JSON.stringify(step.base.trim())}`)
          if (step.draft) lines.push('    draft: true')
        }
      }
    } else if (step.provider === JIRA) {
      lines.push(`    provider: ${JSON.stringify(step.provider)}`)
      lines.push(`    action: ${JSON.stringify(step.action ?? '')}`)
      if (step.action === 'create_issue') {
        if (step.project?.trim()) lines.push(`    project: ${JSON.stringify(step.project.trim())}`)
        if (step.issueType?.trim()) lines.push(`    issue_type: ${JSON.stringify(step.issueType.trim())}`)
        lines.push(`    title: ${JSON.stringify(step.title ?? '')}`)
        if (step.labels?.length) lines.push(`    labels: ${JSON.stringify(step.labels)}`)
      } else if (step.issue?.trim()) {
        lines.push(`    issue: ${JSON.stringify(step.issue.trim())}`)
      }
      if (step.action !== 'read_issue' && step.body?.trim()) lines.push(`    body: ${JSON.stringify(step.body)}`)
    } else if (step.provider === SIGNAL) {
      lines.push(`    provider: ${JSON.stringify(step.provider)}`)
      lines.push(`    action: ${JSON.stringify(step.action || 'send')}`)
      // Group IDs are opaque base64; write them exactly as given.
      if (step.groupId) lines.push(`    group_id: ${JSON.stringify(step.groupId)}`)
      if (step.recipient?.trim()) lines.push(`    recipient: ${JSON.stringify(step.recipient.trim())}`)
      lines.push(`    message: ${JSON.stringify(step.message ?? '')}`)
      const attachments = (step.attachments ?? []).map((name) => name.trim()).filter(Boolean)
      if (attachments.length) lines.push(`    attachments: ${JSON.stringify(attachments)}`)
    } else {
      lines.push(`    provider: ${JSON.stringify(step.provider)}`, `    prompt: ${JSON.stringify(step.prompt)}`)
      if (step.responseStructure?.trim()) {
        lines.push(`    response_structure: ${JSON.stringify(step.responseStructure)}`)
      }
      if (step.model?.trim()) lines.push(`    model: ${JSON.stringify(step.model.trim())}`)
      if (step.effort) lines.push(`    effort: ${JSON.stringify(step.effort)}`)
      if (step.skills?.length) lines.push(`    skills: ${JSON.stringify(step.skills)}`)
      if (step.scripts?.length) lines.push(`    scripts: ${JSON.stringify(step.scripts)}`)
      if (step.check?.trim()) lines.push(`    check: ${JSON.stringify(step.check.trim())}`)
      if (step.profile?.trim()) lines.push(`    profile: ${JSON.stringify(step.profile.trim())}`)
      if (step.onWarning) lines.push(`    on_warning: ${JSON.stringify(step.onWarning)}`)
    }
    if ((step.provider === GITHUB || (step.provider !== JIRA && step.provider !== SIGNAL && step.uses === undefined)) && step.githubAccount?.trim()) {
      lines.push(`    github_account: ${JSON.stringify(step.githubAccount.trim())}`)
    }
    if (typeof step.retries === 'number' && Number.isInteger(step.retries)) lines.push(`    retries: ${step.retries}`)
    if (step.uses === undefined && step.timeout?.trim()) lines.push(`    timeout: ${JSON.stringify(step.timeout.trim())}`)
    // Steps without needs follow the step before them, as in older workflows.
    if (step.needs) {
      const ids = step.needs.map((key) => idByKey.value.get(key)).filter((id) => id !== undefined)
      lines.push(`    needs: ${JSON.stringify(ids)}`)
    }
  }
  return lines.join('\n') + '\n'
})

// Step IDs by editor key, for writing needs.
const idByKey = computed(() => new Map(draftSteps.value.map((step) => [step.key, step.id.trim()])))

// Converts API steps, whose needs hold IDs, to editor steps, whose needs hold keys.
function toDraftSteps(steps: EditableStep[]): DraftStep[] {
  const drafts = steps.map(({ needs: _needs, sequential: _sequential, ...step }) => ({ ...step, key: nextStepKey++ }) as DraftStep)
  const keyById = new Map(drafts.map((step) => [step.id, step.key]))
  steps.forEach((step, index) => {
    if (!step.sequential) {
      drafts[index]!.needs = step.needs.map((id) => keyById.get(id)).filter((key) => key !== undefined)
    }
  })
  return drafts
}

function newStep(provider?: string): DraftStep {
  const defaultProvider = providers.value.length ? pickProvider(settings.workflowProvider, providers.value) : ''
  return { key: nextStepKey++, id: '', provider: provider ?? defaultProvider, prompt: '', timeout: '' }
}

function appendStep(kind?: 'workflow') {
  const step = newStep()
  if (kind === 'workflow') {
    step.provider = ''
    step.uses = ''
  }
  // In a workflow with explicit needs, a new last step follows the one before it.
  const last = draftSteps.value[draftSteps.value.length - 1]
  if (last && draftSteps.value.some((s) => s.needs)) step.needs = [last.key]
  draftSteps.value.push(step)
}

// A parallel agent defaults to a provider its siblings do not use yet.
function addParallelStep(index: number) {
  const used = new Set(groupOf(draftSteps.value, index).map((i) => draftSteps.value[i]!.provider))
  insertParallel(draftSteps.value, index, newStep(providers.value.find((p) => !used.has(p))))
}

function addStepAfterGroup(index: number) {
  insertAfterGroup(draftSteps.value, index, newStep())
}

function moveStep(index: number, destination: number) {
  const step = draftSteps.value[index]
  if (!step || destination < 0 || destination >= draftSteps.value.length) return
  draftSteps.value.splice(index, 1)
  draftSteps.value.splice(destination, 0, step)
}

function dropStep(from: number, target: DropTarget) {
  moveStepToTarget(draftSteps.value, from, target)
}

function removeStep(index: number) {
  if (draftSteps.value.length <= 1) return
  removeGraphStep(draftSteps.value, index)
}

function cancelEdit() {
  if (editSaving.value) return
  editId.value = ''
  adding.value = false
  editError.value = ''
}
const editError = ref('')
const editLoading = ref(false)
const editSaving = ref(false)
const openMenuRunId = ref('')
const deleteTargetId = ref('')
const deleting = ref(false)
const deleteError = ref('')
let refreshTimer: ReturnType<typeof setInterval> | undefined

const workflowMap = computed(() => {
  const map = new Map<string, Workflow>()
  for (const w of workflows.value) {
    map.set(w.id, w)
  }
  return map
})

const selectedWorkflow = computed(() =>
  selectedWorkflowId.value ? workflowMap.value.get(selectedWorkflowId.value) ?? null : null,
)

const runCountByWorkflow = computed(() => {
  const counts = new Map<string, number>()
  for (const run of runs.value) {
    counts.set(run.workflow, (counts.get(run.workflow) ?? 0) + 1)
  }
  return counts
})

const activeRunCount = computed(() => runs.value.filter((r) => r.state === 'running').length)

const filteredRuns = computed(() => {
  const query = searchQuery.value.trim().toLowerCase()
  return runs.value.filter((run) => {
    if (selectedWorkflowId.value && run.workflow !== selectedWorkflowId.value) return false
    if (statusFilter.value !== 'all' && run.state !== statusFilter.value) return false
    if (query) {
      const wf = workflowMap.value.get(run.workflow)
      const stepsText = wf ? wf.steps.map((s) => `${s.id} ${s.provider}`).join(' ') : ''
      const haystack = `${run.workflow} ${run.id} ${run.state} ${stepsText}`.toLowerCase()
      if (!haystack.includes(query)) return false
    }
    return true
  })
})

async function loadAll() {
  try {
    ;[workflows.value, runs.value] = await Promise.all([api.workflows(), api.runs()])
    error.value = ''
  } catch (e) {
    error.value = errorMessage(e)
  } finally {
    loading.value = false
  }
}

async function refreshRuns() {
  try {
    runs.value = await api.runs()
  } catch {
    // Keep existing list on background refresh failure.
  }
}

function setupAutoRefresh() {
  if (refreshTimer) {
    clearInterval(refreshTimer)
    refreshTimer = undefined
  }
  if (autoRefresh.value === 'off') return
  const ms = Number(autoRefresh.value) * 1000
  refreshTimer = setInterval(refreshRuns, ms)
}

watch(autoRefresh, setupAutoRefresh)

function onDocumentClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (pickerOpen.value && !target?.closest('.run-cta-wrap')) {
    pickerOpen.value = false
  }
  if (workflowMenuId.value && !target?.closest('.workflow-menu-wrap')) {
    workflowMenuId.value = ''
  }
  if (openMenuRunId.value && !target?.closest('.row-menu-wrap')) {
    openMenuRunId.value = ''
  }
}

function onKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    pickerOpen.value = false
    openMenuRunId.value = ''
    workflowMenuId.value = ''
  }
}

onMounted(() => {
  loadAll()
  setupAutoRefresh()
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKeyDown)
})

onBeforeUnmount(() => {
  if (refreshTimer) clearInterval(refreshTimer)
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKeyDown)
})

function selectWorkflow(id: string) {
  workflowMenuId.value = ''
  selectedWorkflowId.value = id
  pickerOpen.value = false
  openMenuRunId.value = ''
  if (!editSaving.value) {
    editId.value = ''
    adding.value = false
  }
}

function uniqueProviders(workflow: Workflow): string[] {
  return [...new Set(workflow.steps.map((s) => s.provider).filter(Boolean))]
}

async function addWorkflow() {
  workflowMenuId.value = ''
  pickerOpen.value = false
  editId.value = ''
  adding.value = true
  editError.value = ''
  draftId.value = ''
  draftSteps.value = []
  draftRetries.value = 0
  draftOnWarning.value = undefined
  draftSupervisor.value = undefined
  appendStep()
  editReady.value = false
  editLoading.value = true
  try {
    const info = await api.info()
    providers.value = info.providers
    liveAgent.value = info.live
    if (draftSteps.value[0] && !draftSteps.value[0].provider && providers.value[0]) {
      draftSteps.value[0].provider = pickProvider(settings.workflowProvider, providers.value)
    }
    editReady.value = true
  } catch (e) {
    editError.value = errorMessage(e)
  } finally {
    editLoading.value = false
  }
}

async function editWorkflow(id: string) {
  workflowMenuId.value = ''
  pickerOpen.value = false
  editId.value = id
  draftId.value = id
  editReady.value = false
  editError.value = ''
  editLoading.value = true
  try {
    const [definition, info] = await Promise.all([api.workflowDefinition(id), api.info()])
    draftSteps.value = toDraftSteps(definition.steps)
    draftRetries.value = definition.retries ?? 0
    draftOnWarning.value = definition.onWarning
    draftSupervisor.value = definition.supervisor
    providers.value = info.providers
    liveAgent.value = info.live
    editReady.value = true
  } catch (e) {
    editError.value = errorMessage(e)
  } finally {
    editLoading.value = false
  }
}

function applyWorkflowDraft(draft: WorkflowDraft) {
  if (adding.value) draftId.value = draft.id
  draftSteps.value = toDraftSteps(draft.steps)
  draftRetries.value = draft.retries ?? 0
  draftOnWarning.value = draft.onWarning
  draftSupervisor.value = draft.supervisor
  editError.value = ''
}

async function saveWorkflow() {
  if (editLoading.value || editSaving.value || !editReady.value) return
  editSaving.value = true
  editError.value = ''
  try {
    if (adding.value) {
      const created = await api.createWorkflow(editYaml.value)
      workflows.value = [...workflows.value, created].sort((a, b) => a.id.localeCompare(b.id))
      selectWorkflow(created.id)
      adding.value = false
    } else {
      const updated = await api.updateWorkflow(editId.value, editYaml.value)
      workflows.value = workflows.value.map((workflow) => workflow.id === updated.id ? updated : workflow)
    }
    editId.value = ''
  } catch (e) {
    editError.value = errorMessage(e)
  } finally {
    editSaving.value = false
  }
}

function askDeleteWorkflow(id: string) {
  workflowMenuId.value = ''
  pickerOpen.value = false
  deleteError.value = ''
  deleteTargetId.value = id
}

function cancelDeleteWorkflow() {
  if (deleting.value) return
  deleteTargetId.value = ''
}

async function confirmDeleteWorkflow() {
  const id = deleteTargetId.value
  if (!id || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.deleteWorkflow(id)
    workflows.value = workflows.value.filter((workflow) => workflow.id !== id)
    if (selectedWorkflowId.value === id) selectWorkflow('')
    deleteTargetId.value = ''
  } catch (e) {
    deleteError.value = errorMessage(e)
  } finally {
    deleting.value = false
  }
}

function goToNewRun(workflowId: string) {
  pickerOpen.value = false
  openMenuRunId.value = ''
  router.push({ name: 'new-run', params: { id: workflowId } })
}

function openRun(runId: string) {
  openMenuRunId.value = ''
  router.push({ name: 'run', params: { id: runId } })
}

function toggleRowMenu(runId: string) {
  openMenuRunId.value = openMenuRunId.value === runId ? '' : runId
}

async function runRowAction(runId: string, fn: (id: string) => Promise<void>) {
  openMenuRunId.value = ''
  actingRunId.value = runId
  actionError.value = ''
  try {
    await fn(runId)
    await refreshRuns()
  } catch (e) {
    actionError.value = errorMessage(e)
  } finally {
    actingRunId.value = ''
  }
}

function pipelineSummary(workflowId: string): string {
  const wf = workflowMap.value.get(workflowId)
  if (!wf || wf.steps.length === 0) return ''
  return wf.steps.map((s) => `${s.id} (${s.provider})`).join(' → ')
}

function shortId(id: string): string {
  return id.length > 12 ? id.slice(0, 12) : id
}

function formatDate(value: string): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  })
}

function formatRelative(value: string): string {
  const ms = Date.now() - new Date(value).getTime()
  if (Number.isNaN(ms) || ms < 0) return 'Just now'
  const sec = Math.floor(ms / 1000)
  if (sec < 45) return 'Just now'
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m ago`
  const hr = Math.floor(min / 60)
  if (hr < 24) return `${hr}h ago`
  const days = Math.floor(hr / 24)
  if (days === 1) return 'Yesterday'
  if (days < 30) return `${days}d ago`
  return formatDate(value)
}
</script>

<template>
  <Teleport defer to="#topbar-title">
    <div class="topbar-slot">
      <span class="topbar-heading">Workflows</span>
      <span v-if="selectedWorkflow && activeRunCount > 0" class="live-pill" data-testid="active-run-count">
        <span class="live-dot" aria-hidden="true"></span>
        {{ activeRunCount }} active
      </span>
    </div>
  </Teleport>

  <div class="workspace" data-testid="catalog-page">
    <!-- Left Workflows Sub-Sidebar (Desktop) -->
    <aside class="wf-rail" aria-label="Workflows navigation" data-testid="workflow-rail">
      <button
        type="button"
        :class="['rail-item', 'rail-all', { active: selectedWorkflowId === '' }]"
        data-testid="workflow-rail-all"
        @click="selectWorkflow('')"
      >
        <span class="rail-item-left">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <circle cx="12" cy="12" r="9" />
            <polygon points="10 8.5 16 12 10 15.5 10 8.5" fill="currentColor" stroke="none" />
          </svg>
          <span class="truncate">All workflows</span>
        </span>
        <span class="rail-count">{{ workflows.length }}</span>
      </button>

      <div class="rail-section">
        <div class="rail-heading">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
            <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
          </svg>
          <span>Workflows</span>
        </div>

        <p v-if="!loading && workflows.length === 0" class="rail-empty" data-testid="workflow-rail-empty">No YAML workflows</p>
        <nav v-else class="rail-list">
          <button
            v-for="wf in workflows"
            :key="wf.id"
            type="button"
            :class="['rail-item', { active: selectedWorkflowId === wf.id }]"
            :data-testid="`workflow-rail-item-${wf.id}`"
            :title="wf.id"
            @click="selectWorkflow(wf.id)"
          >
            <span class="rail-item-left">
              <svg class="wf-mini-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <circle cx="6" cy="6" r="2.5" />
                <circle cx="18" cy="18" r="2.5" />
                <path d="M6 8.5v5.5a4 4 0 0 0 4 4h5.5" />
              </svg>
              <span class="truncate">{{ wf.id }}</span>
            </span>
            <span v-if="runCountByWorkflow.get(wf.id)" class="rail-subcount">
              {{ runCountByWorkflow.get(wf.id) }}
            </span>
          </button>
        </nav>
      </div>
    </aside>

    <!-- Main Right Pane -->
    <div class="wf-main">
      <div class="wf-inner">
        <p v-if="loading" aria-busy="true" class="muted" data-testid="catalog-loading">Loading workflows…</p>
        <div v-else-if="error" role="alert" class="alert-box" data-testid="catalog-load-error">Could not load: {{ error }}</div>

        <!-- Focused Master-Detail Workflow Editor -->
        <WorkflowEditor
          v-else-if="adding || editId"
          :key="adding ? 'create' : 'edit-' + editId"
          v-model:draft-id="draftId"
          v-model:retries="draftRetries"
          :adding="adding"
          :edit-id="editId"
          :steps="draftSteps"
          :providers="providers"
          :workflows="workflows"
          :live-agent="liveAgent"
          :loading="editLoading"
          :ready="editReady"
          :saving="editSaving"
          :error="editError"
          :yaml="editYaml"
          @add-step="appendStep"
          @add-parallel="addParallelStep"
          @add-after-group="addStepAfterGroup"
          @move-step="moveStep"
          @drop-step="dropStep"
          @remove-step="removeStep"
          @apply-draft="applyWorkflowDraft"
          @save="saveWorkflow"
          @cancel="cancelEdit"
        />

        <template v-else>
          <!-- Mobile workflow picker -->
          <div class="mobile-wf-picker">
            <select
              data-testid="workflow-picker-mobile"
              :value="selectedWorkflowId"
              aria-label="Filter by workflow"
              @change="selectWorkflow(($event.target as HTMLSelectElement).value)"
            >
              <option value="">All workflows ({{ workflows.length }})</option>
              <option v-for="wf in workflows" :key="wf.id" :value="wf.id">
                {{ wf.id }}
              </option>
            </select>
          </div>

          <!-- Header row -->
          <header class="pane-head">
            <div class="pane-title-group">
              <div class="pane-title-row">
                <span class="pane-logo" aria-hidden="true">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
                    <rect x="3" y="3" width="7" height="7" rx="1.5" />
                    <rect x="14" y="14" width="7" height="7" rx="1.5" />
                    <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
                  </svg>
                </span>
                <h1 data-testid="catalog-title">{{ selectedWorkflow ? selectedWorkflow.id : 'All workflows' }}</h1>
                <span v-if="selectedWorkflow" class="version-badge">v{{ selectedWorkflow.version }}</span>
              </div>
              <p class="pane-subtitle" data-testid="catalog-subtitle">
                <template v-if="selectedWorkflow">
                  {{ selectedWorkflow.steps.length }} sequential step{{ selectedWorkflow.steps.length === 1 ? '' : 's' }}
                </template>
                <template v-else-if="workflows.length === 0">
                  Add a workflow to get started.
                </template>
                <template v-else>
                  {{ workflows.length }} workflow{{ workflows.length === 1 ? '' : 's' }} · select one to view runs or edit steps
                </template>
              </p>
            </div>

            <div class="workflow-commands">
              <button
                type="button"
                :class="selectedWorkflow ? 'secondary-cta' : 'primary-cta'"
                data-testid="workflow-add"
                @click="addWorkflow"
              >
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
                  <path d="M12 5v14" />
                  <path d="M5 12h14" />
                </svg>
                <span>Add workflow</span>
              </button>

              <div v-if="selectedWorkflow" class="run-cta-wrap">
                <button
                  type="button"
                  class="primary-cta"
                  :aria-expanded="pickerOpen"
                  data-testid="workflow-actions-toggle"
                  @click="pickerOpen = !pickerOpen"
                >
                  <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                    <path d="M8 5.14v14l11-7-11-7Z" />
                  </svg>
                  <span>New Run</span>
                  <svg
                    class="caret"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="m6 9 6 6 6-6" />
                  </svg>
                </button>

                <div v-if="pickerOpen" class="dropdown-menu picker-menu" data-testid="workflow-actions-menu">
                  <div class="dropdown-header">{{ selectedWorkflow.id }}</div>
                  <button type="button" class="dropdown-item" data-testid="workflow-actions-new-run" @click="goToNewRun(selectedWorkflow.id)">
                    <span class="menu-item-left">
                      <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M8 5.14v14l11-7-11-7Z" /></svg>
                      New Run
                    </span>
                  </button>
                  <button type="button" class="dropdown-item" data-testid="workflow-actions-edit" @click="editWorkflow(selectedWorkflow.id)">
                    <span class="menu-item-left">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <path d="M12 20h9" />
                        <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
                      </svg>
                      Edit workflow
                    </span>
                  </button>
                  <button
                    type="button"
                    class="dropdown-item danger dropdown-divider"
                    data-testid="workflow-actions-delete"
                    @click="askDeleteWorkflow(selectedWorkflow.id)"
                  >
                    <span class="menu-item-left">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <path d="M3 6h18" />
                        <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
                        <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
                      </svg>
                      Delete
                    </span>
                  </button>
                </div>
              </div>
            </div>
          </header>

          <!-- Selected Workflow Pipeline Banner -->
          <div v-if="selectedWorkflow" class="pipeline-banner" aria-label="Workflow steps" data-testid="workflow-pipeline">
            <div class="pipeline-steps">
              <template v-for="(step, idx) in selectedWorkflow.steps" :key="step.id">
                <span class="step-chip" :data-testid="`workflow-pipeline-step-${step.id}`">
                  <span class="step-num">{{ idx + 1 }}.</span>
                  <ProviderIcon :provider="step.provider" size="sm" />
                  <span class="step-name">{{ step.id }}</span>
                  <span class="step-provider">({{ step.provider }})</span>
                  <span v-if="step.timeout" class="step-timeout">· {{ step.timeout }}</span>
                </span>
                <span v-if="idx < selectedWorkflow.steps.length - 1" class="step-arrow" aria-hidden="true">→</span>
              </template>
            </div>
          </div>

          <!-- All Workflows Management List -->
          <ul v-if="!selectedWorkflow && workflows.length" class="workflow-list" aria-label="Manage workflows" data-testid="workflow-list">
            <li v-for="workflow in workflows" :key="workflow.id" class="workflow-row" :data-testid="`workflow-row-${workflow.id}`" @click="selectWorkflow(workflow.id)">
              <div class="wf-row-left">
                <span class="wf-row-logo" aria-hidden="true">
                  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                    <circle cx="6" cy="6" r="2.5" />
                    <circle cx="18" cy="18" r="2.5" />
                    <path d="M6 8.5v5.5a4 4 0 0 0 4 4h5.5" />
                  </svg>
                </span>
                <div class="wf-row-info">
                  <div class="wf-row-title-line">
                    <button type="button" class="workflow-name" data-testid="workflow-row-name" @click.stop="selectWorkflow(workflow.id)">
                      {{ workflow.id }}
                    </button>
                    <span class="version-badge">v{{ workflow.version }}</span>
                  </div>
                  <p class="wf-row-summary" data-testid="workflow-row-summary">{{ pipelineSummary(workflow.id) }}</p>
                </div>
              </div>

              <div class="wf-row-right" @click.stop>
                <div class="wf-provider-stack" aria-label="Providers used">
                  <ProviderIcon v-for="p in uniqueProviders(workflow)" :key="p" :provider="p" size="sm" />
                </div>

                <button
                  type="button"
                  class="row-quick-btn"
                  title="New run"
                  data-testid="workflow-row-run"
                  @click="goToNewRun(workflow.id)"
                >
                  <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M8 5.14v14l11-7-11-7Z" /></svg>
                  Run
                </button>

                <div class="workflow-menu-wrap">
                  <button
                    type="button"
                    class="dots-btn"
                    :aria-label="'Actions for ' + workflow.id"
                    :aria-expanded="workflowMenuId === workflow.id"
                    data-testid="workflow-row-menu-toggle"
                    @click="workflowMenuId = workflowMenuId === workflow.id ? '' : workflow.id"
                  >
                    <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                      <circle cx="5" cy="12" r="1.5" />
                      <circle cx="12" cy="12" r="1.5" />
                      <circle cx="19" cy="12" r="1.5" />
                    </svg>
                  </button>
                  <div v-if="workflowMenuId === workflow.id" class="dropdown-menu row-menu" data-testid="workflow-row-menu">
                    <button type="button" class="dropdown-item" data-testid="workflow-row-menu-new-run" @click="goToNewRun(workflow.id)">
                      <span class="menu-item-left">
                        <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M8 5.14v14l11-7-11-7Z" /></svg>
                        New Run
                      </span>
                    </button>
                    <button type="button" class="dropdown-item" data-testid="workflow-row-menu-edit" @click="editWorkflow(workflow.id)">
                      <span class="menu-item-left">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <path d="M12 20h9" />
                          <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
                        </svg>
                        Edit workflow
                      </span>
                    </button>
                    <button type="button" class="dropdown-item danger dropdown-divider" data-testid="workflow-row-menu-delete" @click="askDeleteWorkflow(workflow.id)">
                      <span class="menu-item-left">
                        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                          <path d="M3 6h18" />
                          <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
                          <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
                        </svg>
                        Delete
                      </span>
                    </button>
                  </div>
                </div>
              </div>
            </li>
          </ul>

          <template v-if="selectedWorkflow">
          <div v-if="actionError" role="alert" class="alert-box" data-testid="runs-action-error">{{ actionError }}</div>

          <!-- Search bar -->
          <div class="search-wrap">
            <input
              v-model="searchQuery"
              type="text"
              class="search-input"
              placeholder="Search runs by workflow, run ID, or status…"
              aria-label="Search workflow runs"
              data-testid="runs-search"
            />
            <button
              v-if="searchQuery"
              type="button"
              class="clear-btn"
              title="Clear search"
              aria-label="Clear search"
              data-testid="runs-search-clear"
              @click="searchQuery = ''"
            >
              ✕
            </button>
            <span class="search-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                <circle cx="11" cy="11" r="8" />
                <path d="m21 21-4.3-4.3" />
              </svg>
            </span>
          </div>

          <!-- Bordered Workflow Runs Box -->
          <section class="runs-box" aria-label="Workflow runs" data-testid="runs-box">
            <div class="runs-toolbar">
              <div class="toolbar-left">
                <span class="runs-count" data-testid="runs-count">
                  {{ filteredRuns.length }} workflow run{{ filteredRuns.length === 1 ? '' : 's' }}
                </span>

                <label class="toolbar-select-label">
                  <span>Auto-refresh:</span>
                  <select v-model="autoRefresh" class="toolbar-select" aria-label="Auto-refresh interval" data-testid="runs-auto-refresh">
                    <option value="10">10s</option>
                    <option value="30">30s</option>
                    <option value="off">Off</option>
                  </select>
                </label>
              </div>

              <div class="toolbar-right">
                <select
                  v-if="workflows.length > 1"
                  :value="selectedWorkflowId"
                  class="toolbar-select"
                  aria-label="Filter by workflow"
                  data-testid="runs-workflow-filter"
                  @change="selectWorkflow(($event.target as HTMLSelectElement).value)"
                >
                  <option value="">Workflow: All</option>
                  <option v-for="wf in workflows" :key="wf.id" :value="wf.id">Workflow: {{ wf.id }}</option>
                </select>

                <select v-model="statusFilter" class="toolbar-select" aria-label="Filter by status" data-testid="runs-status-filter">
                  <option value="all">Status: All</option>
                  <option value="running">Status: Running</option>
                  <option value="succeeded">Status: Succeeded</option>
                  <option value="failed">Status: Failed</option>
                  <option value="canceled">Status: Canceled</option>
                  <option value="interrupted">Status: Interrupted</option>
                  <option value="paused">Status: Paused</option>
                </select>
              </div>
            </div>

            <!-- Empty states -->
            <div v-if="workflows.length === 0" class="empty-state" data-testid="runs-no-workflows">
              <p class="empty-title">No workflows configured</p>
              <p class="empty-desc">
                Click "Add workflow" above to create one in the editor, or add a YAML file to <code>workflows/</code>.
              </p>
            </div>

            <div v-else-if="filteredRuns.length === 0" class="empty-state" data-testid="runs-empty">
              <p class="empty-title">
                {{ runs.length === 0 ? 'No runs yet' : 'No matching workflow runs' }}
              </p>
              <p class="empty-desc">
                {{
                  runs.length === 0
                    ? 'Click "New Run" above to start your first run.'
                    : 'Try adjusting your search query or status filter.'
                }}
              </p>
            </div>

            <!-- Run rows -->
            <div v-else class="runs-list" data-testid="runs-list">
              <div
                v-for="run in filteredRuns"
                :key="run.id"
                class="run-row"
                :data-testid="`run-row-${run.id}`"
                :data-state="run.state"
                @click="openRun(run.id)"
              >
                <div class="run-left">
                  <span :class="['status-icon', run.state]" :title="run.state" aria-hidden="true">
                    <!-- Succeeded -->
                    <svg v-if="run.state === 'succeeded'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M20 6 9 17l-5-5" />
                    </svg>
                    <!-- Failed -->
                    <svg v-else-if="run.state === 'failed'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
                      <path d="M18 6 6 18" />
                      <path d="m6 6 12 12" />
                    </svg>
                    <!-- Running -->
                    <svg v-else-if="run.state === 'running'" class="spin" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round">
                      <path d="M21 12a9 9 0 1 1-6.219-8.56" />
                    </svg>
                    <!-- Interrupted -->
                    <svg v-else-if="run.state === 'interrupted'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
                      <path d="M12 8v4" />
                      <path d="M12 16h.01" />
                    </svg>
                    <!-- Paused -->
                    <svg v-else-if="run.state === 'paused'" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round">
                      <path d="M9 6v12" />
                      <path d="M15 6v12" />
                    </svg>
                    <!-- Canceled -->
                    <svg v-else viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round">
                      <path d="M7 12h10" />
                    </svg>
                  </span>

                  <div class="run-info">
                    <div class="run-title-line">
                      <RouterLink
                        :to="{ name: 'run', params: { id: run.id } }"
                        class="run-title"
                        data-testid="run-row-link"
                        @click.stop
                      >
                        {{ run.workflow }}
                      </RouterLink>
                      <span class="run-id-tag">#{{ shortId(run.id) }}</span>
                    </div>
                    <div class="run-sub">
                      <span :class="['run-state-text', run.state]" data-testid="run-row-state">{{ run.state }}</span>
                      <template v-if="pipelineSummary(run.workflow)">
                        <span aria-hidden="true">·</span>
                        <span class="truncate">{{ pipelineSummary(run.workflow) }}</span>
                      </template>
                    </div>
                  </div>
                </div>

                <div class="run-middle">
                  <span :class="['wf-pill', selectedWorkflowId ? ['state-pill', run.state] : '']">
                    {{ selectedWorkflowId ? run.state : run.workflow }}
                  </span>
                </div>

                <div class="run-right">
                  <div class="run-times">
                    <span class="time-line" :title="new Date(run.created).toLocaleString()">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <rect x="3" y="4" width="18" height="18" rx="2" />
                        <path d="M16 2v4" />
                        <path d="M8 2v4" />
                        <path d="M3 10h18" />
                      </svg>
                      <time :datetime="run.created">{{ formatDate(run.created) }}</time>
                    </span>
                    <span class="time-line">
                      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <circle cx="12" cy="12" r="9" />
                        <path d="M12 7v5l3 2" />
                      </svg>
                      <span>{{ formatRelative(run.created) }}</span>
                    </span>
                  </div>

                  <span class="time-mobile">{{ formatRelative(run.created) }}</span>

                  <div class="row-menu-wrap" @click.stop>
                    <button
                      type="button"
                      class="dots-btn"
                      :disabled="actingRunId === run.id"
                      aria-label="Run actions"
                      data-testid="run-row-menu-toggle"
                      title="Run actions"
                      @click="toggleRowMenu(run.id)"
                    >
                      <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                        <circle cx="5" cy="12" r="1.5" />
                        <circle cx="12" cy="12" r="1.5" />
                        <circle cx="19" cy="12" r="1.5" />
                      </svg>
                    </button>

                    <div v-if="openMenuRunId === run.id" class="dropdown-menu row-menu" role="menu" data-testid="run-row-menu">
                      <button type="button" class="dropdown-item" role="menuitem" data-testid="run-row-menu-view" @click="openRun(run.id)">
                        View run
                      </button>
                      <button
                        v-if="workflowMap.has(run.workflow)"
                        type="button"
                        class="dropdown-item"
                        role="menuitem"
                        data-testid="run-row-menu-new-run"
                        @click="goToNewRun(run.workflow)"
                      >
                        New run
                      </button>
                      <button
                        v-if="run.state === 'failed' || run.state === 'interrupted'"
                        type="button"
                        class="dropdown-item"
                        role="menuitem"
                        data-testid="run-row-menu-retry"
                        @click="runRowAction(run.id, api.retryRun)"
                      >
                        {{ run.state === 'failed' ? 'Retry failed step' : 'Resume run' }}
                      </button>
                      <button
                        v-if="run.state === 'paused'"
                        type="button"
                        class="dropdown-item"
                        role="menuitem"
                        data-testid="run-row-menu-resume"
                        @click="runRowAction(run.id, api.resumeRun)"
                      >
                        Resume
                      </button>
                      <button
                        v-if="run.state === 'running'"
                        type="button"
                        class="dropdown-item danger"
                        role="menuitem"
                        data-testid="run-row-menu-cancel"
                        @click="runRowAction(run.id, api.cancelRun)"
                      >
                        Cancel run
                      </button>
                      <a
                        v-if="run.state === 'succeeded'"
                        :href="api.exportUrl(run.id)"
                        download
                        class="dropdown-item dropdown-divider"
                        role="menuitem"
                        data-testid="run-row-menu-export"
                        @click="openMenuRunId = ''"
                      >
                        Download Markdown
                      </a>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </section>
          </template>
        </template>
      </div>
    </div>
  </div>

  <ConfirmDialog
    :open="!!deleteTargetId"
    title="Delete workflow?"
    :message="`Delete &quot;${deleteTargetId}&quot;? Past runs are kept.`"
    confirm-label="Yes, delete"
    cancel-label="No"
    danger
    :busy="deleting"
    :error="deleteError"
    @confirm="confirmDeleteWorkflow"
    @cancel="cancelDeleteWorkflow"
  />
</template>

<style scoped>
.workflow-menu-wrap {
  position: relative;
}

.wf-mini-icon {
  width: 0.9rem;
  height: 0.9rem;
  flex: none;
  opacity: 0.7;
}

.pane-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: 0.55rem;
  background: rgba(217, 119, 87, 0.14);
  color: var(--app-accent);
  flex: none;
}
.pane-logo svg {
  width: 1.05rem;
  height: 1.05rem;
}

.secondary-cta {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.475rem 0.85rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.12s ease;
}
.secondary-cta:hover:not(:disabled) {
  background: var(--app-surface);
}
.secondary-cta svg {
  width: 0.875rem;
  height: 0.875rem;
  flex: none;
}

.workflow-list {
  list-style: none;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
}

.workflow-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.875rem 1rem;
  margin: 0;
  cursor: pointer;
  transition: background-color 0.12s ease;
}
.workflow-row:first-child {
  border-radius: 0.625rem 0.625rem 0 0;
}
.workflow-row:last-child {
  border-radius: 0 0 0.625rem 0.625rem;
}
.workflow-row:only-child {
  border-radius: 0.625rem;
}
.workflow-row + .workflow-row {
  border-top: 1px solid var(--app-border);
}
.workflow-row:hover {
  background: var(--app-surface);
}

.wf-row-left {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  min-width: 0;
  flex: 1;
}
.wf-row-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  color: var(--app-muted);
  flex: none;
}
.wf-row-logo svg {
  width: 1rem;
  height: 1rem;
}
.wf-row-info {
  min-width: 0;
  flex: 1;
}
.wf-row-title-line {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}
.workflow-name {
  background: transparent;
  border: 0;
  color: var(--app-text);
  padding: 0;
  margin: 0;
  width: auto;
  text-align: left;
  font-size: 0.9375rem;
  font-weight: 600;
  box-shadow: none;
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.workflow-name:hover {
  color: var(--app-info);
}
.wf-row-summary {
  margin: 0.15rem 0 0;
  font-size: 0.75rem;
  color: var(--app-muted);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.wf-row-right {
  display: flex;
  align-items: center;
  gap: 0.625rem;
  flex: none;
}
.wf-provider-stack {
  display: flex;
  align-items: center;
  gap: 0.25rem;
}
.row-quick-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  width: auto;
  margin: 0;
  padding: 0.3rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.45rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.row-quick-btn:hover {
  background: var(--app-surface-hover);
}
.row-quick-btn svg {
  width: 0.72rem;
  height: 0.72rem;
}

.menu-item-left {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}
.menu-item-left svg {
  width: 0.875rem;
  height: 0.875rem;
  flex: none;
  opacity: 0.85;
}

.workflow-commands {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

/* Topbar slot */
.topbar-slot {
  display: flex;
  align-items: center;
  gap: 0.625rem;
}
.topbar-heading {
  font-size: 0.9375rem;
  font-weight: 600;
  color: var(--app-text);
}
.live-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.15rem 0.55rem;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-info);
  background: var(--app-info-bg);
}
.live-dot {
  width: 0.4rem;
  height: 0.4rem;
  border-radius: 50%;
  background: currentColor;
  animation: pulse 1.8s ease-in-out infinite;
}

/* Split Workspace */
.workspace {
  display: flex;
  min-height: 100%;
  border-top: 1px solid var(--app-border);
}

/* Left Workflows Sub-Sidebar */
.wf-rail {
  flex: 0 0 14.5rem;
  display: flex;
  flex-direction: column;
  padding: 0.875rem 0.75rem;
  border-right: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
}
.rail-section {
  margin-top: 1rem;
  padding-top: 0.875rem;
  border-top: 1px solid var(--app-border);
}
.rail-heading {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0 0.625rem 0.5rem;
  font-size: 0.75rem;
  font-weight: 600;
  color: var(--app-muted);
}
.rail-heading svg {
  width: 0.9375rem;
  height: 0.9375rem;
  flex: none;
}
.rail-list {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}
.rail-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  width: 100%;
  margin: 0;
  padding: 0.45rem 0.625rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.875rem;
  font-weight: 400;
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: background-color 0.12s ease, color 0.12s ease;
}
.rail-item:hover {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.rail-item.active {
  background: var(--app-card-bg);
  border-color: var(--app-border);
  color: var(--app-text);
  font-weight: 500;
}
.rail-all {
  font-weight: 500;
}
.rail-item-left {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  min-width: 0;
}
.rail-item-left svg {
  width: 1rem;
  height: 1rem;
  flex: none;
}
.rail-count {
  padding: 0.05rem 0.45rem;
  border-radius: 999px;
  background: var(--app-surface);
  color: var(--app-muted);
  font-size: 0.75rem;
  font-variant-numeric: tabular-nums;
}
.rail-subcount {
  font-size: 0.75rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.rail-empty {
  margin: 0;
  padding: 0.375rem 0.625rem;
  font-size: 0.8125rem;
  color: var(--app-muted);
}

/* Main Content Pane */
.wf-main {
  flex: 1;
  min-width: 0;
}
.wf-inner {
  max-width: 62rem;
  margin: 0 auto;
  padding: 1.5rem 1.75rem 3rem;
  display: flex;
  flex-direction: column;
  gap: 1.125rem;
}

.mobile-wf-picker {
  display: none;
}
.mobile-wf-picker select {
  margin: 0;
  padding: 0.45rem 0.75rem;
  font-size: 0.875rem;
  border-radius: 0.5rem;
  background-color: var(--app-card-bg);
  border-color: var(--app-border);
}

/* Header */
.pane-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 1rem;
}
.pane-title-group {
  min-width: 0;
}
.pane-title-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}
.pane-title-row h1 {
  margin: 0;
  font-size: 1.375rem;
  font-weight: 600;
  letter-spacing: -0.015em;
  line-height: 1.25;
  color: var(--app-text);
}
.version-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.375rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
}
.pane-subtitle {
  margin: 0.25rem 0 0;
  font-size: 0.8125rem;
  color: var(--app-muted);
}

/* Primary Run CTA & Picker */
.run-cta-wrap {
  position: relative;
  flex: none;
}
.primary-cta {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  width: auto;
  margin: 0;
  padding: 0.475rem 0.875rem;
  border: 1px solid transparent;
  border-radius: 0.5rem;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
  transition: opacity 0.12s ease;
}
.primary-cta:hover:not(:disabled) {
  opacity: 0.9;
}
.primary-cta:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.primary-cta svg {
  width: 0.875rem;
  height: 0.875rem;
  flex: none;
}
.primary-cta .caret {
  margin-left: -0.1rem;
  opacity: 0.8;
}

/* Pipeline Steps Banner */
.pipeline-banner {
  padding: 0.75rem 1rem;
  border-radius: 0.625rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
}
.pipeline-steps {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.45rem;
}
.step-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.25rem 0.6rem;
  border-radius: 0.45rem;
  border: 1px solid var(--app-border);
  background: var(--app-bg);
  font-size: 0.75rem;
}
.step-num {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  color: var(--app-muted);
}
.step-name {
  font-weight: 500;
  color: var(--app-text);
}
.step-provider,
.step-timeout {
  color: var(--app-muted);
}
.step-arrow {
  color: var(--app-muted);
  font-size: 0.75rem;
}

/* Alert Box */
.alert-box {
  padding: 0.625rem 0.875rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}

/* Search Bar */
.search-wrap {
  position: relative;
  display: flex;
  align-items: center;
}
.search-input {
  width: 100%;
  height: 2.375rem;
  margin: 0;
  padding: 0 4rem 0 0.875rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
}
.search-input:focus {
  border-color: var(--app-info);
  box-shadow: none;
}
.search-input::-webkit-search-cancel-button {
  -webkit-appearance: none;
}
.clear-btn {
  position: absolute;
  right: 2.5rem;
  width: 1.5rem;
  height: 1.5rem;
  margin: 0;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  cursor: pointer;
  box-shadow: none;
}
.clear-btn:hover {
  color: var(--app-text);
}
.search-icon {
  position: absolute;
  right: 0;
  top: 0;
  bottom: 0;
  width: 2.375rem;
  display: flex;
  align-items: center;
  justify-content: center;
  border-left: 1px solid var(--app-border);
  color: var(--app-muted);
  pointer-events: none;
}
.search-icon svg {
  width: 1rem;
  height: 1rem;
}

/* Bordered Runs Box */
.runs-box {
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  margin: 0;
}
.runs-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.625rem 1rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
  border-radius: 0.625rem 0.625rem 0 0;
  font-size: 0.8125rem;
}
.toolbar-left,
.toolbar-right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.875rem;
}
.runs-count {
  font-weight: 600;
  color: var(--app-text);
  font-variant-numeric: tabular-nums;
}
.toolbar-select-label {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  margin: 0;
  color: var(--app-muted);
  font-size: 0.8125rem;
}
.toolbar-select {
  width: auto;
  height: auto;
  margin: 0;
  padding: 0.15rem 1.4rem 0.15rem 0.35rem;
  border: 0;
  border-radius: 0.375rem;
  background-color: transparent;
  background-position: right 0.2rem center;
  background-size: 0.8rem auto;
  color: var(--app-muted);
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.toolbar-select:hover,
.toolbar-select:focus {
  color: var(--app-text);
  box-shadow: none;
}

/* Empty State */
.empty-state {
  padding: 3rem 1.5rem;
  text-align: center;
}
.empty-title {
  margin: 0 0 0.35rem;
  font-size: 0.9375rem;
  font-weight: 600;
  color: var(--app-text);
}
.empty-desc {
  margin: 0;
  font-size: 0.8125rem;
  color: var(--app-muted);
}

/* Run Rows */
.runs-list {
  display: flex;
  flex-direction: column;
}
.run-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
  padding: 0.875rem 1rem;
  border-top: 1px solid var(--app-border);
  cursor: pointer;
  transition: background-color 0.12s ease;
}
.run-row:first-child {
  border-top: 0;
}
.run-row:last-child {
  border-radius: 0 0 0.625rem 0.625rem;
}
.run-row:hover {
  background: var(--app-surface);
}

.run-left {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
  min-width: 0;
  flex: 1;
}
.status-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  margin-top: 0.1rem;
  border-radius: 50%;
  flex: none;
  color: var(--app-muted);
  background: var(--app-surface);
}
.status-icon svg {
  width: 0.875rem;
  height: 0.875rem;
}
.status-icon.succeeded {
  color: var(--app-success);
  background: var(--app-success-bg);
}
.status-icon.failed {
  color: var(--app-danger);
  background: var(--app-danger-bg);
}
.status-icon.running {
  color: var(--app-info);
  background: var(--app-info-bg);
}
.status-icon.interrupted,
.status-icon.paused {
  color: var(--app-warning);
  background: var(--app-warning-bg);
}
.spin {
  animation: spin 1.6s linear infinite;
}

.run-info {
  min-width: 0;
  flex: 1;
}
.run-title-line {
  display: flex;
  align-items: baseline;
  gap: 0.5rem;
  min-width: 0;
}
.run-title {
  font-size: 0.9375rem;
  font-weight: 600;
  color: var(--app-text);
  text-decoration: none;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.run-title:hover {
  color: var(--app-info);
  text-decoration: none;
}
.run-id-tag {
  flex: none;
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  color: var(--app-muted);
}
.run-sub {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  margin-top: 0.15rem;
  font-size: 0.75rem;
  color: var(--app-muted);
  min-width: 0;
}
.run-state-text {
  text-transform: capitalize;
  font-weight: 500;
  flex: none;
}
.run-state-text.succeeded {
  color: var(--app-success);
}
.run-state-text.failed {
  color: var(--app-danger);
}
.run-state-text.running {
  color: var(--app-info);
}
.run-state-text.interrupted,
.run-state-text.paused {
  color: var(--app-warning);
}
.run-state-text.canceled {
  color: var(--app-muted);
}

.run-middle {
  flex: none;
}
.wf-pill {
  display: inline-block;
  padding: 0.15rem 0.55rem;
  border-radius: 0.375rem;
  background: var(--app-info-bg);
  color: var(--app-info);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  font-weight: 500;
}
.wf-pill.state-pill {
  text-transform: capitalize;
}
.wf-pill.state-pill.succeeded {
  background: var(--app-success-bg);
  color: var(--app-success);
}
.wf-pill.state-pill.failed {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.wf-pill.state-pill.running {
  background: var(--app-info-bg);
  color: var(--app-info);
}
.wf-pill.state-pill.interrupted,
.wf-pill.state-pill.paused {
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.wf-pill.state-pill.canceled {
  background: var(--app-surface);
  color: var(--app-muted);
}

.run-right {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  flex: none;
}
.run-times {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 0.15rem;
  min-width: 8.5rem;
  font-size: 0.75rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.time-line {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
}
.time-line svg {
  width: 0.85rem;
  height: 0.85rem;
  opacity: 0.75;
}
.time-mobile {
  display: none;
  font-size: 0.75rem;
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}

/* Overflow Menu */
.row-menu-wrap {
  position: relative;
}
.dots-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.875rem;
  height: 1.875rem;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.dots-btn:hover {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.dots-btn svg {
  width: 1rem;
  height: 1rem;
}

.dropdown-menu {
  position: absolute;
  right: 0;
  top: calc(100% + 0.35rem);
  z-index: 30;
  min-width: 11rem;
  padding: 0.3rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
}
.picker-menu {
  min-width: 14rem;
}
.dropdown-header {
  padding: 0.35rem 0.625rem 0.45rem;
  margin-bottom: 0.25rem;
  border-bottom: 1px solid var(--app-border);
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-muted);
}
.dropdown-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  width: 100%;
  margin: 0;
  padding: 0.4rem 0.625rem;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-text);
  font-size: 0.8125rem;
  text-align: left;
  text-decoration: none;
  cursor: pointer;
  box-shadow: none;
}
.dropdown-item:hover {
  background: var(--app-surface-hover);
  text-decoration: none;
}
.dropdown-item.danger {
  color: var(--app-danger);
}
.dropdown-divider {
  margin-top: 0.25rem;
  padding-top: 0.45rem;
  border-top: 1px solid var(--app-border);
  border-radius: 0 0 0.375rem 0.375rem;
}
.dropdown-meta {
  flex: none;
  font-size: 0.75rem;
  color: var(--app-muted);
}

.truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@keyframes spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@keyframes pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.4;
  }
}

/* Responsive */
@media (max-width: 860px) {
  .wf-rail {
    display: none;
  }
  .mobile-wf-picker {
    display: block;
  }
  .wf-inner {
    padding: 1.25rem 1rem 2.5rem;
  }
}

@media (max-width: 640px) {
  .run-middle,
  .run-times {
    display: none;
  }
  .time-mobile {
    display: inline;
  }
}
</style>
