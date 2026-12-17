<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  api,
  errorMessage,
  GITHUB,
  GITHUB_ACTIONS,
  closesOnGitHub,
  githubActionLabel,
  JIRA,
  JIRA_ACTIONS,
  jiraActionLabel,
  SIGNAL,
  SIGNAL_GROUP_INPUT,
  type SignalGroup,
  signalActionLabel,
  type EditableStep,
  type GitHubAction,
  type JiraAction,
  type GitHubAccount,
  type LibraryItem,
  type ProviderProfile,
  type Workflow,
  type WorkflowDraft,
} from '@/api/client'
import { refreshChats } from '@/stores/chats'
import ProviderIcon from './ProviderIcon.vue'
import { pickProvider, settings } from '@/stores/settings'
import {
  ancestors,
  canMove,
  extractStepRefs,
  groupOf,
  insertionIndex,
  listNames,
  parallelGroups,
  resolvedNeeds,
  validateDrop,
  type DropTarget,
  type DropValidation,
} from '@/lib/parallel'

export interface DraftStep extends Omit<EditableStep, 'needs' | 'sequential'> {
  key: number
  /** Keys of the steps this one waits for; undefined follows the step before it. */
  needs?: number[]
}

const props = defineProps<{
  adding: boolean
  editId: string
  draftId: string
  /** Automatic retries for steps that set none. */
  retries: number
  steps: DraftStep[]
  liveAgent: boolean
  providers: string[]
  /** Saved workflows a Run workflow step can run. */
  workflows: Workflow[]
  loading: boolean
  ready: boolean
  saving: boolean
  error: string
  yaml: string
}>()

const emit = defineEmits<{
  'update:draftId': [value: string]
  'update:retries': [value: number]
  /** Add a step at the end; 'workflow' adds a Run workflow step. */
  'add-step': [kind?: 'workflow']
  /** Add an agent that runs alongside the step at index. */
  'add-parallel': [index: number]
  /** Add a step that waits for every step in the group containing index. */
  'add-after-group': [index: number]
  'move-step': [from: number, to: number]
  /** Drag-and-drop a step into a sequential stage or parallel with another step. */
  'drop-step': [from: number, target: DropTarget]
  'remove-step': [index: number]
  'apply-draft': [draft: WorkflowDraft]
  save: []
  cancel: []
}>()

const draftOpen = ref(false)
const description = ref('')
const chatId = ref<string>()
const draftProvider = ref('')
const generating = ref(false)
const messages = ref<{ role: 'You' | 'AI', text: string }[]>([])
const composer = ref<HTMLTextAreaElement>()
const transcript = ref<HTMLElement>()
const draftError = ref('')

function toggleDraft() {
  draftOpen.value = !draftOpen.value
  if (draftOpen.value) nextTick(() => composer.value?.focus())
  if (!draftProvider.value) draftProvider.value = pickProvider(settings.workflowProvider, props.providers)
}

async function generateDraft() {
  if (generating.value || !description.value.trim() || !draftProvider.value) return
  draftError.value = ''
  const idea = description.value.trim()
  const previousYaml = props.yaml
  const hasContent = props.draftId.trim() || props.steps.some(step => step.prompt.trim())
  messages.value.push({ role: 'You', text: idea })
  description.value = ''
  generating.value = true
  try {
    const draft = await api.draftWorkflow(idea, draftProvider.value, hasContent ? previousYaml : undefined, chatId.value)
    chatId.value = draft.chatId
    void refreshChats()
    if (props.yaml !== previousYaml) throw new Error('The form changed while drafting. Send your message again to use the latest edits.')
    emit('apply-draft', draft)
    selectedIndex.value = 0
    advancedOpen.value = false
    dirty.value = true
    messages.value.push({ role: 'AI', text: `Updated ${props.adding ? draft.id : props.editId} with ${draft.steps.length} ${draft.steps.length === 1 ? 'step' : 'steps'}: ${draft.steps.map(step => step.id).join(', ')}.` })
  } catch (error) {
    draftError.value = errorMessage(error)
    description.value = idea
  } finally {
    generating.value = false
    await nextTick()
    if (transcript.value) transcript.value.scrollTop = transcript.value.scrollHeight
    composer.value?.focus()
  }
}

const selectedIndex = ref(0)
const advancedOpen = ref(false)
const yamlOpen = ref(false)
const dirty = ref(false)
const promptRef = ref<HTMLTextAreaElement | null>(null)
const bodyRef = ref<HTMLTextAreaElement | null>(null)
const messageRef = ref<HTMLTextAreaElement | null>(null)
const briefRef = ref<HTMLTextAreaElement | null>(null)
const stepIdRef = ref<HTMLInputElement | null>(null)

const currentStep = computed(() => props.steps[selectedIndex.value] ?? null)

function isGitHubStep(step: DraftStep) {
  return step.provider === GITHUB
}

function isJiraStep(step: DraftStep) {
  return step.provider === JIRA
}

function isSignalStep(step: DraftStep) {
  return step.provider === SIGNAL
}

/** GitHub, Jira and Signal steps run a tool action instead of an AI prompt. */
function isToolStep(step: DraftStep) {
  return isGitHubStep(step) || isJiraStep(step) || isSignalStep(step)
}

// Fields of GitHub, Jira and Signal steps, cleared when a step stops being one.
const TOOL_FIELDS = ['action', 'repo', 'number', 'title', 'body', 'labels', 'head', 'base', 'draft', 'reason', 'project', 'issue', 'issueType', 'groupId', 'recipient', 'message', 'attachments'] as const
const SIGNAL_ONLY = ['groupId', 'recipient', 'message', 'attachments'] as const
const GITHUB_ONLY = ['repo', 'number', 'head', 'base', 'draft', 'reason'] as const
const JIRA_ONLY = ['project', 'issue', 'issueType'] as const

/** A Run workflow step; uses is '' until a workflow is chosen. */
function isWorkflowStep(step: DraftStep) {
  return step.uses !== undefined
}

// Select value for a Run workflow step in "Runs with".
const WORKFLOW_SOURCE = '@workflow'

const workflowQuery = ref('')

// Workflows the current step can run: not the one being edited.
const runnableWorkflows = computed(() => {
  const query = workflowQuery.value.trim().toLowerCase()
  return props.workflows.filter(
    (workflow) => workflow.id !== props.draftId.trim() && workflow.id !== props.editId && (!query || workflow.id.toLowerCase().includes(query)),
  )
})

function chooseWorkflow(id: string) {
  const step = currentStep.value
  if (!step) return
  step.uses = id
  if (!step.id.trim()) step.id = id.replace(/[^A-Za-z0-9_-]/g, '_')
  dirty.value = true
}

// What runs the current step: an AI provider, or GitHub with an action.
const stepSource = computed({
  get: () => {
    const step = currentStep.value
    if (!step) return ''
    return isWorkflowStep(step) ? WORKFLOW_SOURCE : step.provider
  },
  set: (value: string) => {
    const step = currentStep.value
    if (!step) return
    if (value === WORKFLOW_SOURCE) {
      step.provider = ''
      step.uses ??= ''
      step.responseStructure = ''
      for (const field of TOOL_FIELDS) delete step[field]
      dirty.value = true
      return
    }
    delete step.uses
    delete step.brief
    const previous = step.provider
    step.provider = value
    if (value === SIGNAL) {
      if (previous !== value) {
        for (const field of TOOL_FIELDS) if (!(SIGNAL_ONLY as readonly string[]).includes(field)) delete step[field]
      }
      step.action = 'send'
      step.responseStructure = ''
    } else if (value === GITHUB || value === JIRA) {
      if (previous !== value) {
        // The tools' actions and fields differ; start the action over.
        for (const field of value === GITHUB ? JIRA_ONLY : GITHUB_ONLY) delete step[field]
        for (const field of SIGNAL_ONLY) delete step[field]
        delete step.action
      }
      step.action ||= value === GITHUB ? 'read_pull_request' : 'read_issue'
      if (step.action === 'read_pull_request' || step.action === 'read_issue') {
        for (const field of ['title', 'body', 'labels'] as const) delete step[field]
      }
      step.responseStructure = ''
    } else {
      for (const field of TOOL_FIELDS) delete step[field]
    }
    dirty.value = true
  },
})

const currentAction = computed(() => currentStep.value?.action as GitHubAction | undefined)
const currentJiraAction = computed(() => currentStep.value?.action as JiraAction | undefined)

const jiraHints: Record<JiraAction, string> = {
  read_issue: 'Reads the issue, with its details, description and newest comments.',
  create_issue: 'Creates an issue. A retry finds the issue it already created instead of creating another.',
  add_comment: 'Comments on the issue. A retry finds its earlier comment instead of commenting twice.',
}

function setJiraAction(value: string) {
  const step = currentStep.value
  if (!step) return
  step.action = value
  if (value === 'read_issue') for (const field of ['project', 'issueType', 'title', 'body', 'labels'] as const) delete step[field]
  if (value === 'create_issue') delete step.issue
  if (value === 'add_comment') for (const field of ['project', 'issueType', 'title', 'labels'] as const) delete step[field]
  dirty.value = true
}

// What each action does, for the hint under the action select.
const actionHints: Record<GitHubAction, string> = {
  read_pull_request: 'Reads the pull request, with its description, files, comments and diff.',
  create_issue: 'Opens an issue. A retry finds the issue it already opened instead of opening another.',
  create_pull_request: 'Opens a pull request from a branch that is already pushed. It never merges.',
  close_issue: 'Closes the issue. Closing one that is already closed succeeds, so a retry is safe.',
  close_pull_request: 'Closes the pull request without merging it. Its branch is kept.',
}

function setAction(value: string) {
  const step = currentStep.value
  if (!step) return
  step.action = value
  if (value !== 'close_issue') delete step.reason
  if (value === 'read_pull_request' || closesOnGitHub(value)) {
    for (const field of ['title', 'body', 'labels', 'head', 'base', 'draft'] as const) delete step[field]
  } else {
    delete step.number
    if (value === 'create_issue') for (const field of ['head', 'base', 'draft'] as const) delete step[field]
  }
  dirty.value = true
}

const labelsText = computed({
  get: () => (currentStep.value?.labels ?? []).join(', '),
  set: (value: string) => {
    const step = currentStep.value
    if (!step) return
    const labels = value.split(',').map((label) => label.trim()).filter(Boolean)
    if (labels.length) step.labels = labels
    else delete step.labels
    dirty.value = true
  },
})

function outputVariable(step: DraftStep) {
  return `{{ steps.${step.id.trim() || 'this_step'}.output }}`
}

function setCloseReason(value: string) {
  const step = currentStep.value
  if (!step) return
  // Completed is gh's default, so it is left out of the file.
  if (value === 'not planned') step.reason = value
  else delete step.reason
  dirty.value = true
}

function setPullRequestNumber(value: string) {
  const step = currentStep.value
  if (!step) return
  const n = Number.parseInt(value, 10)
  step.number = Number.isFinite(n) && n > 0 ? n : undefined
  dirty.value = true
}

// Outputs the selected step may use: steps it waits for, directly or not.
const previousSteps = computed(() => {
  const keys = ancestors(props.steps, selectedIndex.value)
  return props.steps
    .filter((s) => keys.has(s.key))
    .map((s) => s.id.trim())
    .filter((id) => id.length > 0)
})

// Steps that wait for the same steps are shown side by side.
const groups = computed(() => parallelGroups(props.steps, (_, i) => resolvedNeeds(props.steps, i)))
const currentGroup = computed(() => groupOf(props.steps, selectedIndex.value))

const startsAfter = computed(() => {
  const keys = resolvedNeeds(props.steps, selectedIndex.value)
  if (keys.length === 0) return 'Starts as soon as the run begins'
  const names = keys.map((key) => props.steps.find((s) => s.key === key)?.id.trim() || '(unnamed step)')
  return `Starts after ${listNames(names)} ${keys.length > 1 ? 'succeed' : 'succeeds'}`
})

watch(
  () => [props.adding, props.editId],
  () => {
    selectedIndex.value = 0
    advancedOpen.value = false
    yamlOpen.value = false
    dirty.value = false
  },
)

watch(
  () => props.steps.length,
  (len) => {
    if (len === 0) {
      selectedIndex.value = 0
    } else if (selectedIndex.value >= len) {
      selectedIndex.value = len - 1
    }
  },
)

function selectStep(index: number) {
  if (index < 0 || index >= props.steps.length) return
  selectedIndex.value = index
  advancedOpen.value = false
}

const addMenuOpen = ref(false)

function handleAddStep(kind?: 'workflow') {
  addMenuOpen.value = false
  emit('add-step', kind)
  dirty.value = true
  nextTick(() => {
    selectedIndex.value = Math.max(0, props.steps.length - 1)
    advancedOpen.value = false
    stepIdRef.value?.focus()
  })
}

function selectInserted(index: number) {
  dirty.value = true
  nextTick(() => {
    selectedIndex.value = index
    advancedOpen.value = false
    stepIdRef.value?.focus()
  })
}

function handleAddParallel(index = selectedIndex.value) {
  const at = insertionIndex(props.steps, index)
  emit('add-parallel', index)
  selectInserted(at)
}

function handleAddAfterGroup(index = selectedIndex.value) {
  const at = insertionIndex(props.steps, index)
  emit('add-after-group', index)
  selectInserted(at)
}

function handleMoveStep(delta: number) {
  const dest = selectedIndex.value + delta
  if (!canMove(props.steps, selectedIndex.value, dest)) return
  emit('move-step', selectedIndex.value, dest)
  selectedIndex.value = dest
  dirty.value = true
}

// --- Pointer drag-and-drop for reordering and parallel grouping ---
const railBodyRef = ref<HTMLElement | null>(null)
const draggingIndex = ref<number | null>(null)
const dropTarget = ref<DropTarget | null>(null)
const dropValidation = ref<DropValidation>({ valid: true, noOp: true })
const ghostPos = ref({ x: 0, y: 0 })

let pendingDrag: { index: number; startX: number; startY: number } | null = null
let holdTimer: ReturnType<typeof setTimeout> | undefined
let suppressNextClick = false

const draggedStep = computed(() =>
  draggingIndex.value !== null ? props.steps[draggingIndex.value] ?? null : null,
)

function stepRefs(step: DraftStep): string[] {
  const fields = [
    step.prompt,
    step.body,
    step.brief,
    step.title,
    step.repo,
    step.head,
    step.base,
  ]
  return extractStepRefs(fields.filter(Boolean).join('\n'))
}

function isStageDropActive(stage: number): boolean {
  return (
    draggingIndex.value !== null &&
    dropTarget.value?.kind === 'stage' &&
    dropTarget.value.stage === stage &&
    !dropValidation.value.noOp
  )
}

function isParallelDropActive(stepIndex: number): boolean {
  return (
    draggingIndex.value !== null &&
    dropTarget.value?.kind === 'parallel' &&
    dropTarget.value.stepIndex === stepIndex &&
    !dropValidation.value.noOp
  )
}

function computeDropTarget(clientX: number, clientY: number): DropTarget | null {
  const rail = railBodyRef.value
  if (!rail || draggingIndex.value === null) return null

  // 1. Check direct hover over a step card (middle zone = parallel, top/bottom = stage reorder)
  const nodeEls = rail.querySelectorAll<HTMLElement>('[data-step-index]')
  for (const el of nodeEls) {
    const rect = el.getBoundingClientRect()
    if (clientX >= rect.left - 8 && clientX <= rect.right + 8 && clientY >= rect.top && clientY <= rect.bottom) {
      const idx = Number(el.dataset.stepIndex)
      const stage = Number(el.dataset.stageIndex)
      if (Number.isNaN(idx) || Number.isNaN(stage)) continue
      const ratio = (clientY - rect.top) / Math.max(1, rect.height)
      if (ratio < 0.26) return { kind: 'stage', stage }
      if (ratio > 0.74) return { kind: 'stage', stage: stage + 1 }
      return { kind: 'parallel', stepIndex: idx }
    }
  }

  // 2. Otherwise snap to the nearest stage boundary
  const stageEls = Array.from(rail.querySelectorAll<HTMLElement>('[data-stage-index]'))
  if (stageEls.length === 0) return null
  for (let i = 0; i < stageEls.length; i++) {
    const rect = stageEls[i]!.getBoundingClientRect()
    const mid = rect.top + rect.height / 2
    if (clientY < mid) return { kind: 'stage', stage: i }
  }
  return { kind: 'stage', stage: stageEls.length }
}

function activateDrag(index: number, clientX: number, clientY: number) {
  draggingIndex.value = index
  ghostPos.value = { x: clientX, y: clientY }
  suppressNextClick = true
  const target = computeDropTarget(clientX, clientY)
  dropTarget.value = target
  dropValidation.value = target
    ? validateDrop(props.steps, index, target, stepRefs)
    : { valid: true, noOp: true }
}

function onDragPointerMove(event: PointerEvent) {
  if (pendingDrag && draggingIndex.value === null) {
    const dist = Math.hypot(event.clientX - pendingDrag.startX, event.clientY - pendingDrag.startY)
    if (dist >= 5) {
      clearTimeout(holdTimer)
      activateDrag(pendingDrag.index, event.clientX, event.clientY)
    }
    return
  }
  if (draggingIndex.value === null) return
  event.preventDefault()
  ghostPos.value = { x: event.clientX, y: event.clientY }
  const target = computeDropTarget(event.clientX, event.clientY)
  dropTarget.value = target
  dropValidation.value = target
    ? validateDrop(props.steps, draggingIndex.value, target, stepRefs)
    : { valid: true, noOp: true }
}

function finishDrag(commit: boolean) {
  clearTimeout(holdTimer)
  const from = draggingIndex.value
  const target = dropTarget.value
  const validation = dropValidation.value

  pendingDrag = null
  draggingIndex.value = null
  dropTarget.value = null
  dropValidation.value = { valid: true, noOp: true }
  window.removeEventListener('pointermove', onDragPointerMove)
  window.removeEventListener('pointerup', onDragPointerUp)
  window.removeEventListener('pointercancel', onDragPointerCancel)
  window.removeEventListener('keydown', onDragKeyDown)

  if (commit && from !== null && target && validation.valid && !validation.noOp) {
    const movedKey = props.steps[from]?.key
    emit('drop-step', from, target)
    dirty.value = true
    nextTick(() => {
      if (movedKey !== undefined) {
        const nextIdx = props.steps.findIndex((s) => s.key === movedKey)
        if (nextIdx !== -1) selectedIndex.value = nextIdx
      }
    })
  }
  if (suppressNextClick) {
    setTimeout(() => {
      suppressNextClick = false
    }, 0)
  }
}

function onDragPointerUp() {
  finishDrag(true)
}

function onDragPointerCancel() {
  finishDrag(false)
}

function onDragKeyDown(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault()
    finishDrag(false)
  }
}

function onStepPointerDown(index: number, event: PointerEvent) {
  if (event.button !== 0 || props.saving || props.steps.length <= 1) return
  pendingDrag = { index, startX: event.clientX, startY: event.clientY }
  clearTimeout(holdTimer)
  holdTimer = setTimeout(() => {
    if (pendingDrag && draggingIndex.value === null) {
      activateDrag(pendingDrag.index, pendingDrag.startX, pendingDrag.startY)
    }
  }, 160)
  window.addEventListener('pointermove', onDragPointerMove, { passive: false })
  window.addEventListener('pointerup', onDragPointerUp)
  window.addEventListener('pointercancel', onDragPointerCancel)
  window.addEventListener('keydown', onDragKeyDown)
}

function onStepClick(index: number) {
  if (suppressNextClick) return
  selectStep(index)
}

onBeforeUnmount(() => finishDrag(false))

function handleRemoveStep() {
  if (props.steps.length <= 1) return
  const idx = selectedIndex.value
  emit('remove-step', idx)
  if (selectedIndex.value >= props.steps.length - 1) {
    selectedIndex.value = Math.max(0, props.steps.length - 2)
  }
  dirty.value = true
}

/** Sets the current Signal step's attachments from one file name per line. */
function setAttachments(text: string) {
  const step = currentStep.value
  if (!step) return
  const names = text.split('\n').map((name) => name.trim()).filter(Boolean)
  step.attachments = names.length ? names : undefined
  dirty.value = true
}

function insertVariable(token: string, field: 'prompt' | 'body' | 'brief' | 'message' = 'prompt') {
  const step = currentStep.value
  if (!step) return
  const el = field === 'body' ? bodyRef.value : field === 'brief' ? briefRef.value : field === 'message' ? messageRef.value : promptRef.value
  const current = step[field] ?? ''
  const start = el?.selectionStart ?? current.length
  const end = el?.selectionEnd ?? current.length
  const before = current.slice(0, start)
  const after = current.slice(end)
  const sep = before.length > 0 && !before.endsWith('\n') && !before.endsWith(' ') ? '\n' : ''
  const inserted = `${sep}${token}`
  step[field] = before + inserted + after
  dirty.value = true
  nextTick(() => {
    if (!el) return
    const pos = start + inserted.length
    el.focus()
    el.setSelectionRange(pos, pos)
  })
}

/** Models offered for each provider; any model ID the CLI accepts can be typed. */
const MODEL_SUGGESTIONS: Record<string, string[]> = {
  claude: ['claude-opus-5-5', 'claude-sonnet-5-5', 'claude-haiku-5-5', 'opus', 'sonnet', 'haiku'],
  codex: ['gpt-6.2-sol'],
  antigravity: [
    'gemini-4-neon-low', 'gemini-4-neon-medium', 'gemini-4-neon-high', 'gemini-4-neon-xhigh',
    'gemini-4-carbon-low', 'gemini-4-carbon-medium', 'gemini-4-carbon-high',
    'gemini-4-hydrogen-low', 'gemini-4-hydrogen-medium', 'gemini-4-hydrogen-high', 'gemini-4-hydrogen-xhigh',
  ],
}
const EFFORTS = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']

// The user's skills and scripts, offered on agent steps.
const librarySkills = ref<LibraryItem[]>([])
const libraryScripts = ref<LibraryItem[]>([])
onMounted(async () => {
  try {
    ;[librarySkills.value, libraryScripts.value] = await Promise.all([api.library('skills'), api.library('scripts')])
  } catch {
    // The library is optional; the editor works without it.
  }
})

// Provider profiles and gh accounts, suggested on steps. Both are optional.
const profiles = ref<ProviderProfile[]>([])
const githubAccounts = ref<GitHubAccount[]>([])
onMounted(async () => {
  const [profileList, accountList] = await Promise.allSettled([api.profiles(), api.githubAccounts()])
  if (profileList.status === 'fulfilled') profiles.value = profileList.value
  if (accountList.status === 'fulfilled') githubAccounts.value = accountList.value
})

// Signal groups of the daemon's account, offered as a list on Signal steps.
// Fetched the first time a Signal step is shown; on failure the field falls
// back to typing a group ID.
const signalGroupList = ref<SignalGroup[] | null>(null)
const signalGroupsLoading = ref(false)
const signalGroupsError = ref('')
async function loadSignalGroups() {
  if (signalGroupsLoading.value) return
  signalGroupsLoading.value = true
  signalGroupsError.value = ''
  try {
    signalGroupList.value = await api.signalGroups()
  } catch (e) {
    signalGroupList.value = null
    signalGroupsError.value = errorMessage(e)
  } finally {
    signalGroupsLoading.value = false
  }
}
watch(
  () => Boolean(currentStep.value && isSignalStep(currentStep.value)),
  (signal) => {
    if (signal && signalGroupList.value === null && !signalGroupsError.value) void loadSignalGroups()
  },
  { immediate: true },
)
// A group ID the list does not have (a template or another account's group) stays selectable.
const signalGroupExtra = computed(() => {
  const id = currentStep.value?.groupId?.trim() ?? ''
  if (!id || signalGroupList.value?.some((group) => group.id === id)) return ''
  return id
})

function profileNames(provider: string): string[] {
  return profiles.value.filter((profile) => profile.provider === provider).map((profile) => profile.name)
}

// Names listed on a step but missing from the library, so they can be seen and removed.
function libraryChoices(items: LibraryItem[], chosen: string[] | undefined): LibraryItem[] {
  const missing = (chosen ?? [])
    .filter((name) => !items.some((item) => item.name === name))
    .map((name) => ({ name, description: 'Not in the library: remove it or create it', content: '' }))
  return [...items, ...missing]
}

function toggleLibrary(kind: 'skills' | 'scripts', name: string, on: boolean) {
  const step = currentStep.value
  if (!step) return
  const list = (step[kind] ?? []).filter((item) => item !== name)
  if (on) list.push(name)
  step[kind] = list.length ? list : undefined
  dirty.value = true
}

/** Parses a retries input: undefined when empty, otherwise an integer from 0 to 5. */
function clampRetries(value: string): number | undefined {
  if (value.trim() === '') return undefined
  const n = Math.trunc(Number(value))
  return Number.isFinite(n) ? Math.min(5, Math.max(0, n)) : undefined
}

function setStepRetries(value: string) {
  const step = currentStep.value
  if (!step) return
  step.retries = clampRetries(value)
  dirty.value = true
}

function setTimeoutPreset(preset: string) {
  const step = currentStep.value
  if (!step) return
  step.timeout = preset
  dirty.value = true
}

function onSubmit() {
  // Validate all steps so hidden steps don't silently fail HTML5 validation.
  if (!props.draftId.trim()) return
  const invalidIdx = props.steps.findIndex(
    (s) =>
      !s.id.trim() ||
      (isWorkflowStep(s) ? !s.uses : isGitHubStep(s)
        ? !s.action ||
          (s.action !== 'read_pull_request' && !s.title?.trim()) ||
          (s.action === 'create_pull_request' && !s.head?.trim())
        : isJiraStep(s)
          ? !s.action || (s.action === 'create_issue' && !s.title?.trim()) || (s.action === 'add_comment' && !s.body?.trim())
          : isSignalStep(s)
            ? !s.action || !s.message?.trim() || Boolean(s.groupId?.trim() && s.recipient?.trim())
            : !s.provider || !s.prompt.trim()),
  )
  if (invalidIdx !== -1 && invalidIdx !== selectedIndex.value) {
    selectedIndex.value = invalidIdx
    return
  }
  emit('save')
}
</script>

<template>
  <form class="editor-shell" data-testid="workflow-editor" @submit.prevent="onSubmit">
    <!-- Top Sticky Header -->
    <header class="editor-head">
      <div class="editor-head-left">
        <button
          type="button"
          class="back-btn"
          title="Back to workflows"
          aria-label="Back to workflows"
          data-testid="workflow-editor-back"
          :disabled="saving"
          @click="emit('cancel')"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="m15 18-6-6 6-6" />
          </svg>
        </button>

        <div class="editor-logo" aria-hidden="true">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
            <rect x="3" y="3" width="7" height="7" rx="1.5" />
            <rect x="14" y="14" width="7" height="7" rx="1.5" />
            <path d="M10 6.5h4a3 3 0 0 1 3 3V14" />
          </svg>
        </div>

        <div class="editor-title-block">
          <div class="editor-crumb-row">
            <span class="editor-crumb">{{ adding ? 'New workflow' : 'Edit workflow' }}</span>
            <span v-if="dirty" class="dirty-pill" data-testid="workflow-editor-dirty">
              <span class="dirty-dot" aria-hidden="true"></span>
              Unsaved changes
            </span>
          </div>
          <div class="editor-id-row">
            <input
              :value="draftId"
              type="text"
              class="id-input"
              :readonly="!adding"
              required
              pattern="[A-Za-z0-9_\-]+"
              placeholder="workflow-id"
              aria-label="Workflow ID"
              data-testid="workflow-editor-id"
              @input="emit('update:draftId', ($event.target as HTMLInputElement).value); dirty = true"
            />
            <span class="version-tag">v1</span>
            <label class="retries-field" title="How many times a failed step runs again automatically, for steps that set no retries of their own">
              <span>Retries</span>
              <input
                :value="retries"
                type="number"
                min="0"
                max="5"
                class="retries-input mono"
                aria-label="Workflow retries"
                data-testid="workflow-editor-retries"
                @input="emit('update:retries', clampRetries(($event.target as HTMLInputElement).value) ?? 0); dirty = true"
              />
            </label>
          </div>
        </div>
      </div>

      <div class="editor-head-actions">
        <button
          type="button"
          :class="['btn-secondary', 'btn-ai-chat', { active: draftOpen }]"
          :disabled="!ready || saving || !providers.length"
          :aria-expanded="draftOpen"
          aria-controls="workflow-chat"
          data-testid="workflow-editor-ai-chat-toggle"
          @click="toggleDraft"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 11.5a8.5 8.5 0 0 1-12.3 7.6L3 20.5l1.4-5.2A8.5 8.5 0 1 1 21 11.5Z" />
            <path d="M12 7.5l.9 2.3 2.3.9-2.3.9-.9 2.3-.9-2.3-2.3-.9 2.3-.9z" fill="currentColor" stroke="none" />
          </svg>
          <span>AI chat</span>
        </button>
        <button
          type="button"
          class="btn-secondary"
          :disabled="loading || saving"
          data-testid="workflow-editor-cancel"
          @click="emit('cancel')"
        >
          Cancel
        </button>
        <button
          type="submit"
          class="btn-primary"
          :disabled="loading || saving || generating || !ready"
          :aria-busy="saving"
          data-testid="workflow-editor-save"
        >
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M20 6 9 17l-5-5" />
          </svg>
          <span>{{ saving ? 'Saving…' : 'Save workflow' }}</span>
        </button>
      </div>
    </header>

    <div v-if="error" role="alert" class="editor-alert" data-testid="workflow-editor-error">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <circle cx="12" cy="12" r="10" />
        <path d="M12 8v4" />
        <path d="M12 16h.01" />
      </svg>
      <span>{{ error }}</span>
    </div>

    <section v-if="draftOpen" id="workflow-chat" class="draft-panel" aria-label="Workflow AI chat" data-testid="workflow-assistant">
      <div class="draft-header">
        <span class="draft-title">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 11.5a8.5 8.5 0 0 1-12.3 7.6L3 20.5l1.4-5.2A8.5 8.5 0 1 1 21 11.5Z" />
            <path d="M12 7.5l.9 2.3 2.3.9-2.3.9-.9 2.3-.9-2.3-2.3-.9 2.3-.9z" fill="currentColor" stroke="none" />
          </svg>
          <strong>Workflow assistant</strong>
          <span v-if="!liveAgent" class="draft-mode-pill">Demo</span>
        </span>
        <button type="button" class="draft-close" title="Close assistant" aria-label="Close assistant" @click="draftOpen = false">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
            <path d="M18 6 6 18M6 6l12 12" />
          </svg>
        </button>
      </div>
      <div class="draft-body">
        <div ref="transcript" class="chat-log" role="log" aria-label="Conversation" data-testid="workflow-assistant-log">
          <p v-if="!liveAgent" class="chat-intro">Demo mode creates a sample step and appends follow-up requests to its prompt.</p>
          <p v-else class="chat-intro">Describe your idea and I’ll fill the workflow form. You can ask for changes before saving.</p>
          <p v-for="(message, index) in messages" :key="index" :class="['chat-msg', { outgoing: message.role === 'You' }]" :data-testid="`workflow-assistant-message-${index}`">
            <strong class="chat-role">{{ message.role }}</strong>
            <span>{{ message.text }}</span>
          </p>
        </div>
        <textarea ref="composer" v-model="description" class="field-textarea" rows="2"
          maxlength="8000" :disabled="generating" aria-label="Message the workflow assistant" data-testid="workflow-assistant-input"
          placeholder="Describe a workflow or ask for a change…"
          @keydown.enter.exact="if (!$event.isComposing) { $event.preventDefault(); generateDraft() }"></textarea>
        <div class="draft-controls">
          <div class="draft-agent-picker">
            <label for="draft-provider">Agent</label>
            <ProviderIcon v-if="draftProvider" :provider="draftProvider" size="sm" />
            <select id="draft-provider" v-model="draftProvider" data-testid="workflow-assistant-provider" :disabled="generating">
              <option v-for="provider in providers" :key="provider" :value="provider">{{ provider }}</option>
            </select>
          </div>
          <button type="button" class="btn-primary" :aria-busy="generating"
            :disabled="generating || saving || !description.trim() || !draftProvider" data-testid="workflow-assistant-send" @click="generateDraft">
            {{ generating ? 'Filling workflow…' : 'Send' }}
          </button>
        </div>
        <p v-if="draftError" role="alert" class="editor-alert" data-testid="workflow-assistant-error">{{ draftError }}</p>
      </div>
    </section>

    <p v-if="loading" aria-busy="true" class="muted" data-testid="workflow-editor-loading">Loading workflow…</p>

    <!-- Master-Detail Pipeline Workbench -->
    <div v-else-if="ready" class="workbench" data-testid="workflow-editor-workbench">
      <!-- Left Rail: Pipeline Steps -->
      <aside class="steps-rail" aria-label="Pipeline steps" data-testid="workflow-steps-rail">
        <div class="panel-bar">
          <span class="panel-bar-title">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <circle cx="6" cy="6" r="3" />
              <circle cx="18" cy="18" r="3" />
              <path d="M6 9v6a3 3 0 0 0 3 3h6" />
            </svg>
            Pipeline steps
          </span>
          <span class="panel-bar-meta" data-testid="workflow-steps-count">{{ steps.length }} step{{ steps.length === 1 ? '' : 's' }}</span>
        </div>

        <div ref="railBodyRef" :class="['rail-body', { 'is-dragging-rail': draggingIndex !== null }]">
          <!-- Run Input Brief Anchor -->
          <div class="brief-anchor">
            <span class="anchor-icon" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
                <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z" />
                <polyline points="14 2 14 8 20 8" />
              </svg>
            </span>
            <span class="truncate">Run input <code>brief</code></span>
          </div>

          <div class="connector" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M12 5v14" />
              <path d="m19 12-7 7-7-7" />
            </svg>
          </div>

          <!-- Step Nodes: a parallel group shows its agents side by side -->
          <div
            v-for="(group, stage) in groups"
            :key="steps[group[0]!]!.key"
            class="step-node-wrap"
            :data-stage-index="stage"
          >
            <!-- Insertion line before this stage -->
            <div
              v-if="isStageDropActive(stage)"
              :class="['drop-line', { blocked: !dropValidation.valid }]"
              :data-testid="`workflow-drop-stage-${stage}`"
            >
              <span v-if="!dropValidation.valid && dropValidation.reason" class="drop-reason">
                {{ dropValidation.reason }}
              </span>
            </div>

            <div
              :class="{ 'parallel-lane': group.length > 1 }"
              :data-testid="group.length > 1 ? `workflow-parallel-group-${stage}` : undefined"
            >
            <span v-if="group.length > 1" class="parallel-tag">Parallel · {{ group.length }}</span>
            <div :class="{ 'parallel-nodes': group.length > 1 }">
            <template v-for="idx in group" :key="steps[idx]!.key">
            <template v-for="step in [steps[idx]!]" :key="step.key">
            <button
              type="button"
              :class="[
                'step-node',
                {
                  active: idx === selectedIndex,
                  draggable: steps.length > 1 && !saving,
                  'is-dragging': draggingIndex === idx,
                  'drop-parallel': isParallelDropActive(idx) && dropValidation.valid,
                  'drop-blocked': isParallelDropActive(idx) && !dropValidation.valid,
                },
              ]"
              :data-step-index="idx"
              :data-stage-index="stage"
              :data-testid="`workflow-step-node-${idx}`"
              :title="isParallelDropActive(idx) && !dropValidation.valid ? dropValidation.reason : undefined"
              @pointerdown="onStepPointerDown(idx, $event)"
              @click="onStepClick(idx)"
            >
              <span v-if="steps.length > 1 && !saving" class="drag-grip" aria-hidden="true">
                <svg viewBox="0 0 16 16" fill="currentColor">
                  <circle cx="5.5" cy="3.5" r="1.2" />
                  <circle cx="10.5" cy="3.5" r="1.2" />
                  <circle cx="5.5" cy="8" r="1.2" />
                  <circle cx="10.5" cy="8" r="1.2" />
                  <circle cx="5.5" cy="12.5" r="1.2" />
                  <circle cx="10.5" cy="12.5" r="1.2" />
                </svg>
              </span>
              <span :class="['node-num', { active: idx === selectedIndex }]">{{ idx + 1 }}</span>
              <div class="node-info">
                <div class="node-id">{{ step.id.trim() || '(unnamed step)' }}</div>
                <div class="node-meta">
                  <template v-if="isWorkflowStep(step)">
                    <ProviderIcon provider="workflow" size="sm" />
                    <span class="mono">runs {{ step.uses || '(choose a workflow)' }}</span>
                  </template>
                  <template v-else-if="isGitHubStep(step)">
                    <ProviderIcon provider="github" size="sm" />
                    <span class="mono">github · {{ githubActionLabel(step) }}</span>
                  </template>
                  <template v-else-if="isJiraStep(step)">
                    <ProviderIcon provider="jira" size="sm" />
                    <span class="mono">jira · {{ jiraActionLabel(step) }}</span>
                  </template>
                  <template v-else-if="isSignalStep(step)">
                    <ProviderIcon provider="signal" size="sm" />
                    <span class="mono">signal · {{ signalActionLabel(step) }}</span>
                  </template>
                  <template v-else>
                    <ProviderIcon v-if="step.provider" :provider="step.provider" size="sm" />
                    <span class="mono">{{ step.provider || 'no provider' }}</span>
                  </template>
                  <span v-if="step.timeout?.trim()">· {{ step.timeout.trim() }}</span>
                  <span v-if="step.responseStructure?.trim()">· JSON</span>
                </div>
              </div>
              <span
                v-if="isParallelDropActive(idx) && dropValidation.valid"
                class="drop-badge"
                data-testid="workflow-drop-parallel-badge"
              >
                Run in parallel
              </span>
              <span
                v-else-if="isParallelDropActive(idx) && !dropValidation.valid && dropValidation.reason"
                class="drop-badge blocked"
                data-testid="workflow-drop-blocked-badge"
              >
                {{ dropValidation.reason }}
              </span>
              <span
                v-else-if="step.timeout?.trim() || step.responseStructure?.trim()"
                class="adv-dot"
                title="Has advanced options"
              ></span>
            </button>
            </template>
            </template>
            </div>
            <button
              v-if="group.length > 1"
              type="button"
              class="group-add-btn"
              :disabled="saving || steps.length >= 100"
              :data-testid="`workflow-step-add-after-group-${stage}`"
              @click="handleAddAfterGroup(group[0]!)"
            >
              + Step after group
            </button>
            </div>

            <div v-if="stage < groups.length - 1" class="connector" aria-hidden="true">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M12 5v14" />
                <path d="m19 12-7 7-7-7" />
              </svg>
            </div>
          </div>

          <!-- Insertion line after the last stage -->
          <div
            v-if="isStageDropActive(groups.length)"
            :class="['drop-line', { blocked: !dropValidation.valid }]"
            :data-testid="`workflow-drop-stage-${groups.length}`"
          >
            <span v-if="!dropValidation.valid && dropValidation.reason" class="drop-reason">
              {{ dropValidation.reason }}
            </span>
          </div>

          <Teleport to="body">
            <div
              v-if="draggedStep && draggingIndex !== null"
              :class="['drag-ghost', { blocked: !dropValidation.valid }]"
              :style="{ left: `${ghostPos.x + 14}px`, top: `${ghostPos.y + 14}px` }"
              aria-hidden="true"
            >
              <span class="node-num active">{{ draggingIndex + 1 }}</span>
              <span class="ghost-id">{{ draggedStep.id.trim() || '(unnamed step)' }}</span>
              <span v-if="!dropValidation.valid && dropValidation.reason" class="ghost-reason">
                · {{ dropValidation.reason }}
              </span>
            </div>
          </Teleport>

          <div class="add-step-wrap">
            <button
              type="button"
              class="add-step-btn"
              :disabled="saving || steps.length >= 100"
              :aria-expanded="addMenuOpen"
              data-testid="workflow-step-add"
              @click="addMenuOpen = !addMenuOpen"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true">
                <path d="M12 5v14" />
                <path d="M5 12h14" />
              </svg>
              Add step
            </button>
            <div v-if="addMenuOpen" class="add-step-menu" role="menu" data-testid="workflow-step-add-menu">
              <button type="button" role="menuitem" data-testid="workflow-step-add-agent" @click="handleAddStep()">
                <strong>Agent, GitHub or Jira step</strong>
                <span>A prompt for an AI provider, or a GitHub or Jira action</span>
              </button>
              <button type="button" role="menuitem" data-testid="workflow-step-add-workflow" @click="handleAddStep('workflow')">
                <strong>Run workflow</strong>
                <span>Run a saved workflow and use its result</span>
              </button>
            </div>
          </div>
        </div>
      </aside>

      <!-- Right Pane: Focused Single-Step Editor -->
      <section v-if="currentStep" class="step-pane" data-testid="workflow-step-pane">
        <div class="panel-bar">
          <div class="step-pane-title">
            <span class="step-badge">Step {{ selectedIndex + 1 }}</span>
            <ProviderIcon v-if="isWorkflowStep(currentStep)" provider="workflow" size="sm" />
            <ProviderIcon v-else-if="isGitHubStep(currentStep)" provider="github" size="sm" />
            <ProviderIcon v-else-if="isJiraStep(currentStep)" provider="jira" size="sm" />
            <ProviderIcon v-else-if="isSignalStep(currentStep)" provider="signal" size="sm" />
            <ProviderIcon v-else-if="currentStep.provider" :provider="currentStep.provider" size="sm" />
            <strong class="truncate">{{ currentStep.id.trim() || 'Untitled step' }}</strong>
          </div>

          <div class="step-controls">
            <button
              type="button"
              class="text-ctl"
              title="Add an agent that runs at the same time as this step"
              data-testid="workflow-step-add-parallel"
              :disabled="saving || steps.length >= 100"
              @click="handleAddParallel()"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
                <path d="M7 4v16M13 4v16M17 12h6M20 9v6" />
              </svg>
              Add parallel agent
            </button>
            <button
              v-if="currentGroup.length > 1"
              type="button"
              class="text-ctl"
              title="Add a step that waits for every agent in this group"
              data-testid="workflow-step-add-after-group"
              :disabled="saving || steps.length >= 100"
              @click="handleAddAfterGroup()"
            >
              Add step after group
            </button>
            <span class="ctl-sep" aria-hidden="true"></span>
            <button
              type="button"
              class="icon-ctl"
              title="Move step up"
              aria-label="Move step up"
              data-testid="workflow-step-move-up"
              :disabled="saving || !canMove(steps, selectedIndex, selectedIndex - 1)"
              @click="handleMoveStep(-1)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m18 15-6-6-6 6" />
              </svg>
            </button>
            <button
              type="button"
              class="icon-ctl"
              title="Move step down"
              aria-label="Move step down"
              data-testid="workflow-step-move-down"
              :disabled="saving || !canMove(steps, selectedIndex, selectedIndex + 1)"
              @click="handleMoveStep(1)"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="m6 9 6 6 6-6" />
              </svg>
            </button>
            <span class="ctl-sep" aria-hidden="true"></span>
            <button
              type="button"
              class="icon-ctl danger"
              title="Remove step"
              aria-label="Remove step"
              data-testid="workflow-step-remove"
              :disabled="saving || steps.length <= 1"
              @click="handleRemoveStep"
            >
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M3 6h18" />
                <path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6" />
                <path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2" />
              </svg>
            </button>
          </div>
        </div>

        <fieldset class="step-body" :disabled="saving">
          <p class="starts-after" data-testid="workflow-step-starts-after">
            {{ startsAfter }}<template v-if="currentGroup.length > 1">, alongside {{ currentGroup.length - 1 }} other {{ currentGroup.length > 2 ? 'agents' : 'agent' }}</template>.
          </p>
          <!-- Row 1: Step ID & Provider -->
          <div class="two-col">
            <div class="field">
              <label for="wf-step-id">Step ID</label>
              <input
                id="wf-step-id"
                data-testid="workflow-step-id"
                ref="stepIdRef"
                v-model="currentStep.id"
                type="text"
                class="field-input mono"
                required
                pattern="[A-Za-z0-9_\-]+"
                placeholder="e.g. outline"
                @input="dirty = true"
              />
            </div>

            <div class="field">
              <label for="wf-step-provider">Runs with</label>
              <div class="provider-select-wrap">
                <ProviderIcon
                  :provider="isWorkflowStep(currentStep) ? 'workflow' : currentStep.provider || 'generic'"
                  size="sm"
                />
                <select
                  id="wf-step-provider"
                  data-testid="workflow-step-provider"
                  v-model="stepSource"
                  class="field-select"
                  required
                >
                  <option disabled value="">Select a provider</option>
                  <optgroup label="AI providers">
                    <option
                      v-if="currentStep.provider && currentStep.provider !== GITHUB && currentStep.provider !== JIRA && currentStep.provider !== SIGNAL && !providers.includes(currentStep.provider)"
                      :value="currentStep.provider"
                    >
                      {{ currentStep.provider }}
                    </option>
                    <option v-for="provider in providers" :key="provider" :value="provider">
                      {{ provider }}
                    </option>
                  </optgroup>
                  <optgroup label="Tools">
                    <option :value="GITHUB">github</option>
                    <option :value="JIRA">jira</option>
                    <option :value="SIGNAL">signal</option>
                    <option :value="WORKFLOW_SOURCE">workflow</option>
                  </optgroup>
                </select>
              </div>
            </div>
          </div>

          <!-- Row 2 for Run workflow steps: which workflow, and its brief -->
          <template v-if="isWorkflowStep(currentStep)">
            <div class="field">
              <label for="wf-step-uses-search">Workflow</label>
              <input
                id="wf-step-uses-search"
                v-model="workflowQuery"
                type="search"
                class="field-input"
                placeholder="Search saved workflows"
                data-testid="workflow-step-uses-search"
              />
              <ul class="workflow-choices" data-testid="workflow-step-uses-list">
                <li v-for="workflow in runnableWorkflows" :key="workflow.id">
                  <button
                    type="button"
                    :class="['workflow-choice', { active: currentStep.uses === workflow.id }]"
                    :aria-pressed="currentStep.uses === workflow.id"
                    :data-testid="`workflow-step-uses-${workflow.id}`"
                    @click="chooseWorkflow(workflow.id)"
                  >
                    <span class="choice-head">
                      <strong>{{ workflow.id }}</strong>
                      <span class="opt">{{ workflow.steps.length }} step{{ workflow.steps.length === 1 ? '' : 's' }} · input: brief</span>
                    </span>
                    <span class="choice-steps">
                      <span v-for="child in workflow.steps" :key="child.id" class="choice-step">
                        <ProviderIcon :provider="child.uses ? 'workflow' : child.provider" size="sm" />
                        {{ child.id }}
                      </span>
                    </span>
                  </button>
                </li>
                <li v-if="!runnableWorkflows.length" class="opt">No saved workflows match.</li>
              </ul>
            </div>
            <div class="field">
              <div class="prompt-head">
                <label for="wf-step-brief">Brief for {{ currentStep.uses || 'the workflow' }} <span class="opt">(optional)</span></label>
                <div class="var-chips">
                  <span class="var-label">Insert:</span>
                  <button type="button" class="var-chip" @click="insertVariable('{{ input.brief }}', 'brief')">+ brief</button>
                  <button
                    v-for="prevId in previousSteps"
                    :key="prevId"
                    type="button"
                    class="var-chip"
                    :data-testid="`workflow-step-brief-insert-${prevId}`"
                    @click="insertVariable(`{{ steps.${prevId}.output }}`, 'brief')"
                  >
                    + {{ prevId }}.output
                  </button>
                </div>
              </div>
              <textarea
                id="wf-step-brief"
                ref="briefRef"
                v-model="currentStep.brief"
                rows="3"
                class="field-textarea"
                data-testid="workflow-step-brief"
                placeholder="Empty passes this workflow's own brief"
                @input="dirty = true"
              ></textarea>
              <p class="github-step-hint">
                Its steps run inside this run, with the same folder, GitHub repository and Jira project. Later steps get their combined result as
                <code>{{ outputVariable(currentStep) }}</code>.
              </p>
            </div>
          </template>

          <!-- Row 2 for GitHub steps: the action and its fields -->
          <template v-else-if="isGitHubStep(currentStep)">
            <div class="two-col">
              <div class="field">
                <label for="wf-step-action">Action</label>
                <select
                  id="wf-step-action"
                  data-testid="workflow-step-action"
                  :value="currentStep.action ?? ''"
                  class="field-select no-icon"
                  required
                  @change="setAction(($event.target as HTMLSelectElement).value)"
                >
                  <option disabled value="">Select an action</option>
                  <option v-for="action in GITHUB_ACTIONS" :key="action.id" :value="action.id">{{ action.label }}</option>
                </select>
              </div>
              <div class="field">
                <label for="wf-step-repo">Repository <span class="opt">(optional)</span></label>
                <input
                  id="wf-step-repo"
                  data-testid="workflow-step-repo"
                  v-model.trim="currentStep.repo"
                  type="text"
                  class="field-input mono"
                  pattern="[A-Za-z0-9\-]+/[A-Za-z0-9_.\-]+"
                  placeholder="Chosen at start"
                  @input="dirty = true"
                />
              </div>
            </div>
            <p v-if="currentAction" class="github-step-hint" data-testid="workflow-step-github-hint">
              {{ actionHints[currentAction] }} Uses the GitHub CLI (gh). Later steps get the result as
              <code>{{ outputVariable(currentStep) }}</code>.
            </p>

            <div v-if="currentAction === 'read_pull_request'" class="field">
              <label for="wf-step-number">Pull request number <span class="opt">(optional)</span></label>
              <input
                id="wf-step-number"
                data-testid="workflow-step-number"
                :value="currentStep.number ?? ''"
                type="number"
                min="1"
                step="1"
                class="field-input mono"
                placeholder="Ask at start"
                @input="setPullRequestNumber(($event.target as HTMLInputElement).value)"
              />
            </div>

            <div v-else-if="closesOnGitHub(currentAction)" class="two-col">
              <div class="field">
                <label for="wf-step-close-number">{{ currentAction === 'close_issue' ? 'Issue' : 'Pull request' }} number</label>
                <input
                  id="wf-step-close-number"
                  data-testid="workflow-step-close-number"
                  :value="currentStep.number ?? ''"
                  type="number"
                  min="1"
                  step="1"
                  class="field-input mono"
                  required
                  placeholder="e.g. 42"
                  @input="setPullRequestNumber(($event.target as HTMLInputElement).value)"
                />
              </div>
              <div v-if="currentAction === 'close_issue'" class="field">
                <label for="wf-step-reason">Reason</label>
                <select
                  id="wf-step-reason"
                  data-testid="workflow-step-reason"
                  class="field-input"
                  :value="currentStep.reason ?? 'completed'"
                  @change="setCloseReason(($event.target as HTMLSelectElement).value)"
                >
                  <option value="completed">Completed</option>
                  <option value="not planned">Not planned</option>
                </select>
              </div>
            </div>

            <template v-else-if="currentAction">
              <div class="field">
                <label for="wf-step-title">Title</label>
                <input
                  id="wf-step-title"
                  data-testid="workflow-step-title"
                  v-model="currentStep.title"
                  type="text"
                  class="field-input"
                  required
                  placeholder="e.g. Bugs found in {{ input.brief }}"
                  @input="dirty = true"
                />
              </div>
              <div v-if="currentAction === 'create_pull_request'" class="two-col">
                <div class="field">
                  <label for="wf-step-head">Head branch</label>
                  <input
                    id="wf-step-head"
                    data-testid="workflow-step-head"
                    v-model.trim="currentStep.head"
                    type="text"
                    class="field-input mono"
                    required
                    placeholder="feature/my-change (already pushed)"
                    @input="dirty = true"
                  />
                </div>
                <div class="field">
                  <label for="wf-step-base">Base branch <span class="opt">(optional)</span></label>
                  <input
                    id="wf-step-base"
                    data-testid="workflow-step-base"
                    v-model.trim="currentStep.base"
                    type="text"
                    class="field-input mono"
                    placeholder="Default branch"
                    @input="dirty = true"
                  />
                </div>
              </div>
              <div class="field">
                <div class="prompt-head">
                  <label for="wf-step-body">Body <span class="opt">(optional)</span></label>
                  <div class="var-chips">
                    <span class="var-label">Insert:</span>
                    <button type="button" class="var-chip" @click="insertVariable('{{ input.brief }}', 'body')">+ brief</button>
                    <button
                      v-for="prevId in previousSteps"
                      :key="prevId"
                      type="button"
                      class="var-chip"
                      :data-testid="`workflow-step-body-insert-${prevId}`"
                      @click="insertVariable(`{{ steps.${prevId}.output }}`, 'body')"
                    >
                      + {{ prevId }}.output
                    </button>
                  </div>
                </div>
                <textarea
                  id="wf-step-body"
                  data-testid="workflow-step-body"
                  ref="bodyRef"
                  v-model="currentStep.body"
                  rows="5"
                  class="field-textarea"
                  placeholder="Markdown. Click a chip above to insert the brief or an earlier step's output."
                  @input="dirty = true"
                ></textarea>
              </div>
              <div class="two-col">
                <div class="field">
                  <label for="wf-step-labels">Labels <span class="opt">(optional, comma separated)</span></label>
                  <input
                    id="wf-step-labels"
                    data-testid="workflow-step-labels"
                    v-model.lazy="labelsText"
                    type="text"
                    class="field-input"
                    placeholder="bug, ai-review"
                  />
                </div>
                <label v-if="currentAction === 'create_pull_request'" class="draft-toggle">
                  <input
                    type="checkbox"
                    data-testid="workflow-step-draft"
                    :checked="!!currentStep.draft"
                    @change="currentStep.draft = ($event.target as HTMLInputElement).checked || undefined; dirty = true"
                  />
                  Open as draft
                </label>
              </div>
            </template>
          </template>

          <!-- Row 2 for Jira steps: the action and its fields -->
          <template v-else-if="isJiraStep(currentStep)">
            <div class="two-col">
              <div class="field">
                <label for="wf-step-jira-action">Action</label>
                <select
                  id="wf-step-jira-action"
                  data-testid="workflow-step-jira-action"
                  :value="currentStep.action ?? ''"
                  class="field-select no-icon"
                  required
                  @change="setJiraAction(($event.target as HTMLSelectElement).value)"
                >
                  <option disabled value="">Select an action</option>
                  <option v-for="action in JIRA_ACTIONS" :key="action.id" :value="action.id">{{ action.label }}</option>
                </select>
              </div>
              <div v-if="currentJiraAction === 'create_issue'" class="field">
                <label for="wf-step-project">Project key <span class="opt">(optional)</span></label>
                <input
                  id="wf-step-project"
                  data-testid="workflow-step-project"
                  :value="currentStep.project ?? ''"
                  type="text"
                  class="field-input mono"
                  pattern="[A-Za-z][A-Za-z0-9_]*"
                  placeholder="Chosen at start"
                  @input="currentStep.project = ($event.target as HTMLInputElement).value.trim().toUpperCase() || undefined; dirty = true"
                />
              </div>
              <div v-else-if="currentJiraAction" class="field">
                <label for="wf-step-issue">Issue key <span class="opt">(optional)</span></label>
                <input
                  id="wf-step-issue"
                  data-testid="workflow-step-issue"
                  :value="currentStep.issue ?? ''"
                  type="text"
                  class="field-input mono"
                  pattern="[A-Za-z][A-Za-z0-9_]*-[1-9][0-9]*"
                  placeholder="Ask at start, e.g. ABC-123"
                  @input="currentStep.issue = ($event.target as HTMLInputElement).value.trim().toUpperCase() || undefined; dirty = true"
                />
              </div>
            </div>
            <p v-if="currentJiraAction && jiraHints[currentJiraAction]" class="github-step-hint" data-testid="workflow-step-jira-hint">
              {{ jiraHints[currentJiraAction] }} Uses the Jira site and API token the app runs with. Later steps get the result as
              <code>{{ outputVariable(currentStep) }}</code>.
            </p>

            <template v-if="currentJiraAction === 'create_issue' || currentJiraAction === 'add_comment'">
              <div v-if="currentJiraAction === 'create_issue'" class="two-col">
                <div class="field">
                  <label for="wf-step-title">Summary</label>
                  <input
                    id="wf-step-title"
                    data-testid="workflow-step-title"
                    v-model="currentStep.title"
                    type="text"
                    class="field-input"
                    required
                    placeholder="e.g. Follow up on {{ input.brief }}"
                    @input="dirty = true"
                  />
                </div>
                <div class="field">
                  <label for="wf-step-issue-type">Issue type <span class="opt">(optional)</span></label>
                  <input
                    id="wf-step-issue-type"
                    data-testid="workflow-step-issue-type"
                    v-model.trim="currentStep.issueType"
                    type="text"
                    class="field-input"
                    placeholder="Task"
                    @input="dirty = true"
                  />
                </div>
              </div>
              <div class="field">
                <div class="prompt-head">
                  <label for="wf-step-body">
                    {{ currentJiraAction === 'add_comment' ? 'Comment' : 'Description' }}
                    <span v-if="currentJiraAction === 'create_issue'" class="opt">(optional)</span>
                  </label>
                  <div class="var-chips">
                    <span class="var-label">Insert:</span>
                    <button type="button" class="var-chip" @click="insertVariable('{{ input.brief }}', 'body')">+ brief</button>
                    <button
                      v-for="prevId in previousSteps"
                      :key="prevId"
                      type="button"
                      class="var-chip"
                      :data-testid="`workflow-step-body-insert-${prevId}`"
                      @click="insertVariable(`{{ steps.${prevId}.output }}`, 'body')"
                    >
                      + {{ prevId }}.output
                    </button>
                  </div>
                </div>
                <textarea
                  id="wf-step-body"
                  data-testid="workflow-step-body"
                  ref="bodyRef"
                  v-model="currentStep.body"
                  rows="5"
                  class="field-textarea"
                  :required="currentJiraAction === 'add_comment'"
                  placeholder="Click a chip above to insert the brief or an earlier step's output."
                  @input="dirty = true"
                ></textarea>
              </div>
              <div v-if="currentJiraAction === 'create_issue'" class="field">
                <label for="wf-step-labels">Labels <span class="opt">(optional, comma separated, no spaces)</span></label>
                <input
                  id="wf-step-labels"
                  data-testid="workflow-step-labels"
                  v-model.lazy="labelsText"
                  type="text"
                  class="field-input"
                  placeholder="ai-triage"
                />
              </div>
            </template>
          </template>

          <!-- Row 2 for Signal steps: destination and message -->
          <template v-else-if="isSignalStep(currentStep)">
            <div class="two-col">
              <div class="field">
                <label for="wf-step-signal-group">Group <span class="opt">(optional)</span></label>
                <select
                  v-if="signalGroupList"
                  id="wf-step-signal-group"
                  data-testid="workflow-step-signal-group"
                  :value="currentStep.groupId ?? ''"
                  class="field-input"
                  :disabled="Boolean(currentStep.recipient?.trim())"
                  @change="currentStep.groupId = ($event.target as HTMLSelectElement).value || undefined; dirty = true"
                >
                  <option value="">Choose when the run starts</option>
                  <option v-for="group in signalGroupList" :key="group.id" :value="group.id">{{ group.name }}</option>
                  <option v-if="signalGroupExtra" :value="signalGroupExtra">
                    {{ signalGroupExtra === SIGNAL_GROUP_INPUT ? 'Choose when the run starts' : 'Not in your groups' }} ({{ signalGroupExtra }})
                  </option>
                </select>
                <input
                  v-else
                  id="wf-step-signal-group"
                  data-testid="workflow-step-signal-group"
                  :value="currentStep.groupId ?? ''"
                  type="text"
                  class="field-input mono"
                  :disabled="Boolean(currentStep.recipient?.trim())"
                  :placeholder="`Chosen at start (${SIGNAL_GROUP_INPUT})`"
                  @input="currentStep.groupId = ($event.target as HTMLInputElement).value || undefined; dirty = true"
                />
                <small v-if="signalGroupsLoading" class="opt" data-testid="workflow-step-signal-groups-loading">Loading Signal groups…</small>
                <small v-else-if="signalGroupsError" class="opt" data-testid="workflow-step-signal-groups-error">
                  Could not list Signal groups ({{ signalGroupsError }}). Type a group ID, or
                  <button type="button" class="link-button" @click="loadSignalGroups">try again</button>.
                </small>
              </div>
              <div class="field">
                <label for="wf-step-signal-recipient">Recipient <span class="opt">(optional, instead of a group)</span></label>
                <input
                  id="wf-step-signal-recipient"
                  data-testid="workflow-step-signal-recipient"
                  :value="currentStep.recipient ?? ''"
                  type="text"
                  class="field-input mono"
                  :disabled="Boolean(currentStep.groupId?.trim())"
                  placeholder="+15551234567"
                  @input="currentStep.recipient = ($event.target as HTMLInputElement).value.trim() || undefined; dirty = true"
                />
              </div>
            </div>
            <p class="github-step-hint" data-testid="workflow-step-signal-hint">
              Sends one message through the signal-cli daemon. Leave both empty to choose the group when the run starts.
              It is a preview unless the app runs live and the run confirms live Signal sends, and it is never retried automatically.
            </p>
            <div class="field">
              <div class="prompt-head">
                <label for="wf-step-signal-message">Message</label>
                <div class="var-chips">
                  <span class="var-label">Insert:</span>
                  <button type="button" class="var-chip" @click="insertVariable('{{ input.brief }}', 'message')">+ brief</button>
                  <button
                    v-for="prevId in previousSteps"
                    :key="prevId"
                    type="button"
                    class="var-chip"
                    @click="insertVariable(`{{ steps.${prevId}.output }}`, 'message')"
                  >
                    + {{ prevId }}.output
                  </button>
                </div>
              </div>
              <textarea
                id="wf-step-signal-message"
                data-testid="workflow-step-signal-message"
                ref="messageRef"
                v-model="currentStep.message"
                rows="5"
                class="field-textarea"
                required
                placeholder="Click a chip above to insert the brief or an earlier step's output."
                @input="dirty = true"
              ></textarea>
            </div>
            <div class="field">
              <label for="wf-step-signal-attachments">Attachments <span class="opt">(optional, one file per line)</span></label>
              <textarea
                id="wf-step-signal-attachments"
                data-testid="workflow-step-signal-attachments"
                aria-describedby="wf-step-signal-attachments-hint"
                :value="(currentStep.attachments ?? []).join('\n')"
                rows="2"
                class="field-textarea mono"
                placeholder="reports/summary.pdf"
                @change="setAttachments(($event.target as HTMLTextAreaElement).value)"
              ></textarea>
              <p id="wf-step-signal-attachments-hint" class="github-step-hint">
                File names relative to the server's attachments folder (SIGNAL_ATTACHMENTS_DIR). Files outside it are refused.
              </p>
            </div>
          </template>

          <!-- Row 2: Prompt + One-Click Variable Chips -->
          <div v-else class="field">
            <div class="prompt-head">
              <label for="wf-step-prompt">Prompt</label>
              <div class="var-chips">
                <span class="var-label">Insert:</span>
                <button
                  type="button"
                  class="var-chip"
                  data-testid="workflow-step-insert-brief"
                  @click="insertVariable('{{ input.brief }}')"
                >
                  + brief
                </button>
                <button
                  v-for="prevId in previousSteps"
                  :key="prevId"
                  type="button"
                  class="var-chip"
                  :data-testid="`workflow-step-insert-${prevId}`"
                  @click="insertVariable(`{{ steps.${prevId}.output }}`)"
                >
                  + {{ prevId }}.output
                </button>
              </div>
            </div>

            <textarea
              id="wf-step-prompt"
              data-testid="workflow-step-prompt"
              ref="promptRef"
              v-model="currentStep.prompt"
              rows="6"
              required
              class="field-textarea"
              placeholder="Write instructions for this step. Click a chip above to insert the run brief or the output of a step it waits for…"
              @input="dirty = true"
            ></textarea>
          </div>

          <!-- Row 3: Collapsible Advanced Options -->
          <div v-if="!isWorkflowStep(currentStep)" class="adv-card">
            <button
              type="button"
              class="adv-toggle"
              :aria-expanded="advancedOpen"
              data-testid="workflow-step-advanced-toggle"
              @click="advancedOpen = !advancedOpen"
            >
              <span class="adv-toggle-left">
                <svg
                  :class="['adv-chevron', { open: advancedOpen }]"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="2.2"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                  aria-hidden="true"
                >
                  <path d="m9 18 6-6-6-6" />
                </svg>
                <span>Advanced options</span>
                <span class="adv-hint">{{ isGitHubStep(currentStep) ? '(GitHub account, Timeout, Retries)' : isToolStep(currentStep) ? '(Timeout, Retries)' : '(Check, Profile, Model, Effort, Skills, Scripts, Response structure, Timeout, Retries)' }}</span>
              </span>
              <span class="adv-badges">
                <span v-if="currentStep.timeout?.trim()" class="adv-badge mono">
                  {{ currentStep.timeout.trim() }}
                </span>
                <span v-if="currentStep.responseStructure?.trim()" class="adv-badge">Structured</span>
                <span v-if="currentStep.model?.trim()" class="adv-badge mono">{{ currentStep.model.trim() }}</span>
                <span v-if="currentStep.effort" class="adv-badge">{{ currentStep.effort }}</span>
                <span v-if="currentStep.check?.trim()" class="adv-badge">check</span>
                <span v-if="currentStep.onWarning" class="adv-badge">warning: {{ currentStep.onWarning }}</span>
                <span v-if="currentStep.profile?.trim()" class="adv-badge mono">{{ currentStep.profile.trim() }}</span>
                <span v-if="currentStep.skills?.length" class="adv-badge">{{ currentStep.skills.length }} skill{{ currentStep.skills.length > 1 ? 's' : '' }}</span>
                <span v-if="currentStep.scripts?.length" class="adv-badge">{{ currentStep.scripts.length }} script{{ currentStep.scripts.length > 1 ? 's' : '' }}</span>
                <span v-if="currentStep.retries !== undefined" class="adv-badge">retries {{ currentStep.retries }}</span>
              </span>
            </button>

            <div v-if="advancedOpen" class="adv-body" data-testid="workflow-step-advanced">
              <div v-if="!isToolStep(currentStep)" class="field model-row">
                <div class="model-col">
                  <label for="wf-step-model">Model <span class="opt">(optional, CLI default)</span></label>
                  <input
                    id="wf-step-model"
                    data-testid="workflow-step-model"
                    v-model="currentStep.model"
                    type="text"
                    class="field-input mono"
                    list="wf-step-model-options"
                    placeholder="default"
                    @input="dirty = true"
                  />
                  <datalist id="wf-step-model-options">
                    <option v-for="model in MODEL_SUGGESTIONS[currentStep.provider] ?? []" :key="model" :value="model" />
                  </datalist>
                </div>
                <div class="model-col">
                  <label for="wf-step-effort">Effort <span class="opt">(optional)</span></label>
                  <select
                    id="wf-step-effort"
                    data-testid="workflow-step-effort"
                    v-model="currentStep.effort"
                    class="field-input"
                    @change="dirty = true"
                  >
                    <option :value="undefined">default</option>
                    <option v-for="effort in EFFORTS" :key="effort" :value="effort">{{ effort }}</option>
                  </select>
                </div>
              </div>

              <div v-if="!isToolStep(currentStep)" class="field">
                <label for="wf-step-check">Check command <span class="opt">(optional, runs in the run's folder)</span></label>
                <input
                  id="wf-step-check"
                  data-testid="workflow-step-check"
                  v-model="currentStep.check"
                  type="text"
                  class="field-input mono"
                  placeholder="make test"
                  @input="dirty = true"
                />
                <p class="github-step-hint">
                  Runs before the agent: if it exits 0 the step succeeds without calling the AI (RETRY_STATUS: NOT_NEEDED).
                  If it fails, its output goes into the prompt, and it runs again after the agent.
                </p>
              </div>

              <div v-if="!isToolStep(currentStep)" class="field">
                <label for="wf-step-on-warning">On warning</label>
                <select
                  id="wf-step-on-warning"
                  data-testid="workflow-step-on-warning"
                  v-model="currentStep.onWarning"
                  class="field-input"
                  @change="dirty = true"
                >
                  <option :value="undefined">workflow default</option>
                  <option value="fail">fail the step</option>
                  <option value="pass">let the step pass</option>
                </select>
                <p class="github-step-hint">
                  The agent ends its reply with STEP_STATUS: DONE, WARNING or FAILED. A warning means the step's goal
                  was not fully reached, for example a merge a ruleset blocked.
                </p>
              </div>

              <div v-if="!isToolStep(currentStep) || isGitHubStep(currentStep)" class="field model-row">
                <div v-if="!isToolStep(currentStep)" class="model-col">
                  <label for="wf-step-profile">Profile <span class="opt">(optional, the run's otherwise)</span></label>
                  <input
                    id="wf-step-profile"
                    data-testid="workflow-step-profile"
                    v-model="currentStep.profile"
                    type="text"
                    class="field-input mono"
                    list="wf-step-profile-options"
                    placeholder="default account"
                    @input="dirty = true"
                  />
                  <datalist id="wf-step-profile-options">
                    <option v-for="name in profileNames(currentStep.provider)" :key="name" :value="name" />
                  </datalist>
                </div>
                <div class="model-col">
                  <label for="wf-step-github-account">GitHub account <span class="opt">(optional, the run's otherwise)</span></label>
                  <input
                    id="wf-step-github-account"
                    data-testid="workflow-step-github-account"
                    v-model="currentStep.githubAccount"
                    type="text"
                    class="field-input mono"
                    list="wf-step-github-account-options"
                    placeholder="run's account"
                    @input="dirty = true"
                  />
                  <datalist id="wf-step-github-account-options">
                    <option v-for="account in githubAccounts" :key="account.login" :value="account.login" />
                  </datalist>
                </div>
              </div>

              <div v-if="!isToolStep(currentStep)" class="field model-row">
                <fieldset class="model-col lib-pick" data-testid="workflow-step-skills">
                  <legend>Skills <span class="opt">(instructions it follows)</span></legend>
                  <p v-if="libraryChoices(librarySkills, currentStep.skills).length === 0" class="lib-empty">
                    No skills yet. <RouterLink to="/library">Add one in the Library</RouterLink>.
                  </p>
                  <label v-for="item in libraryChoices(librarySkills, currentStep.skills)" :key="item.name" class="lib-option" :title="item.description">
                    <input
                      type="checkbox"
                      :checked="currentStep.skills?.includes(item.name) ?? false"
                      :data-testid="`workflow-step-skill-${item.name}`"
                      @change="toggleLibrary('skills', item.name, ($event.target as HTMLInputElement).checked)"
                    />
                    <span class="mono">{{ item.name }}</span>
                    <span class="lib-desc">{{ item.description }}</span>
                  </label>
                </fieldset>
                <fieldset class="model-col lib-pick" data-testid="workflow-step-scripts">
                  <legend>Scripts <span class="opt">(it may run; needs full access)</span></legend>
                  <p v-if="libraryChoices(libraryScripts, currentStep.scripts).length === 0" class="lib-empty">
                    No scripts yet. <RouterLink :to="{ path: '/library', query: { tab: 'scripts' } }">Add one in the Library</RouterLink>.
                  </p>
                  <label v-for="item in libraryChoices(libraryScripts, currentStep.scripts)" :key="item.name" class="lib-option" :title="item.description">
                    <input
                      type="checkbox"
                      :checked="currentStep.scripts?.includes(item.name) ?? false"
                      :data-testid="`workflow-step-script-${item.name}`"
                      @change="toggleLibrary('scripts', item.name, ($event.target as HTMLInputElement).checked)"
                    />
                    <span class="mono">{{ item.name }}</span>
                    <span class="lib-desc">{{ item.description }}</span>
                  </label>
                </fieldset>
              </div>

              <div v-if="!isToolStep(currentStep)" class="field">
                <label for="wf-step-structure">
                  Response structure <span class="opt">(optional)</span>
                </label>
                <textarea
                  id="wf-step-structure"
                  data-testid="workflow-step-structure"
                  v-model="currentStep.responseStructure"
                  rows="3"
                  class="field-textarea mono-sm"
                  placeholder='Example: Return a JSON object with "summary" and "next_steps".'
                  @input="dirty = true"
                ></textarea>
              </div>

              <div class="field">
                <div class="prompt-head">
                  <label for="wf-step-timeout">Timeout <span class="opt">(optional)</span></label>
                  <div class="preset-group">
                    <button type="button" class="preset-btn" data-testid="workflow-step-timeout-1m" @click="setTimeoutPreset('1m')">1m</button>
                    <button type="button" class="preset-btn" data-testid="workflow-step-timeout-2m" @click="setTimeoutPreset('2m')">2m</button>
                    <button type="button" class="preset-btn" data-testid="workflow-step-timeout-5m" @click="setTimeoutPreset('5m')">5m</button>
                  </div>
                </div>
                <input
                  id="wf-step-timeout"
                  data-testid="workflow-step-timeout"
                  v-model="currentStep.timeout"
                  type="text"
                  class="field-input mono timeout-input"
                  placeholder="e.g. 2m"
                  @input="dirty = true"
                />
              </div>

              <div class="field">
                <label for="wf-step-retries">Retries <span class="opt">(optional, 0–5; empty uses the workflow's {{ retries }})</span></label>
                <input
                  id="wf-step-retries"
                  data-testid="workflow-step-retries"
                  :value="currentStep.retries ?? ''"
                  type="number"
                  min="0"
                  max="5"
                  class="field-input mono timeout-input"
                  placeholder="inherit"
                  @input="setStepRetries(($event.target as HTMLInputElement).value)"
                />
              </div>
            </div>
          </div>
        </fieldset>

        <!-- Step Navigation + YAML Preview Footer -->
        <div class="step-footer">
          <div class="pager-controls">
            <button
              type="button"
              class="btn-pager"
              :disabled="selectedIndex === 0"
              data-testid="workflow-step-prev"
              @click="selectStep(selectedIndex - 1)"
            >
              ← Prev
            </button>
            <span class="pager-label" data-testid="workflow-step-position">{{ selectedIndex + 1 }} / {{ steps.length }}</span>
            <button
              type="button"
              class="btn-pager"
              :disabled="selectedIndex === steps.length - 1"
              data-testid="workflow-step-next"
              @click="selectStep(selectedIndex + 1)"
            >
              Next →
            </button>
          </div>

          <button type="button" class="yaml-toggle" data-testid="workflow-yaml-toggle" @click="yamlOpen = !yamlOpen">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <polyline points="16 18 22 12 16 6" />
              <polyline points="8 6 2 12 8 18" />
            </svg>
            {{ yamlOpen ? 'Hide YAML' : 'View YAML' }}
          </button>
        </div>

        <div v-if="yamlOpen" class="yaml-preview" data-testid="workflow-yaml-preview">
          <pre><code>{{ yaml }}</code></pre>
        </div>
      </section>
    </div>
  </form>
</template>

<style scoped>
.link-button {
  display: inline;
  width: auto;
  margin: 0;
  padding: 0;
  border: 0;
  background: none;
  color: var(--pico-primary);
  font: inherit;
  text-decoration: underline;
  cursor: pointer;
}
.draft-panel {
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  overflow: hidden;
  box-shadow: var(--app-shadow-sm);
}
.draft-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.6rem 0.875rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
}
.draft-title {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.84rem;
  color: var(--app-text);
}
.draft-title svg {
  width: 0.95rem;
  height: 0.95rem;
  color: var(--app-accent);
}
.draft-mode-pill {
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  background: var(--app-warning-bg);
  color: var(--app-warning);
  font-size: 0.68rem;
  font-weight: 600;
}
.draft-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  padding: 0;
  margin: 0;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.draft-close:hover {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.draft-close svg {
  width: 0.95rem;
  height: 0.95rem;
}
.draft-body {
  display: grid;
  gap: 0.65rem;
  padding: 0.9rem 1rem;
}

.chat-log {
  max-height: 14rem;
  overflow: auto;
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  font-size: 0.8125rem;
}
.chat-intro {
  margin: 0 0 0.25rem;
  color: var(--app-muted);
  font-size: 0.8rem;
}
.chat-msg {
  display: flex;
  flex-direction: column;
  gap: 0.15rem;
  margin: 0;
  padding: 0.55rem 0.75rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  line-height: 1.45;
}
.chat-msg.outgoing {
  background: var(--app-surface);
  border-color: transparent;
}
.chat-role {
  font-size: 0.72rem;
  font-weight: 600;
  color: var(--app-muted);
}

.draft-controls {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.65rem;
}
.draft-agent-picker {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
}
.draft-agent-picker label {
  margin: 0;
  font-size: 0.78rem;
  font-weight: 500;
  color: var(--app-muted);
}
.draft-controls select {
  width: auto;
  height: 2rem;
  margin: 0;
  padding: 0 1.8rem 0 0.6rem;
  font-size: 0.8rem;
  border-radius: 0.45rem;
  background-color: var(--app-bg);
  border: 1px solid var(--app-border);
}

.editor-shell {
  display: flex;
  flex-direction: column;
  gap: 1.125rem;
}

/* Header */
.editor-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 1rem;
}
.editor-head-left {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  min-width: 0;
}
.back-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  margin: 0;
  padding: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-card-bg);
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
  flex: none;
}
.back-btn:hover:not(:disabled) {
  color: var(--app-text);
  background: var(--app-surface);
}
.back-btn svg {
  width: 1rem;
  height: 1rem;
}

.editor-logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.25rem;
  height: 2.25rem;
  border-radius: 0.6rem;
  background: rgba(217, 119, 87, 0.14);
  color: var(--app-accent);
  flex: none;
}
.editor-logo svg {
  width: 1.15rem;
  height: 1.15rem;
}

.editor-title-block {
  min-width: 0;
}
.editor-crumb-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.editor-crumb {
  font-size: 0.75rem;
  color: var(--app-muted);
}
.dirty-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.05rem 0.45rem;
  border-radius: 999px;
  font-size: 0.6875rem;
  font-weight: 500;
  background: var(--app-warning-bg);
  color: var(--app-warning);
}
.dirty-dot {
  width: 0.35rem;
  height: 0.35rem;
  border-radius: 50%;
  background: currentColor;
}
.editor-id-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.1rem;
}
.id-input {
  width: 15rem;
  max-width: 100%;
  height: auto;
  margin: 0 0 0 -0.35rem;
  padding: 0.15rem 0.4rem;
  border: 1px solid transparent;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-text);
  font-size: 1.125rem;
  font-weight: 600;
  letter-spacing: -0.01em;
  box-shadow: none;
}
.id-input:not([readonly]):hover {
  border-color: var(--app-border);
}
.id-input:not([readonly]):focus {
  border-color: var(--app-info);
  background: var(--app-card-bg);
  box-shadow: none;
}
.id-input[readonly] {
  cursor: default;
}
.version-tag {
  padding: 0.1rem 0.4rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-surface);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.75rem;
  flex: none;
}

.editor-head-actions {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex: none;
}
.btn-secondary,
.btn-primary {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  width: auto;
  margin: 0;
  padding: 0.45rem 0.875rem;
  border-radius: 0.5rem;
  font-size: 0.8125rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.btn-secondary {
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
}
.btn-secondary:hover:not(:disabled) {
  background: var(--app-surface);
}
.btn-primary {
  border: 1px solid transparent;
  background: var(--pico-primary-background);
  color: var(--pico-primary-inverse);
}
.btn-primary:hover:not(:disabled) {
  opacity: 0.9;
}
.btn-primary:disabled,
.btn-secondary:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.btn-primary svg,
.btn-secondary svg {
  width: 0.92rem;
  height: 0.92rem;
  flex: none;
}
.btn-ai-chat svg {
  color: var(--app-accent);
}
.btn-ai-chat.active {
  border-color: color-mix(in srgb, var(--app-accent) 55%, var(--app-border));
  background: var(--app-accent-bg);
  color: var(--app-accent);
}

.editor-alert {
  display: flex;
  align-items: flex-start;
  gap: 0.5rem;
  padding: 0.65rem 0.875rem;
  border-radius: 0.5rem;
  border: 1px solid var(--app-danger);
  background: var(--app-danger-bg);
  color: var(--app-danger);
  font-size: 0.8125rem;
}
.editor-alert svg {
  width: 1rem;
  height: 1rem;
  flex: none;
  margin-top: 0.1rem;
}

/* Workbench Grid */
.workbench {
  display: grid;
  grid-template-columns: 16.5rem minmax(0, 1fr);
  gap: 1.125rem;
  align-items: start;
}

/* Shared Panel Card & Bar */
.steps-rail,
.step-pane {
  border: 1px solid var(--app-border);
  border-radius: 0.625rem;
  background: var(--app-card-bg);
  overflow: hidden;
}
/* The Add step menu opens below the last step and may reach past the rail,
   so the rail does not clip; its header rounds its own top corners. */
.steps-rail {
  overflow: visible;
}
.steps-rail > .panel-bar {
  border-radius: calc(0.625rem - 1px) calc(0.625rem - 1px) 0 0;
}
.panel-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.6rem 0.875rem;
  background: var(--app-sidebar-bg);
  border-bottom: 1px solid var(--app-border);
  font-size: 0.75rem;
}
.panel-bar-title {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  font-weight: 600;
  color: var(--app-text);
}
.panel-bar-title svg {
  width: 0.9rem;
  height: 0.9rem;
  color: var(--app-muted);
}
.panel-bar-meta {
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}

/* Left Rail Body */
.rail-body {
  padding: 0.75rem;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.brief-anchor {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.45rem 0.625rem;
  border-radius: 0.5rem;
  border: 1px dashed var(--app-border);
  background: var(--app-bg);
  font-size: 0.75rem;
  color: var(--app-muted);
}
.brief-anchor code {
  padding: 0.05rem 0.3rem;
  font-size: 0.7rem;
  color: var(--app-text);
}
.anchor-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  background: var(--app-surface);
  flex: none;
}
.anchor-icon svg {
  width: 0.72rem;
  height: 0.72rem;
}
.connector {
  display: flex;
  justify-content: center;
  padding: 0.1rem 0;
  color: var(--app-muted);
  opacity: 0.55;
}
.connector svg {
  width: 0.85rem;
  height: 0.85rem;
}

.step-node-wrap {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}
.step-node {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  width: 100%;
  margin: 0;
  padding: 0.55rem 0.65rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  text-align: left;
  cursor: pointer;
  box-shadow: none;
  transition: border-color 0.12s ease, background-color 0.12s ease;
}
.step-node:hover {
  border-color: var(--app-muted);
}
.step-node.active {
  border-color: var(--app-info);
  background: var(--app-info-bg);
}
.node-num {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: 50%;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  font-weight: 600;
  flex: none;
}
.node-num.active {
  border-color: var(--app-info);
  background: var(--app-info);
  color: #fff;
}
.node-info {
  min-width: 0;
  flex: 1;
}
.node-id {
  font-size: 0.8125rem;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.node-meta {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  margin-top: 0.15rem;
  font-size: 0.7rem;
  color: var(--app-muted);
}
.adv-dot {
  width: 0.4rem;
  height: 0.4rem;
  border-radius: 50%;
  background: var(--app-accent);
  flex: none;
}

/* Agents that run at the same time share a dashed lane. */
.parallel-lane {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  padding: 0.45rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.6rem;
}
.parallel-tag {
  color: var(--app-muted);
  font-size: 0.68rem;
  font-weight: 600;
  letter-spacing: 0.03em;
  text-transform: uppercase;
}
.parallel-nodes {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(8.5rem, 1fr));
  gap: 0.4rem;
}
.parallel-nodes .step-node {
  min-width: 0;
}
.group-add-btn {
  margin: 0;
  padding: 0.3rem 0.5rem;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.group-add-btn:hover:not(:disabled) {
  color: var(--app-text);
  background: var(--app-surface);
}
.text-ctl {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  margin: 0;
  padding: 0.25rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.72rem;
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  box-shadow: none;
}
.text-ctl svg {
  width: 0.85rem;
  height: 0.85rem;
}
.text-ctl:hover:not(:disabled) {
  color: var(--app-text);
  border-color: var(--app-text);
}
.starts-after {
  margin: 0;
  color: var(--app-muted);
  font-size: 0.78rem;
}
.add-step-wrap {
  position: relative;
}

.add-step-menu {
  position: absolute;
  left: 0;
  right: 0;
  top: calc(100% + 4px);
  z-index: 5;
  display: flex;
  flex-direction: column;
  padding: 4px;
  border: 1px solid var(--app-border);
  border-radius: 8px;
  background: var(--app-card-bg);
  box-shadow: var(--app-shadow);
}

.add-step-menu button {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  width: 100%;
  margin: 0;
  padding: 8px 10px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  font-size: 13px;
}

.add-step-menu button:hover {
  background: var(--app-surface-hover);
}

.add-step-menu span {
  color: var(--app-muted);
  font-size: 12px;
}

.workflow-choices {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 260px;
  margin: 8px 0 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}

.workflow-choices li {
  margin: 0;
  list-style: none;
}

.workflow-choice {
  display: flex;
  flex-direction: column;
  gap: 6px;
  width: 100%;
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--app-border);
  border-radius: 8px;
  background: transparent;
  color: var(--app-text);
  text-align: left;
  font-size: 13px;
}

.workflow-choice.active {
  border-color: var(--app-accent);
  background: var(--app-accent-bg);
}

.choice-head {
  display: flex;
  justify-content: space-between;
  gap: 8px;
}

.choice-steps {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.choice-step {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  color: var(--app-muted);
}

.add-step-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.35rem;
  width: 100%;
  margin: 0.5rem 0 0;
  padding: 0.5rem 0.75rem;
  border: 1px dashed var(--app-border);
  border-radius: 0.5rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.add-step-btn:hover:not(:disabled) {
  border-color: var(--app-text);
  color: var(--app-text);
  background: var(--app-surface);
}
.add-step-btn svg {
  width: 0.85rem;
  height: 0.85rem;
}

/* Right Step Pane */
.step-pane-title {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  min-width: 0;
  font-size: 0.8125rem;
  color: var(--app-text);
}
.step-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  font-weight: 600;
  flex: none;
}
.step-controls {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: 0.15rem;
  margin-left: auto;
}
/* The step pane bar holds more controls; let them wrap below the title. */
.step-pane > .panel-bar {
  flex-wrap: wrap;
}
.icon-ctl {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  margin: 0;
  padding: 0;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  cursor: pointer;
  box-shadow: none;
}
.icon-ctl:hover:not(:disabled) {
  background: var(--app-surface-hover);
  color: var(--app-text);
}
.icon-ctl.danger:hover:not(:disabled) {
  background: var(--app-danger-bg);
  color: var(--app-danger);
}
.icon-ctl:disabled {
  opacity: 0.3;
  cursor: not-allowed;
}
.icon-ctl svg {
  width: 0.875rem;
  height: 0.875rem;
}
.ctl-sep {
  width: 1px;
  height: 1rem;
  background: var(--app-border);
  margin: 0 0.25rem;
}

.step-body {
  border: 0;
  margin: 0;
  padding: 1.125rem;
  display: flex;
  flex-direction: column;
  gap: 1rem;
}
.two-col {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.875rem;
}
.field {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.field label {
  margin: 0;
  font-size: 0.75rem;
  font-weight: 500;
  color: var(--app-muted);
}
.opt {
  opacity: 0.7;
  font-weight: 400;
}
.field-input,
.field-textarea {
  width: 100%;
  margin: 0;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
}
.field-input {
  height: 2.35rem;
  padding: 0 0.75rem;
}
.field-textarea {
  padding: 0.7rem 0.8rem;
  line-height: 1.5;
  resize: vertical;
}
.field-input:focus,
.field-textarea:focus,
.field-select:focus {
  border-color: var(--app-info);
  box-shadow: none;
}
.field-select.no-icon {
  padding-left: 0.75rem;
}

.draft-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
  align-self: end;
  padding-bottom: 10px;
  font-size: 14px;
}

.github-step-hint {
  margin: 0;
  font-size: 13px;
  color: var(--app-muted);
}

.provider-select-wrap {
  position: relative;
  display: flex;
  align-items: center;
}
.provider-select-wrap > :first-child {
  position: absolute;
  left: 0.625rem;
  pointer-events: none;
}
.field-select {
  width: 100%;
  height: 2.35rem;
  margin: 0;
  padding: 0 2rem 0 2.25rem;
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background-color: var(--app-bg);
  color: var(--app-text);
  font-size: 0.875rem;
  box-shadow: none;
  cursor: pointer;
}

/* Variable Chips */
.prompt-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}
.var-chips {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.35rem;
}
.var-label {
  font-size: 0.7rem;
  color: var(--app-muted);
}
.var-chip {
  width: auto;
  margin: 0;
  padding: 0.15rem 0.5rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-bg);
  color: var(--app-info);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  cursor: pointer;
  box-shadow: none;
}
.var-chip:hover {
  border-color: var(--app-info);
  background: var(--app-info-bg);
}

/* Advanced Accordion */
.adv-card {
  border: 1px solid var(--app-border);
  border-radius: 0.5rem;
  background: var(--app-sidebar-bg);
  overflow: hidden;
}
.adv-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  width: 100%;
  margin: 0;
  padding: 0.6rem 0.8rem;
  border: 0;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  font-weight: 500;
  cursor: pointer;
  box-shadow: none;
}
.adv-toggle:hover {
  color: var(--app-text);
}
.adv-toggle-left {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
}
.adv-chevron {
  width: 0.85rem;
  height: 0.85rem;
  transition: transform 0.15s ease;
}
.adv-chevron.open {
  transform: rotate(90deg);
}
.adv-hint {
  opacity: 0.75;
  font-weight: 400;
}
.adv-badges {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
}
.adv-badge {
  padding: 0.1rem 0.45rem;
  border-radius: 0.35rem;
  border: 1px solid var(--app-border);
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.7rem;
}
.adv-body {
  padding: 0.85rem 0.85rem 1rem;
  border-top: 1px solid var(--app-border);
  background: var(--app-card-bg);
  display: flex;
  flex-direction: column;
  gap: 0.875rem;
}
.preset-group {
  display: flex;
  align-items: center;
  gap: 0.25rem;
}
.preset-btn {
  width: auto;
  margin: 0;
  padding: 0.1rem 0.45rem;
  border: 1px solid var(--app-border);
  border-radius: 0.3rem;
  background: var(--app-bg);
  color: var(--app-muted);
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.7rem;
  cursor: pointer;
  box-shadow: none;
}
.preset-btn:hover {
  color: var(--app-text);
  border-color: var(--app-muted);
}
.timeout-input {
  max-width: 11rem;
}

/* Footer Pager & YAML */
.step-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  padding: 0.6rem 0.875rem;
  background: var(--app-sidebar-bg);
  border-top: 1px solid var(--app-border);
  font-size: 0.75rem;
}
.pager-controls {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.btn-pager {
  width: auto;
  margin: 0;
  padding: 0.25rem 0.6rem;
  border: 1px solid var(--app-border);
  border-radius: 0.375rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.75rem;
  cursor: pointer;
  box-shadow: none;
}
.btn-pager:disabled {
  opacity: 0.35;
  cursor: not-allowed;
}
.pager-label {
  color: var(--app-muted);
  font-variant-numeric: tabular-nums;
}
.retries-field {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-left: 8px;
  font-size: 12px;
  color: var(--text-muted, inherit);
}
.retries-input {
  width: 52px;
  padding: 2px 6px;
}
.model-row {
  display: flex;
  /* .field stacks its children; these sit side by side and wrap. */
  flex-direction: row;
  gap: 12px;
  flex-wrap: wrap;
}
.model-col {
  display: flex;
  flex-direction: column;
  gap: 4px;
  flex: 1 1 180px;
  min-width: 0;
}
.lib-pick {
  margin: 0;
  padding: 0;
  border: 0;
}
.lib-pick legend {
  padding: 0;
  margin-bottom: 4px;
  font-size: 0.8rem;
  font-weight: 500;
  color: var(--app-muted);
}
.lib-option {
  display: grid;
  grid-template-columns: auto auto 1fr;
  align-items: baseline;
  gap: 6px;
  margin: 0;
  padding: 3px 0;
  font-size: 0.82rem;
  cursor: pointer;
}
.lib-option input {
  margin: 0;
}
.lib-desc {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--app-muted);
  font-size: 0.76rem;
}
.lib-empty {
  margin: 0;
  font-size: 0.78rem;
  color: var(--app-muted);
}

.yaml-toggle {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  width: auto;
  margin: 0;
  padding: 0.25rem 0.55rem;
  border: 0;
  border-radius: 0.375rem;
  background: transparent;
  color: var(--app-muted);
  font-size: 0.75rem;
  cursor: pointer;
  box-shadow: none;
}
.yaml-toggle:hover {
  color: var(--app-text);
  background: var(--app-surface-hover);
}
.yaml-toggle svg {
  width: 0.85rem;
  height: 0.85rem;
}
.yaml-preview {
  border-top: 1px solid var(--app-border);
  background: var(--app-sidebar-bg);
  padding: 0.75rem;
}
.yaml-preview pre {
  margin: 0;
  font-size: 0.75rem;
  border-radius: 0.5rem;
}

/* Drag-and-drop styles */
.rail-body.is-dragging-rail {
  user-select: none;
  cursor: grabbing;
}
.step-node.draggable {
  cursor: grab;
  touch-action: none;
}
.step-node.is-dragging {
  opacity: 0.38;
  border-style: dashed;
  cursor: grabbing;
}
.drag-grip {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--app-muted);
  opacity: 0.45;
  flex: none;
  margin-left: -0.2rem;
  margin-right: -0.15rem;
  transition: opacity 0.15s ease;
}
.step-node:hover .drag-grip,
.step-node.active .drag-grip {
  opacity: 0.85;
}
.drag-grip svg {
  width: 0.85rem;
  height: 0.85rem;
}

.drop-line {
  position: relative;
  height: 3px;
  margin: 0.3rem 0.25rem;
  border-radius: 999px;
  background: var(--app-accent);
  box-shadow: 0 0 10px color-mix(in srgb, var(--app-accent) 60%, transparent);
}
.drop-line::before,
.drop-line::after {
  content: '';
  position: absolute;
  top: 50%;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--app-accent);
  transform: translateY(-50%);
}
.drop-line::before {
  left: -3px;
}
.drop-line::after {
  right: -3px;
}
.drop-line.blocked {
  background: var(--app-danger);
  box-shadow: 0 0 10px color-mix(in srgb, var(--app-danger) 55%, transparent);
}
.drop-line.blocked::before,
.drop-line.blocked::after {
  background: var(--app-danger);
}
.drop-reason {
  position: absolute;
  left: 50%;
  top: -1.45rem;
  transform: translateX(-50%);
  padding: 0.12rem 0.48rem;
  border-radius: 999px;
  background: var(--app-danger);
  color: #fff;
  font-size: 0.68rem;
  font-weight: 500;
  white-space: nowrap;
  z-index: 5;
  pointer-events: none;
}

.step-node.drop-parallel {
  border-color: var(--app-accent);
  border-style: dashed;
  background: var(--app-accent-bg);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--app-accent) 25%, transparent);
}
.step-node.drop-blocked {
  border-color: var(--app-danger);
  border-style: dashed;
  background: var(--app-danger-bg);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--app-danger) 25%, transparent);
}
.drop-badge {
  flex: none;
  padding: 0.12rem 0.45rem;
  border-radius: 999px;
  background: var(--app-accent);
  color: var(--pico-primary-inverse);
  font-size: 0.66rem;
  font-weight: 600;
  white-space: nowrap;
}
.drop-badge.blocked {
  background: var(--app-danger);
  color: #fff;
  max-width: 9.5rem;
  overflow: hidden;
  text-overflow: ellipsis;
}

.drag-ghost {
  position: fixed;
  z-index: 200;
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  padding: 0.42rem 0.7rem;
  border: 1px solid var(--app-accent);
  border-radius: 0.55rem;
  background: var(--app-card-bg);
  color: var(--app-text);
  font-size: 0.8rem;
  font-weight: 500;
  box-shadow: var(--app-shadow);
  pointer-events: none;
}
.drag-ghost.blocked {
  border-color: var(--app-danger);
}
.ghost-id {
  max-width: 12rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.ghost-reason {
  color: var(--app-danger);
  font-size: 0.72rem;
  font-weight: 500;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
}
.mono-sm {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 0.8rem;
}
.truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@media (max-width: 780px) {
  .workbench {
    grid-template-columns: 1fr;
  }
  .two-col {
    grid-template-columns: 1fr;
  }
}
</style>
