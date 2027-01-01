// Typed client for the Go JSON API under /api.

import {
  changePassword,
  completeAccountSetup,
  createPersonalToken,
  getAuthMode,
  getCurrentPrincipal,
  listOwnSessions,
  listPersonalTokens,
  login,
  logout,
  resetPassword,
  revokeOwnSession,
  revokePersonalToken,
  type IdentitySSEEvent,
  type IdentitySSEEventType,
} from './auth'
import { listSecurityAuditEvents } from './securityAudit'
import {
  createUser,
  getRoles,
  getUser,
  issuePasswordReset,
  listUsers,
  revokeUserSessions,
  updateUser,
} from './users'
import { clearModelPreference, getModelPreference, getModels, setModelPreference } from './models'
import {
  getChatSupervision,
  getSupervisedExecution,
  getSupervision,
  getSupervisorDecisions,
  retrySupervision,
  submitExecutionCommand,
  superviseRun,
  updateChatSupervision,
  validateSupervisionConfig,
  type ChatSupervisionPolicy,
  type ChatSupervisionSummary,
  type DecisionHistoryPage,
  type SupervisedExecution,
  type SuperviseRunPolicyOptions,
  type Supervision,
  type SupervisionCommandRequest,
  type SupervisionCommandResponse,
  type SupervisionConfig,
  type SupervisionEventEnvelope,
  type SupervisionSSEEventType,
  type ValidationResult,
} from './supervision'

export type { AIModel, ModelPreference, ModelsResponse } from './models'
export type {
  AuditActor,
  AuthMode,
  AuthModeResponse,
  ChangePasswordRequest,
  CreatePersonalTokenRequest,
  CreatePersonalTokenResponse,
  CurrentPrincipal,
  IdentitySSEEvent,
  IdentitySSEEventType,
  LoginRequest,
  LoginResponse,
  Permission,
  PermissionMeta,
  PersonalAccessToken,
  PrincipalKind,
  ResetPasswordRequest,
  SetupAccountRequest,
  UserRole,
  UserSession,
  UserStatus,
} from './auth'
export type {
  CreateUserRequest,
  CreateUserResponse,
  ListUsersParams,
  PasswordResetResponse,
  RoleDefinition,
  SetupSecretInfo,
  UpdateUserRequest,
  User,
  UserPage,
} from './users'
export type {
  SecurityAuditEvent,
  SecurityAuditFilter,
  SecurityAuditOutcome,
  SecurityAuditPage,
} from './securityAudit'
export type {
  BackoffStrategy,
  CapabilityMeta,
  ChatSupervisionPolicy,
  ChatSupervisionSummary,
  ComparisonOperator,
  ConditionalRule,
  ConditionExpression,
  ConditionFieldMeta,
  ConditionFieldType,
  ConditionGroup,
  ConditionLeaf,
  DecisionHistoryPage,
  DecisionMode,
  DecisionOutcome,
  DecisionSource,
  ElseIfBranch,
  ExecutionCommand,
  ExecutionLimits,
  ExecutionStatus,
  FailureCategoryMeta,
  Intervention,
  LoopBodyActionType,
  RetryPolicy,
  RuleAction,
  SupervisedExecution,
  SuperviseRunPolicyOptions,
  Supervision,
  SupervisionCommandRequest,
  SupervisionCommandResponse,
  SupervisionConfig,
  SupervisionEventEnvelope,
  SupervisionRetryRequest,
  SupervisionRule,
  SupervisionSSEEventType,
  SupervisionStatus,
  SupervisorAction,
  SupervisorDecision,
  ValidationIssue,
  ValidationResult,
  WhileLoopRule,
} from './supervision'

export type RunState = 'running' | 'succeeded' | 'failed' | 'canceled' | 'interrupted' | 'paused'

export interface RuntimeInfo {
  live: boolean
  fullAccess: boolean
  providers: string[]
  /** True when this browser is signed in (runfoundry open), as preferences and supervision need. */
  signedIn?: boolean
}

/** What to tell a user whose request needs a signed-in browser. */
export const SIGN_IN_HINT =
  'Sign in to save model preferences and supervise runs: run `runfoundry open` in a terminal and open the link it prints.'


export interface Info {
  live: boolean
  fullAccess?: boolean
  /** Providers a chat can use. */
  providers: string[]
  /** True when this browser is signed in (runfoundry open). */
  signedIn?: boolean
}

export interface APIError {
  error: string
  code: string
  requestId?: string
  details?: unknown
}

export interface Step {
  id: string
  provider: string
  timeout?: string
  /** Automatic retries when the step fails; undefined uses the workflow's retries. */
  retries?: number
  /** Agent step: AI model and reasoning effort; empty uses the CLI's default. */
  model?: string
  effort?: string
  /** Agent step: library skills it follows and library scripts it may run, by name. */
  skills?: string[]
  scripts?: string[]
  /**
   * Agent step: shell command run in the run's folder before the agent. When
   * it passes, the step succeeds without calling the AI; it runs again after.
   */
  check?: string
  /** Agent step: the provider profile (account) it runs as; empty uses the run's. */
  profile?: string
  /** Agent or GitHub step: the gh account it uses; empty uses the run's. */
  githubAccount?: string
  /**
   * Agent step: what a STEP_STATUS: WARNING reply does. "fail" (the default)
   * fails the step; "pass" lets it succeed. Empty uses the workflow's.
   */
  onWarning?: OnWarning
  /** Set when supervise mode may continue past the step's failure. */
  optional?: boolean
  /**
   * IDs of the steps this one waits for. A step without explicit needs waits
   * for the step before it, and the server spells that out here.
   */
  needs: string[]
  /** GitHub step (provider "github"): the action it runs. */
  action?: GitHubAction | string
  /** GitHub step: its own repository ("owner/name"); otherwise the run's. */
  repo?: string
  /**
   * read_pull_request: a fixed pull request; otherwise asked when the run starts.
   * close_issue / close_pull_request: the issue or pull request to close.
   */
  number?: number
  /** create_issue / create_pull_request: templates like a prompt. */
  title?: string
  body?: string
  labels?: string[]
  /** create_pull_request: pushed branch to merge from, and target branch (default branch when empty). */
  head?: string
  base?: string
  draft?: boolean
  /** close_issue: "completed" (the default) or "not planned". */
  reason?: CloseReason
  /** Jira step (provider "jira"), create_issue: its own project key; otherwise the run's. */
  project?: string
  /** Jira step, read_issue / add_comment: a fixed issue key; otherwise asked when the run starts. */
  issue?: string
  /** Jira step, create_issue: the issue type; empty is Task. */
  issueType?: string
  /** Signal step (provider "signal"): static group ID or runtime expression (e.g. "{{ input.group_id }}"). */
  groupId?: string
  /** Signal step: direct recipient identifier. */
  recipient?: string
  /** Signal step: message template. */
  message?: string
  /** Signal step: files to attach, named relative to the server's SIGNAL_ATTACHMENTS_DIR folder. */
  attachments?: string[]
  /** Run workflow step: the saved workflow it runs. */
  uses?: string
  /** Run workflow step: the brief it gives that workflow; empty passes the parent's brief. */
  brief?: string
  /** In a run: the Run workflow step this step belongs to. Its ID is "<group>/<id>". */
  group?: string
}

/** Provider of steps that run a GitHub action with the GitHub CLI instead of an AI. */
export const GITHUB = 'github'

export type GitHubAction =
  | 'read_pull_request'
  | 'create_issue'
  | 'create_pull_request'
  | 'close_issue'
  | 'close_pull_request'

export type CloseReason = 'completed' | 'not planned'

/** GitHub actions in editor order. None merges or deletes. */
export const GITHUB_ACTIONS: { id: GitHubAction; label: string; short: string; writes: boolean }[] = [
  { id: 'read_pull_request', label: 'Read pull request', short: 'Read PR', writes: false },
  { id: 'create_issue', label: 'Create issue', short: 'Create issue', writes: true },
  { id: 'create_pull_request', label: 'Create pull request', short: 'Create PR', writes: true },
  { id: 'close_issue', label: 'Close issue', short: 'Close issue', writes: true },
  { id: 'close_pull_request', label: 'Close pull request', short: 'Close PR', writes: true },
]

/** True for a GitHub action that closes an issue or pull request by number. */
export function closesOnGitHub(action: string | undefined): boolean {
  return action === 'close_issue' || action === 'close_pull_request'
}

export function isGitHubStep(step: Step): boolean {
  return step.provider === GITHUB
}

/** Short label of a GitHub step's action, e.g. "Read PR". */
export function githubActionLabel(step: Pick<Step, 'action'>): string {
  return GITHUB_ACTIONS.find((action) => action.id === step.action)?.short ?? step.action ?? 'GitHub'
}

/** True for GitHub steps that create something on GitHub. */
export function writesToGitHub(step: Step): boolean {
  return isGitHubStep(step) && !!GITHUB_ACTIONS.find((action) => action.id === step.action)?.writes
}

/** True for a read_pull_request step whose number is asked when the run starts. */
export function asksForPullRequest(step: Step): boolean {
  return isGitHubStep(step) && step.action === 'read_pull_request' && !step.number
}

/** Provider of steps that read or write Jira through its REST API instead of an AI. */
export const JIRA = 'jira'

export type JiraAction = 'read_issue' | 'create_issue' | 'add_comment'

/** Jira actions in editor order. None transitions, edits or deletes. */
export const JIRA_ACTIONS: { id: JiraAction; label: string; short: string; writes: boolean }[] = [
  { id: 'read_issue', label: 'Read issue', short: 'Read issue', writes: false },
  { id: 'create_issue', label: 'Create issue', short: 'Create issue', writes: true },
  { id: 'add_comment', label: 'Add comment', short: 'Comment', writes: true },
]

export function isJiraStep(step: Pick<Step, 'provider'>): boolean {
  return step.provider === JIRA
}

/** Short label of a Jira step's action, e.g. "Read issue". */
export function jiraActionLabel(step: Pick<Step, 'action'>): string {
  return JIRA_ACTIONS.find((action) => action.id === step.action)?.short ?? step.action ?? 'Jira'
}

/** True for Jira steps that create something in Jira. */
export function writesToJira(step: Step): boolean {
  return isJiraStep(step) && !!JIRA_ACTIONS.find((action) => action.id === step.action)?.writes
}

/** True for a Jira step whose issue key is asked when the run starts. */
export function asksForJiraIssue(step: Step): boolean {
  return isJiraStep(step) && (step.action === 'read_issue' || step.action === 'add_comment') && !step.issue
}

/** True for a Jira create_issue step without a project of its own. */
export function needsJiraProject(step: Step): boolean {
  return isJiraStep(step) && step.action === 'create_issue' && !step.project
}

/** Provider of steps that send Signal notifications through an external signal-cli daemon. */
export const SIGNAL = 'signal'

export type SignalAction = 'send'

/** Signal actions in editor order. */
export const SIGNAL_ACTIONS: { id: SignalAction; label: string; short: string; writes: boolean }[] = [
  { id: 'send', label: 'Send message', short: 'Send message', writes: true },
]

export function isSignalStep(step: Pick<Step, 'provider'>): boolean {
  return step.provider === SIGNAL
}

/** Short label of a Signal step's action, e.g. "Send message". */
export function signalActionLabel(step: Pick<Step, 'action'>): string {
  return SIGNAL_ACTIONS.find((action) => action.id === step.action)?.short ?? step.action ?? 'Signal'
}

/** True for Signal steps that send a message. */
export function writesToSignal(step: Step): boolean {
  return isSignalStep(step) && !!SIGNAL_ACTIONS.find((action) => action.id === step.action)?.writes
}

/** The group_id placeholder that asks for the group when the run starts (same as leaving it empty). */
export const SIGNAL_GROUP_INPUT = '{{ input.group_id }}'

/**
 * Whether running a Signal step again could deliver its message twice: its
 * latest attempt sent it ("sent") or may have ("unknown"). Null otherwise,
 * including for previews, which send nothing.
 */
export function signalResendRisk(run: Pick<Run, 'steps' | 'attempts'>, stepId: string): 'sent' | 'unknown' | null {
  const index = run.steps.findIndex((step) => step.id === stepId)
  if (index < 0 || !isSignalStep(run.steps[index]!)) return null
  const latest = [...run.attempts].reverse().find((attempt) => attempt.step === index)
  if (!latest) return null
  if (latest.deliveryUnknown) return 'unknown'
  if (latest.state !== 'succeeded') return null
  try {
    const out = JSON.parse(latest.output) as { dryRun?: unknown }
    return out.dryRun === false ? 'sent' : null
  } catch {
    return null
  }
}

/** The confirmation shown before a Signal message may be sent a second time. */
export function signalResendWarning(stepId: string, risk: 'sent' | 'unknown'): string {
  const what = risk === 'sent' ? 'already sent its message' : 'may already have sent its message (delivery was not confirmed)'
  return `Signal step "${stepId}" ${what}. Retrying it can deliver the message a second time. Check the group first. Send it again?`
}

export type SignalDeliveryState = 'preview' | 'accepted' | 'failed' | 'unknown' | 'unavailable'

export interface SignalDeliverySummary {
  state: SignalDeliveryState
  label: string
  detail: string
  timestamp?: number
  target?: string
}

/**
 * Classifies the delivery outcome of a Signal step attempt so users can
 * distinguish preview, daemon-accepted, failed, unconfirmed (unknown), and
 * unavailable states without implying guaranteed recipient delivery.
 */
export function signalDeliveryOutcome(step: Pick<Step, 'provider'>, attempt: Attempt | undefined): SignalDeliverySummary | null {
  if (!isSignalStep(step) || !attempt) return null
  if (attempt.deliveryUnknown) {
    return {
      state: 'unknown',
      label: 'Delivery not confirmed',
      detail:
        'Delivery could not be confirmed: this Signal message may already have been sent. Check the group before retrying; retrying could send a duplicate message.',
    }
  }
  if (attempt.state === 'succeeded') {
    try {
      const out = JSON.parse(attempt.output) as {
        dryRun?: unknown
        timestamp?: unknown
        target?: unknown
        recipients?: unknown
        failed?: unknown
      }
      const target = typeof out.target === 'string' && out.target ? out.target : undefined
      const timestamp = typeof out.timestamp === 'number' && out.timestamp > 0 ? out.timestamp : undefined
      if (out.dryRun === true) {
        return {
          state: 'preview',
          label: 'Preview',
          detail: 'No message was sent. Live delivery requires live mode and explicit run confirmation.',
          target,
        }
      }
      if (out.dryRun === false) {
        const failed = typeof out.failed === 'number' && out.failed > 0 ? out.failed : 0
        const recipients = typeof out.recipients === 'number' && out.recipients > 0 ? out.recipients : 0
        if (failed > 0) {
          return {
            state: 'accepted',
            label: 'Partially delivered',
            detail: `Signal daemon accepted the message, but ${failed} of ${recipients || 'its'} recipients could not be sent to. It is not resent automatically; confirming a resend would send it to every recipient again.`,
            timestamp,
            target,
          }
        }
        return {
          state: 'accepted',
          label: 'Accepted by daemon',
          detail: 'Signal daemon accepted the message. Daemon acceptance does not guarantee receipt by every group member.',
          timestamp,
          target,
        }
      }
    } catch {
      return null
    }
    return null
  }
  if (attempt.state === 'failed') {
    if (/not configured|unavailable|unreachable|SIGNAL_CLI_URL|cannot reach|connection refused|not available/i.test(attempt.error)) {
      return {
        state: 'unavailable',
        label: 'Signal unavailable',
        detail: 'Signal configuration or daemon connection requires attention. No message was sent.',
      }
    }
    return {
      state: 'failed',
      label: 'Delivery failed',
      detail: 'Delivery failed before the Signal daemon accepted the message.',
    }
  }
  return null
}

/**
 * True when an HTTP 409 Conflict response from retrying a single Signal step
 * indicates that explicit resend confirmation (resendSignal=true) is required.
 */
export function isSignalResendConflict(error: unknown, step: Pick<Step, 'provider'> | undefined): boolean {
  if (!(error instanceof ApiError) || error.status !== 409 || !step || !isSignalStep(step)) return false
  return /confirm.*resend|already.*sent|deliver.*twice|resend/i.test(error.message)
}

/**
 * True when a groupId value is the run-start placeholder rather than a static group ID.
 * Matches the backend (entity.IsSignalGroupInput): only `{{ input.group_id }}` is accepted;
 * any other template is rejected when the workflow is saved.
 */
export function isSignalGroupTemplate(value: string | undefined): boolean {
  if (!value) return false
  return /^\{\{\s*input\.group_id\s*\}\}$/.test(value)
}

/** True for a Signal step whose target group must be selected when the run starts. */
export function asksForSignalGroup(step: Step): boolean {
  if (!isSignalStep(step)) return false
  if (step.action && step.action !== 'send') return false
  if (step.recipient?.trim()) return false
  const groupId = step.groupId?.trim() ?? ''
  return groupId === '' || isSignalGroupTemplate(groupId)
}

export interface EditableStep extends Step {
  prompt: string
  responseStructure?: string
  /** True when the step omits needs in YAML and so follows the step before it. */
  sequential?: boolean
}

export interface WorkflowDraft {
  chatId: string
  id: string
  yaml: string
  /** Automatic retries for steps that set none. */
  retries?: number
  onWarning?: OnWarning
  supervisor?: Supervisor
  steps: EditableStep[]
}

export type OnWarning = 'fail' | 'pass'

/** The AI that decides what to do when an agent step fails or warns. */
export interface Supervisor {
  /** Empty is claude. */
  provider?: string
  profile?: string
  model?: string
  effort?: string
  /** Decisions it may make for one step; empty is 2. */
  maxInterventions?: number
}

export interface Workflow {
  id: string
  version: number
  /** Automatic retries for steps that set none. */
  retries?: number
  /** What a warning does in steps that set no on_warning; empty is "fail". */
  onWarning?: OnWarning
  /** Set when the workflow turns its supervisor on for every run. */
  supervisor?: Supervisor
  steps: Step[]
  /** Steps a run executes, with Run workflow steps expanded; absent when the same as steps. */
  runSteps?: Step[]
}

/** The steps a run of workflow executes, including those of workflows it runs. */
export function runStepsOf(workflow: Workflow): Step[] {
  return workflow.runSteps ?? workflow.steps
}

export interface RunSummary {
  id: string
  /** Short name: the brief's start, later an AI-written title. Absent on older runs. */
  title?: string
  workflow: string
  state: RunState
  created: string
}

export interface LogEntry {
  time: string
  level: 'info' | 'warn' | 'error' | string
  message: string
}

export interface Attempt {
  step: number
  state: RunState
  output: string
  error: string
  startedAt?: string
  finishedAt?: string
  durationMs?: number
  logs?: LogEntry[]
  /** The change the user asked for when this attempt revised the step's output. */
  instruction?: string
  /** True when a Signal send failed ambiguously and delivery could not be confirmed. */
  deliveryUnknown?: boolean
}

/** How long a step usually takes: the median of its recent succeeded attempts. */
export interface StepEstimate {
  ms: number
  /** How many earlier attempts the estimate comes from. */
  samples: number
}

/** A temporary step the supervisor added to a run: step runs before for. */
export interface RunFix {
  step: string
  for: string
  reason?: string
  /** True once the step was saved into the workflow. */
  promoted?: boolean
}

/** What saving a run's fix steps into its workflow did. */
export interface FixPromotion {
  workflow: string
  promoted: string[]
  skipped: { step: string; reason: string }[]
}

export interface Run extends RunSummary {
  brief: string
  /** Local folder every step ran in, when one was chosen. */
  workspace?: string
  /** GitHub repository chosen for the run's GitHub steps. */
  githubRepo?: string
  /** Pull request numbers given at start, by GitHub step ID. */
  pullRequests?: Record<string, number>
  /** Jira project key chosen for the run's Jira steps that create issues. */
  jiraProject?: string
  /** Jira issue keys given at start, by Jira step ID. */
  jiraIssues?: Record<string, string>
  /** Signal group IDs given at start, by Signal step ID. */
  signalGroups?: Record<string, string>
  /** True when the run was started with explicit authorization for live Signal notifications. */
  signalAllowWrites?: boolean
  /** The supervisor of the run's failed or warning agent steps; absent when it has none. */
  supervisor?: Supervisor
  /** Opaque model identifier selected when creating the run. */
  selectedModelId?: string
  /** Effective model resolved for each workflow step, keyed by step ID. */
  effectiveModels?: Record<string, string>
  /** Live supervision session state for this run. */
  supervision?: Supervision
  /** Temporary steps the supervisor added to this run, each before the step it repairs. */
  fixes?: RunFix[]
  steps: Step[]
  attempts: Attempt[]
  /** Step IDs that cannot start because a step they need stopped without succeeding. */
  blocked: string[]
  /** Step IDs whose partial output Continue can pick up. */
  continuable: string[]
  /** Steps that succeeded on work that has since run again; Retry or Continue runs them again. */
  stale?: string[]
}

export interface ChatSummary {
  id: string
  provider: string
  title: string
  created: string
  updated: string
  /** Explicit associated run ID when a conversation is linked to a run. */
  runId?: string
  /** Opaque model identifier associated with this conversation, if any. */
  selectedModelId?: string
  /** Supervision policy metadata persisted on the chat, when configured. */
  supervision?: ChatSupervisionSummary
}

export interface Message {
  role: 'user' | 'assistant'
  content: string
  state: RunState
  error: string
  created: string
}

export interface Chat extends ChatSummary {
  /** True while the assistant reply is being generated. */
  pending: boolean
  messages: Message[]
}

export interface FolderList {
  /** Absolute path of the listed folder. */
  path: string
  /** Folder one level up; absent at the root. */
  parent?: string
  home: string
  folders: { name: string; path: string }[]
  /** True when the folder had too many subfolders to list them all. */
  truncated?: boolean
}

export interface ProviderStatus {
  id: string
  name: string
  kind: 'cli' | 'api' | 'local' | 'shell'
  description: string
  defaultConcurrency: number
  implemented: boolean
  capabilities: {
    streaming: boolean
    workspace: boolean
    sessionAuth: boolean
    resume: boolean
  }
  available: boolean
  version?: string
  status?: string
  error?: string
}

export interface IntegrationStatus {
  id: string
  name: string
  kind: string
  description: string
  implemented: boolean
  connected: boolean
  account?: string
  mode?: string
  error?: string
}

export interface ArtifactSummary {
  id: string
  runId: string
  workflow: string
  name: string
  contentType: string
  created: string
  downloadUrl: string
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    readonly code?: string,
    readonly requestId?: string,
    readonly details?: unknown,
  ) {
    super(message)
  }
}

let csrfToken: string | null = null

export function setCsrfToken(token: string | null): void {
  csrfToken = token && token.trim() ? token.trim() : null
}

export function getCsrfToken(): string | null {
  return csrfToken
}

type AuthFailureHandler = (error: ApiError, path: string) => void
let authFailureHandler: AuthFailureHandler | null = null

export function registerAuthFailureHandler(handler: AuthFailureHandler | null): void {
  authFailureHandler = handler
}

export async function apiRequest<T>(
  method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE',
  path: string,
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const isMutation = method !== 'GET'
  let headers: Record<string, string> | undefined
  if (body !== undefined || (isMutation && csrfToken)) {
    headers = {}
    if (body !== undefined) headers['Content-Type'] = 'application/json'
    if (isMutation && csrfToken) headers['X-CSRF-Token'] = csrfToken
  }
  const init: RequestInit = {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  }
  if (signal !== undefined) init.signal = signal

  const response = await fetch(`/api${path}`, init)
  if (!response.ok) {
    let message = response.statusText
    let code: string | undefined
    let requestId: string | undefined
    let details: unknown
    try {
      const parsed = (await response.json()) as Partial<APIError>
      if (typeof parsed.error === 'string' && parsed.error) message = parsed.error
      if (typeof parsed.code === 'string' && parsed.code) code = parsed.code
      if (typeof parsed.requestId === 'string' && parsed.requestId) requestId = parsed.requestId
      if (parsed.details !== undefined) details = parsed.details
    } catch {
      // Not a JSON error body; keep the status text.
    }
    const err = new ApiError(response.status, message, code, requestId, details)
    if (
      authFailureHandler &&
      ((response.status === 401 && code === 'SESSION_EXPIRED') ||
        (response.status === 403 && code === 'CSRF_INVALID'))
    ) {
      authFailureHandler(err, path)
    }
    throw err
  }
  if (response.status === 204) {
    return undefined as T
  }
  if (response.status === 202) {
    const text = await response.text()
    if (!text.trim()) return undefined as T
    return JSON.parse(text) as T
  }
  return (await response.json()) as T
}

const request = apiRequest

/** A skill or script in the user's library. */
export interface LibraryItem {
  name: string
  /** One line: tells the agent what it is for. */
  description: string
  /** Markdown instructions for a skill; source code for a script. */
  content: string
}

export type LibraryKind = 'skills' | 'scripts'

export interface AgentSetupDetect {
  os: string
  arch: string
  platform: 'macos' | 'windows' | 'linux'
  live: boolean
  checkedAt: string
  providers: ProviderStatus[]
}

export const api = {
  authMode: getAuthMode,
  login,
  logout,
  currentPrincipal: getCurrentPrincipal,
  completeAccountSetup,
  resetPassword,
  changePassword,
  ownSessions: listOwnSessions,
  revokeOwnSession,
  personalTokens: listPersonalTokens,
  createPersonalToken,
  revokePersonalToken,
  users: listUsers,
  createUser,
  user: getUser,
  updateUser,
  issuePasswordReset,
  revokeUserSessions,
  roles: getRoles,
  securityAudit: listSecurityAuditEvents,
  info: (signal?: AbortSignal) => request<Info>('GET', '/info', undefined, signal),
  models: (signal?: AbortSignal) => getModels(signal),
  modelPreference: (signal?: AbortSignal) => getModelPreference(signal),
  setModelPreference: (modelId: string, signal?: AbortSignal) => setModelPreference(modelId, signal),
  clearModelPreference: (signal?: AbortSignal) => clearModelPreference(signal),
  providers: () => request<ProviderStatus[]>('GET', '/providers'),
  detectAgentSetup: () => request<AgentSetupDetect>('GET', '/agent-setup/detect'),
  integrations: () => request<IntegrationStatus[]>('GET', '/integrations'),
  artifacts: () => request<ArtifactSummary[]>('GET', '/artifacts'),
  /** The user's skills or scripts, sorted by name. */
  library: (kind: LibraryKind) => request<LibraryItem[]>('GET', `/${kind}`),
  saveLibraryItem: (kind: LibraryKind, item: LibraryItem) =>
    request<LibraryItem>('PUT', `/${kind}/${encodeURIComponent(item.name)}`, {
      name: item.name,
      description: item.description,
      content: item.content,
    }),
  deleteLibraryItem: (kind: LibraryKind, name: string) =>
    request<void>('DELETE', `/${kind}/${encodeURIComponent(name)}`),
  workflows: () => request<Workflow[]>('GET', '/workflows'),
  workflow: (id: string) => request<Workflow>('GET', `/workflows/${encodeURIComponent(id)}`),
  createWorkflow: (yaml: string) => request<Workflow>('POST', '/workflows', { yaml }),
  draftWorkflow: (description: string, provider: string, currentYaml?: string, chatId?: string) =>
    request<WorkflowDraft>('POST', '/workflows/draft', { description, provider, currentYaml, chatId }),
  workflowDefinition: (id: string) =>
    request<{ yaml: string; retries?: number; onWarning?: OnWarning; supervisor?: Supervisor; steps: EditableStep[] }>(
      'GET',
      `/workflows/${encodeURIComponent(id)}/definition`,
    ),
  updateWorkflow: (id: string, yaml: string) =>
    request<Workflow>('PUT', `/workflows/${encodeURIComponent(id)}/definition`, { yaml }),
  deleteWorkflow: (id: string) => request<void>('DELETE', `/workflows/${encodeURIComponent(id)}`),
  runs: () => request<RunSummary[]>('GET', '/runs'),
  run: (id: string) => request<Run>('GET', `/runs/${encodeURIComponent(id)}`),
  /** Estimated duration of each step of a workflow, keyed by step ID, from its earlier runs. */
  estimates: (workflowId: string) =>
    request<{ steps: Record<string, StepEstimate> }>('GET', `/workflows/${encodeURIComponent(workflowId)}/estimates`),
  /** workspace is an optional absolute folder path that every step runs in. */
  startRun: (
    workflow: string,
    inputs: Record<string, string>,
    workspace?: string,
    github?: RunGitHub,
    jira?: RunJira,
    signal?: SignalRunInputs,
    profiles?: Record<string, string>,
    /** supervise: false turns the AI supervisor off for this run; modelId snapshots the chosen model. */
    options?: {
      supervise?: boolean
      modelId?: string
      chatId?: string
      supervisionConfigRevision?: number
      supervision?: SupervisionConfig
    },
  ) =>
    request<{
      id: string
      selectedModelId?: string
      effectiveModels?: Record<string, string>
      supervision?: Supervision
    }>('POST', '/runs', {
      workflow,
      inputs,
      workspace: workspace || undefined,
      githubRepo: github?.repo || undefined,
      githubAccount: github?.account || undefined,
      profiles: profiles && Object.keys(profiles).length ? profiles : undefined,
      pullRequests: github?.pullRequests && Object.keys(github.pullRequests).length ? github.pullRequests : undefined,
      jiraProject: jira?.project || undefined,
      jiraIssues: jira?.issues && Object.keys(jira.issues).length ? jira.issues : undefined,
      signalGroups:
        signal?.signalGroups && Object.keys(signal.signalGroups).length ? signal.signalGroups : undefined,
      signalAllowWrites: signal?.signalAllowWrites !== undefined ? signal.signalAllowWrites : undefined,
      ...(options?.modelId ? { modelId: options.modelId } : {}),
      ...(options?.chatId ? { chatId: options.chatId } : {}),
      ...(options?.supervisionConfigRevision !== undefined
        ? { supervisionConfigRevision: options.supervisionConfigRevision }
        : {}),
      ...(options?.supervision ? { supervision: options.supervision } : {}),
      supervise: options?.supervise,
    }),
  /** Signal daemon configuration and reachability status. */
  signalStatus: () => request<SignalStatus>('GET', '/integrations/signal/status'),
  /** Eligible Signal groups for the configured daemon account, sorted by name. */
  signalGroups: () => request<SignalGroup[]>('GET', '/integrations/signal/groups'),
  /** Preview or send a predefined Signal test message to an eligible group. */
  signalTest: (body: SignalTestRequest) =>
    request<SignalTestResult>('POST', '/integrations/signal/test', {
      groupId: body.groupId,
      allowWrites: body.allowWrites ?? false,
    }),
  /** The Jira user the app's credentials belong to. Fails with 503 when Jira is not connected. */
  jiraAccount: () => request<{ name: string; site: string }>('GET', '/jira/account'),
  /** Projects the Jira user can see, sorted by key. */
  jiraProjects: () => request<{ key: string; name: string }[]>('GET', '/jira/projects'),
  /** The signed-in GitHub CLI user. Fails with 503 when gh is missing or signed out. */
  githubAccount: () => request<{ login: string }>('GET', '/github/account'),
  /** Every gh account signed in on this machine for github.com; active is the one gh uses by default. */
  githubAccounts: () => request<GitHubAccount[]>('GET', '/github/accounts'),
  /** The signed-in user, then their organizations; with account, as that gh account. */
  githubOwners: (account?: string) =>
    request<string[]>('GET', `/github/owners${account ? `?account=${encodeURIComponent(account)}` : ''}`),
  githubRepos: (owner: string, query: string, page: number, account?: string) =>
    request<RepositoryPage>(
      'GET',
      `/github/repos?${new URLSearchParams({ owner, q: query, page: String(page), ...(account ? { account } : {}) }).toString()}`,
    ),
  /** Provider profiles (accounts), sorted by provider and name. */
  profiles: () => request<ProviderProfile[]>('GET', '/profiles'),
  /** Create or replace a profile. */
  saveProfile: (profile: ProviderProfile) =>
    request<ProviderProfile>(
      'PUT',
      `/profiles/${encodeURIComponent(profile.provider)}/${encodeURIComponent(profile.name)}`,
      profile,
    ),
  deleteProfile: (provider: string, name: string) =>
    request<void>('DELETE', `/profiles/${encodeURIComponent(provider)}/${encodeURIComponent(name)}`),
  /** Whether the provider's CLI is signed in under a profile. */
  profileStatus: (provider: string, name: string) =>
    request<ProfileStatus>('GET', `/profiles/${encodeURIComponent(provider)}/${encodeURIComponent(name)}/status`),
  /** Open pull requests of repo, to suggest a number. */
  githubPulls: (repo: string) =>
    request<PullRequestSummary[]>('GET', `/github/pulls?repo=${encodeURIComponent(repo)}`),
  /** Subfolders of path (the home folder by default), for the workspace picker. */
  folders: (path?: string) =>
    request<FolderList>('GET', `/folders${path ? `?path=${encodeURIComponent(path)}` : ''}`),
  cancelRun: (id: string) => request<void>('POST', `/runs/${encodeURIComponent(id)}/cancel`),
  /** Stop every running step but keep the run resumable (sessions and files are kept). */
  pauseRun: (id: string) => request<void>('POST', `/runs/${encodeURIComponent(id)}/pause`),
  /** Pick a paused run up again: stopped steps resume their sessions, the rest run as usual. */
  resumeRun: (id: string) => request<void>('POST', `/runs/${encodeURIComponent(id)}/resume`),
  /** Retry every unfinished step, or with step, only that step and the steps that need it. */
  /**
   * Retry the run, or one step and what needs it. resendSignal confirms
   * sending a Signal message again that was, or may have been, delivered.
   */
  retryRun: (id: string, step?: string, resendSignal = false) =>
    request<void>(
      'POST',
      `/runs/${encodeURIComponent(id)}/retry${step ? `?step=${encodeURIComponent(step)}${resendSignal ? '&resendSignal=true' : ''}` : ''}`,
    ),
  /**
   * Finish a stopped step from its partial output instead of starting it over.
   * Without step, every step with partial output continues.
   */
  continueRun: (id: string, step?: string) =>
    request<void>(
      'POST',
      `/runs/${encodeURIComponent(id)}/continue${step ? `?step=${encodeURIComponent(step)}` : ''}`,
    ),
  /**
   * Save the fix steps the supervisor added to a stopped run into the
   * workflow the run came from, each before the step it repaired.
   */
  promoteRunFixes: (id: string) =>
    request<FixPromotion>('POST', `/runs/${encodeURIComponent(id)}/fixes/promote`),
  /**
   * Ask a succeeded agent step to change its output as message says; the
   * steps that need it run again after it.
   */
  reviseStep: (id: string, step: string, message: string) =>
    request<void>('POST', `/runs/${encodeURIComponent(id)}/revise`, { step, message }),
  supervision: (id: string, signal?: AbortSignal) => getSupervision(id, signal),
  superviseRun: (id: string, policyOrSignal?: SuperviseRunPolicyOptions | AbortSignal, signal?: AbortSignal) =>
    superviseRun(id, policyOrSignal, signal),
  retrySupervision: (id: string, expectedRevision: number, signal?: AbortSignal) =>
    retrySupervision(id, expectedRevision, signal),
  chatSupervision: (chatId: string, signal?: AbortSignal): Promise<ChatSupervisionPolicy> =>
    getChatSupervision(chatId, signal),
  updateChatSupervision: (
    chatId: string,
    config: SupervisionConfig,
    expectedRevision: number,
    signal?: AbortSignal,
  ): Promise<ChatSupervisionPolicy> => updateChatSupervision(chatId, config, expectedRevision, signal),
  validateSupervision: (
    config: Partial<SupervisionConfig>,
    workflowId?: string,
    signal?: AbortSignal,
  ): Promise<ValidationResult> => validateSupervisionConfig(config, workflowId, signal),
  supervisedExecution: (runId: string, signal?: AbortSignal): Promise<SupervisedExecution> =>
    getSupervisedExecution(runId, signal),
  supervisorDecisions: (
    runId: string,
    params?: { limit?: number; cursor?: string },
    signal?: AbortSignal,
  ): Promise<DecisionHistoryPage> => getSupervisorDecisions(runId, params, signal),
  submitExecutionCommand: (
    runId: string,
    commandRequest: SupervisionCommandRequest,
    signal?: AbortSignal,
  ): Promise<SupervisionCommandResponse> => submitExecutionCommand(runId, commandRequest, signal),
  watchRun: (id: string, handlers: WatchHandlers<Run>) => watch(`/runs/${encodeURIComponent(id)}/events`, handlers),
  exportUrl: (id: string) => `/api/runs/${encodeURIComponent(id)}/export`,
  chats: () => request<ChatSummary[]>('GET', '/chats'),
  chat: (id: string) => request<Chat>('GET', `/chats/${encodeURIComponent(id)}`),
  watchChat: (id: string, handlers: WatchHandlers<Chat>) => watch(`/chats/${encodeURIComponent(id)}/events`, handlers),
  // Omitting supervision preserves the existing chat creation contract.
  createChat: (provider: string, content: string, supervision?: SupervisionConfig) =>
    request<{
      id: string
      provider?: string
      runId?: string | null
      supervision?: ChatSupervisionSummary
    }>('POST', '/chats', {
      provider,
      content,
      ...(supervision?.enabled ? { supervision } : {}),
    }),
  sendMessage: (id: string, content: string) =>
    request<void>('POST', `/chats/${encodeURIComponent(id)}/messages`, { content }),
  cancelReply: (id: string) => request<void>('POST', `/chats/${encodeURIComponent(id)}/cancel`),
  /** Links the chat to an existing run, so the chat can show and supervise it. */
  linkChatRun: (id: string, runId: string) =>
    apiRequest<Chat>('PUT', `/chats/${encodeURIComponent(id)}/run`, { runId }),
  unlinkChatRun: (id: string) => apiRequest<Chat>('DELETE', `/chats/${encodeURIComponent(id)}/run`),
}

export interface RunJira {
  /** Project key for Jira steps that create issues without a project of their own. */
  project?: string
  /** Issue keys by Jira step ID. */
  issues?: Record<string, string>
}

export interface GitHubAccount {
  login: string
  /** True for the account gh uses when none is chosen. */
  active?: boolean
}

export interface ProviderProfile {
  provider: string
  name: string
  /** The CLI's config folder for this account (CLAUDE_CONFIG_DIR, CODEX_HOME). */
  configDir?: string
  /** More variables for the CLI. */
  env?: Record<string, string>
}

export interface ProfileStatus {
  available: boolean
  status?: string
  error?: string
  /** Command to run in a terminal to sign this profile in. */
  signIn?: string
}

export interface RunGitHub {
  /** The gh account (login) the run uses; empty uses gh's active account. */
  account?: string
  /** "owner/name" for GitHub steps without a repository of their own. */
  repo?: string
  /** Pull request numbers by GitHub step ID. */
  pullRequests?: Record<string, number>
}

export interface SignalStatus {
  configured: boolean
  reachable: boolean
  account: string
  liveWritesEnabled: boolean
}

export interface SignalGroup {
  id: string
  name: string
}

export interface SignalTestRequest {
  groupId: string
  allowWrites?: boolean
}

export interface SignalTestResult {
  timestamp: number
  target: string
  dryRun: boolean
}

export interface SignalRunInputs {
  signalGroups?: Record<string, string>
  signalAllowWrites?: boolean
}

export interface Repository {
  fullName: string
  description: string
  private: boolean
  updated: string
}

export interface RepositoryPage {
  repositories: Repository[]
  /** Repositories matching the search, across all pages. */
  total: number
  page: number
  pageSize: number
}

export interface PullRequestSummary {
  number: number
  title: string
  author: string
  draft: boolean
  updated: string
}

export interface WatchHandlers<T> {
  /** The full item: sent first, and again after every change. */
  snapshot: (value: T) => void
  /**
   * New text for an item being generated: for a run, the running attempt at
   * index attempt (parallel steps stream at once); for a chat, the pending reply.
   */
  text: (text: string, attempt?: number) => void
  /** The stream is gone for good (for example an old server); poll instead. */
  failed: () => void
  /** Live supervision update pushed over the run SSE stream (`supervision.updated`). */
  supervision?: (value: Supervision) => void
  /** Live supervised execution and decision updates pushed over the run SSE stream. */
  supervisionEvent?: (type: SupervisionSSEEventType, envelope: SupervisionEventEnvelope) => void
  /** Live identity/authorization updates pushed over an SSE stream. */
  identityEvent?: (event: IdentitySSEEvent) => void
  /** Invoked when EventSource enters a transient disconnect state. */
  disconnected?: () => void
  /** Invoked when EventSource reconnects after a disconnect so the view can reconcile state. */
  reconnect?: () => void
}

const SUPERVISION_SSE_EVENTS: SupervisionSSEEventType[] = [
  'supervision.execution.updated',
  'supervision.decision.created',
  'supervision.decision.updated',
  'supervision.retry.scheduled',
  'supervision.intervention.required',
  'supervision.intervention.resolved',
]

const IDENTITY_SSE_EVENTS: IdentitySSEEventType[] = [
  'identity.permissions.updated',
  'identity.session.revoked',
  'identity.account.disabled',
]

type IdentityEventListener = (event: IdentitySSEEvent) => void
const identityListeners = new Set<IdentityEventListener>()
const activeEventSources = new Set<EventSource>()

export function subscribeIdentityEvents(listener: IdentityEventListener): () => void {
  identityListeners.add(listener)
  return () => {
    identityListeners.delete(listener)
  }
}

export function closeAllEventSources(): void {
  for (const source of Array.from(activeEventSources)) {
    try {
      source.close()
    } catch {
      // Ignore close errors.
    }
    activeEventSources.delete(source)
  }
}

/**
 * Follows a server-sent event stream. EventSource reconnects by itself after
 * a dropped connection and the server starts again with a snapshot. Returns a
 * function that closes the stream.
 */
function watch<T>(path: string, handlers: WatchHandlers<T>): () => void {
  const source = new EventSource(`/api${path}`)
  activeEventSources.add(source)
  let sawDisconnect = false
  source.addEventListener('open', () => {
    if (sawDisconnect) {
      sawDisconnect = false
      handlers.reconnect?.()
    }
  })
  source.addEventListener('snapshot', (event) => {
    handlers.snapshot(JSON.parse((event as MessageEvent<string>).data) as T)
  })
  source.addEventListener('text', (event) => {
    const data = JSON.parse((event as MessageEvent<string>).data) as { text: string; attempt?: number }
    handlers.text(data.text, data.attempt)
  })
  source.addEventListener('supervision.updated', (event) => {
    if (!handlers.supervision) return
    handlers.supervision(JSON.parse((event as MessageEvent<string>).data) as Supervision)
  })
  for (const eventType of SUPERVISION_SSE_EVENTS) {
    source.addEventListener(eventType, (event) => {
      if (!handlers.supervisionEvent) return
      try {
        const envelope = JSON.parse((event as MessageEvent<string>).data) as SupervisionEventEnvelope
        handlers.supervisionEvent(eventType, envelope)
      } catch {
        // Ignore malformed SSE payloads rather than breaking the stream.
      }
    })
  }
  for (const eventType of IDENTITY_SSE_EVENTS) {
    source.addEventListener(eventType, (event) => {
      let parsed: Record<string, unknown> = {}
      try {
        const raw = (event as MessageEvent<string>).data
        if (raw) parsed = JSON.parse(raw) as Record<string, unknown>
      } catch {
        // Ignore malformed payload body; event type itself is authoritative.
      }
      const identityEvent: IdentitySSEEvent = {
        type: eventType,
        eventId: typeof parsed.eventId === 'string' ? parsed.eventId : undefined,
        userId: typeof parsed.userId === 'string' ? parsed.userId : undefined,
        reason: typeof parsed.reason === 'string' ? parsed.reason : undefined,
        occurredAt: typeof parsed.occurredAt === 'string' ? parsed.occurredAt : undefined,
        data: parsed,
      }
      if (eventType === 'identity.session.revoked' || eventType === 'identity.account.disabled') {
        activeEventSources.delete(source)
        source.close()
      }
      handlers.identityEvent?.(identityEvent)
      for (const listener of identityListeners) {
        listener(identityEvent)
      }
    })
  }
  source.addEventListener('error', () => {
    // CLOSED means the browser gave up (an HTTP error, not a dropped connection).
    if (source.readyState === EventSource.CLOSED) {
      activeEventSources.delete(source)
      handlers.failed()
    } else {
      sawDisconnect = true
      handlers.disconnected?.()
    }
  })
  return () => {
    activeEventSources.delete(source)
    source.close()
  }
}

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}
