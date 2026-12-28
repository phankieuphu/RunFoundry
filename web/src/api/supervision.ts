import { apiRequest } from './client'
import type { AuditActor } from './auth'

export type SupervisionStatus =
  | 'inactive'
  | 'starting'
  | 'active'
  | 'waiting_for_user'
  | 'completed'
  | 'failed'

export interface Supervision {
  runId: string
  sessionId: string | null
  status: SupervisionStatus
  eligible: boolean
  reason: string | null
  revision: number
  updatedAt: string | null
  errorCode?: string
}

export interface SupervisionRetryRequest {
  expectedRevision: number
}

// ---------------------------------------------------------------------------
// Supervised execution, configuration, rules, interventions & decision models
// (Shared API Contract — Section 4)
// ---------------------------------------------------------------------------

export type ExecutionStatus =
  | 'pending'
  | 'running'
  | 'retrying'
  | 'waiting'
  | 'paused'
  | 'stopped'
  | 'completed'
  | 'failed'

export type SupervisorAction =
  | 'retry'
  | 'fix_and_retry'
  | 'continue'
  | 'wait'
  | 'pause'
  | 'stop'

export type LoopBodyActionType = SupervisorAction | 'refreshChecks'

export type ExecutionCommand =
  | 'stop'
  | 'continue'
  | 'retry'
  | 'resume'
  | 'resolve'

export type BackoffStrategy = 'fixed' | 'linear' | 'exponential'

export type DecisionMode = 'rules' | 'hybrid'

export type DecisionSource = 'rule' | 'default' | 'ai' | 'human' | 'safety'

export type DecisionOutcome = 'pending' | 'succeeded' | 'failed' | 'blocked'

export type ComparisonOperator =
  | 'eq'
  | 'ne'
  | 'gt'
  | 'gte'
  | 'lt'
  | 'lte'
  | 'contains'
  | 'startsWith'
  | 'endsWith'
  | 'in'
  | 'exists'

export interface ConditionLeaf {
  field: string
  operator: ComparisonOperator
  value?: unknown
}

export interface ConditionAllGroup {
  all: ConditionExpression[]
}

export interface ConditionAnyGroup {
  any: ConditionExpression[]
}

export interface ConditionNotGroup {
  not: ConditionExpression
}

export type ConditionGroup = ConditionAllGroup | ConditionAnyGroup | ConditionNotGroup

export type ConditionExpression = ConditionLeaf | ConditionGroup

// The backend accepts only action and seconds (seconds only for wait).
export interface RuleAction {
  action: LoopBodyActionType
  seconds?: number
}

export interface ElseIfBranch {
  condition: ConditionExpression
  then: RuleAction[]
}

/**
 * When a rule is evaluated: 'failure' (the default) decides how to recover
 * from a failed step; 'success' runs after each step succeeds and may only
 * stop, pause or continue.
 */
export type RuleTrigger = 'failure' | 'success'

export interface ConditionalRule {
  id: string
  type: 'if'
  on?: RuleTrigger
  condition: ConditionExpression
  then: RuleAction[]
  elseIf?: ElseIfBranch[]
  else?: RuleAction[]
}

export interface WhileLoopRule {
  id: string
  type: 'while'
  condition: ConditionExpression
  maxIterations: number
  timeoutSeconds: number
  body: RuleAction[]
}

export type SupervisionRule = ConditionalRule | WhileLoopRule

export interface RetryPolicy {
  maxRetries: number
  initialDelaySeconds: number
  maxDelaySeconds: number
  backoff: BackoffStrategy
  eligibleErrors: string[]
  fallback: 'pause' | 'stop'
}

export interface ExecutionLimits {
  maxLoopIterations: number
  executionTimeoutSeconds: number
  interventionTimeoutSeconds: number
}

export interface SupervisionConfig {
  schemaVersion: 1
  enabled: boolean
  instructions: string
  decisionMode: DecisionMode
  rules: SupervisionRule[]
  retryPolicy: RetryPolicy
  limits: ExecutionLimits
  requestedCapabilities: string[]
}

export interface ChatSupervisionSummary {
  enabled: boolean
  configId?: string
  revision?: number
}

export interface ChatSupervisionPolicy {
  chatId: string
  configId: string
  revision: number
  config: SupervisionConfig
  createdBy?: string
  createdAt?: string
}

export interface Intervention {
  id: string
  reason: string
  message: string
  details?: Record<string, unknown>
  availableResolutions: string[]
  deadlineAt: string | null
}

export interface SupervisedExecution {
  runId: string
  status: ExecutionStatus
  revision: number
  currentStepId: string | null
  retryCount: number
  loopIteration: number
  nextAttemptAt: string | null
  allowedCommands: ExecutionCommand[]
  intervention: Intervention | null
  updatedAt: string
}

export interface SupervisorDecision {
  id: string
  runId: string
  stepId: string | null
  action: SupervisorAction
  source: DecisionSource
  explanation: string
  errorCategory: string | null
  outcome: DecisionOutcome
  createdAt: string
  actor?: AuditActor | null
  initiatedBy?: AuditActor | null
}

export interface DecisionHistoryPage {
  items: SupervisorDecision[]
  nextCursor: string | null
}

export interface SupervisionCommandRequest {
  command: ExecutionCommand
  stepId?: string
  expectedRevision: number
  requestId: string
  reason?: string
  interventionId?: string
  resolution?: string
}

export interface SupervisionCommandResponse {
  accepted: boolean
  requestId: string
  execution: SupervisedExecution
}

export interface ValidationIssue {
  path: string
  code: string
  message: string
}

export interface ValidationResult {
  valid: boolean
  errors: ValidationIssue[]
  warnings: ValidationIssue[]
}

export interface SuperviseRunPolicyOptions {
  config?: SupervisionConfig
  chatId?: string
  supervisionConfigRevision?: number
}

export interface SupervisionEventEnvelope<T = unknown> {
  eventId: string
  runId: string
  revision: number
  occurredAt: string
  data: T
}

export type SupervisionSSEEventType =
  | 'supervision.execution.updated'
  | 'supervision.decision.created'
  | 'supervision.decision.updated'
  | 'supervision.retry.scheduled'
  | 'supervision.intervention.required'
  | 'supervision.intervention.resolved'

// ---------------------------------------------------------------------------
// Defaults & Metadata Catalogs (Sections 1.2, 3.5, 3.8)
// ---------------------------------------------------------------------------

export const DEFAULT_ELIGIBLE_ERRORS: string[] = [
  'network_timeout',
  'rate_limited',
  'server_error',
]

export const DEFAULT_RETRY_POLICY: RetryPolicy = {
  maxRetries: 3,
  initialDelaySeconds: 5,
  maxDelaySeconds: 300,
  backoff: 'exponential',
  eligibleErrors: [...DEFAULT_ELIGIBLE_ERRORS],
  fallback: 'pause',
}

export const DEFAULT_EXECUTION_LIMITS: ExecutionLimits = {
  maxLoopIterations: 100,
  executionTimeoutSeconds: 3600,
  interventionTimeoutSeconds: 86400,
}

export function createDefaultSupervisionConfig(enabled = false): SupervisionConfig {
  return {
    schemaVersion: 1,
    enabled,
    instructions: '',
    decisionMode: 'hybrid',
    rules: [],
    retryPolicy: {
      ...DEFAULT_RETRY_POLICY,
      eligibleErrors: [...DEFAULT_RETRY_POLICY.eligibleErrors],
    },
    limits: { ...DEFAULT_EXECUTION_LIMITS },
    requestedCapabilities: [],
  }
}

export function cloneSupervisionConfig(config: SupervisionConfig): SupervisionConfig {
  return JSON.parse(JSON.stringify(config)) as SupervisionConfig
}

export interface FailureCategoryMeta {
  id: string
  label: string
  description: string
  defaultRetryable: boolean
}

export const FAILURE_CATEGORIES: FailureCategoryMeta[] = [
  { id: 'network_timeout', label: 'Network timeout', description: 'Provider or network request timed out', defaultRetryable: true },
  { id: 'rate_limited', label: 'Rate limited', description: 'Provider API rate limit reached', defaultRetryable: true },
  { id: 'server_error', label: 'Server error', description: 'Transient 5xx provider failure', defaultRetryable: true },
  { id: 'pr_already_exists', label: 'PR already exists', description: 'A matching pull request already exists', defaultRetryable: false },
  { id: 'no_changes', label: 'No changes', description: 'No diff to commit or open a PR with', defaultRetryable: false },
  { id: 'invalid_pr_metadata', label: 'Invalid PR metadata', description: 'PR title, body, or labels rejected', defaultRetryable: false },
  { id: 'merge_conflict', label: 'Merge conflict', description: 'Branch has conflicts with target', defaultRetryable: false },
  { id: 'ci_pending', label: 'CI pending', description: 'Required CI checks are still running', defaultRetryable: false },
  { id: 'ci_failed', label: 'CI failed', description: 'One or more required CI checks failed', defaultRetryable: false },
  { id: 'approval_required', label: 'Approval required', description: 'Missing required pull request review', defaultRetryable: false },
  { id: 'permission_denied', label: 'Permission denied', description: 'Missing repository or workflow permissions', defaultRetryable: false },
  { id: 'branch_protection', label: 'Branch protection', description: 'Blocked by protected branch rules', defaultRetryable: false },
  { id: 'already_merged', label: 'Already merged', description: 'Pull request was already merged', defaultRetryable: false },
  { id: 'retry_exhausted', label: 'Retry exhausted', description: 'Automatic retry budget exhausted', defaultRetryable: false },
  { id: 'unknown', label: 'Unknown failure', description: 'Unclassified failure requiring review', defaultRetryable: false },
]

const INTERVENTION_REASON_LABELS: Record<string, string> = {
  authorization_revoked: 'Authorization revoked',
  remediation_authorization_required: 'Corrective authorization required',
}

export function formatFailureCategory(category: string | null | undefined): string {
  if (!category) return ''
  return (
    FAILURE_CATEGORIES.find((c) => c.id === category)?.label ??
    INTERVENTION_REASON_LABELS[category] ??
    category.replace(/_/g, ' ')
  )
}

export interface CapabilityMeta {
  id: string
  label: string
  description: string
}

// IDs must match the backend's known capabilities (entity.Capability*). The
// backend grants them independently; conflict_resolution is never granted.
export const REQUESTABLE_CAPABILITIES: CapabilityMeta[] = [
  {
    id: 'metadata_fix',
    label: 'Fix pull request metadata',
    description: 'Allow correcting rejected PR or issue title and body text during recovery.',
  },
  {
    id: 'auto_fix',
    label: 'Authorized code fixes',
    description: 'Request permission to apply constrained automated fixes for failed checks (enforced by server safety guard).',
  },
]

export type ConditionFieldType = 'string' | 'number' | 'boolean' | 'enum' | 'list'

export interface ConditionFieldMeta {
  id: string
  label: string
  type: ConditionFieldType
  options?: { value: string; label: string }[]
}

export const CONDITION_FIELDS: ConditionFieldMeta[] = [
  {
    id: 'error.category',
    label: 'Error category',
    type: 'enum',
    options: FAILURE_CATEGORIES.map((c) => ({ value: c.id, label: c.label })),
  },
  { id: 'error.message', label: 'Error message', type: 'string' },
  { id: 'step.id', label: 'Step ID', type: 'string' },
  {
    id: 'step.status',
    label: 'Step status',
    type: 'enum',
    // Attempt states reported by the backend (entity.State).
    options: [
      { value: 'running', label: 'Running' },
      { value: 'succeeded', label: 'Succeeded' },
      { value: 'failed', label: 'Failed' },
      { value: 'canceled', label: 'Canceled' },
      { value: 'interrupted', label: 'Interrupted' },
      { value: 'paused', label: 'Paused' },
    ],
  },
  { id: 'step.output', label: 'Step output', type: 'string' },
  { id: 'step.required', label: 'Step required', type: 'boolean' },
  { id: 'retry.count', label: 'Retry count', type: 'number' },
  { id: 'retry.max', label: 'Retry max', type: 'number' },
  { id: 'loop.iteration', label: 'Loop iteration', type: 'number' },
  {
    id: 'pr.status',
    label: 'PR status',
    type: 'enum',
    options: [
      { value: 'open', label: 'Open' },
      { value: 'closed', label: 'Closed' },
      { value: 'merged', label: 'Merged' },
    ],
  },
  { id: 'pr.number', label: 'PR number', type: 'number' },
  {
    id: 'pr.reviewDecision',
    label: 'PR review decision',
    type: 'enum',
    options: [
      { value: 'APPROVED', label: 'Approved' },
      { value: 'CHANGES_REQUESTED', label: 'Changes requested' },
      { value: 'REVIEW_REQUIRED', label: 'Review required' },
    ],
  },
  { id: 'pr.mergeable', label: 'PR mergeable', type: 'boolean' },
  { id: 'pr.merged', label: 'PR merged', type: 'boolean' },
  {
    id: 'ci.status',
    label: 'CI status',
    type: 'enum',
    options: [
      // Reduced check states reported by the backend (entity.CI*).
      { value: 'pending', label: 'Pending' },
      { value: 'success', label: 'Passed' },
      { value: 'failure', label: 'Failed' },
      { value: 'none', label: 'No checks' },
    ],
  },
  // A list of failed check names.
  { id: 'ci.failedChecks', label: 'CI failed checks', type: 'list' },
]

export const OPERATORS_BY_TYPE: Record<ConditionFieldType, { id: ComparisonOperator; label: string }[]> = {
  enum: [
    { id: 'eq', label: 'equals' },
    { id: 'ne', label: 'does not equal' },
    { id: 'in', label: 'is one of' },
    { id: 'exists', label: 'exists' },
  ],
  string: [
    { id: 'eq', label: 'equals' },
    { id: 'ne', label: 'does not equal' },
    { id: 'contains', label: 'contains' },
    { id: 'startsWith', label: 'starts with' },
    { id: 'endsWith', label: 'ends with' },
    { id: 'in', label: 'is one of' },
    { id: 'exists', label: 'exists' },
  ],
  number: [
    { id: 'eq', label: 'equals' },
    { id: 'ne', label: 'does not equal' },
    { id: 'lt', label: 'is less than' },
    { id: 'lte', label: 'is at most' },
    { id: 'gt', label: 'is greater than' },
    { id: 'gte', label: 'is at least' },
    { id: 'exists', label: 'exists' },
  ],
  boolean: [
    { id: 'eq', label: 'is' },
    { id: 'ne', label: 'is not' },
    { id: 'exists', label: 'exists' },
  ],
  list: [
    { id: 'contains', label: 'contains' },
    { id: 'exists', label: 'exists' },
  ],
}

export const SUPERVISOR_ACTION_OPTIONS: { id: SupervisorAction; label: string }[] = [
  { id: 'retry', label: 'Retry' },
  { id: 'fix_and_retry', label: 'Fix and retry' },
  { id: 'continue', label: 'Continue' },
  { id: 'wait', label: 'Wait' },
  { id: 'pause', label: 'Request human intervention' },
  { id: 'stop', label: 'Stop' },
]

export const LOOP_ACTION_OPTIONS: { id: LoopBodyActionType; label: string }[] = [
  { id: 'wait', label: 'Wait' },
  { id: 'refreshChecks', label: 'Refresh CI checks' },
  { id: 'retry', label: 'Retry' },
  { id: 'continue', label: 'Continue iteration' },
  { id: 'pause', label: 'Request human intervention' },
  { id: 'stop', label: 'Stop workflow' },
]

export function isConditionLeaf(expr: ConditionExpression): expr is ConditionLeaf {
  return 'field' in expr
}

export function isConditionAll(expr: ConditionExpression): expr is ConditionAllGroup {
  return 'all' in expr
}

export function isConditionAny(expr: ConditionExpression): expr is ConditionAnyGroup {
  return 'any' in expr
}

export function isConditionNot(expr: ConditionExpression): expr is ConditionNotGroup {
  return 'not' in expr
}

export function formatConditionPreview(expr: ConditionExpression): string {
  if (isConditionLeaf(expr)) {
    const fieldMeta = CONDITION_FIELDS.find((f) => f.id === expr.field)
    const fieldLabel = fieldMeta?.label ?? expr.field
    if (expr.operator === 'exists') return `${fieldLabel} exists`
    const opLabel =
      OPERATORS_BY_TYPE[fieldMeta?.type ?? 'string'].find((o) => o.id === expr.operator)?.label ?? expr.operator
    const val = Array.isArray(expr.value)
      ? `[${expr.value.join(', ')}]`
      : typeof expr.value === 'boolean'
        ? expr.value
          ? 'true'
          : 'false'
        : String(expr.value ?? '')
    return `${fieldLabel} ${opLabel} ${val}`
  }
  if (isConditionAll(expr)) {
    return `(${expr.all.map(formatConditionPreview).join(' AND ')})`
  }
  if (isConditionAny(expr)) {
    return `(${expr.any.map(formatConditionPreview).join(' OR ')})`
  }
  return `NOT (${formatConditionPreview(expr.not)})`
}

export function formatActionLabel(action: RuleAction): string {
  const base =
    LOOP_ACTION_OPTIONS.find((o) => o.id === action.action)?.label ??
    SUPERVISOR_ACTION_OPTIONS.find((o) => o.id === action.action)?.label ??
    action.action
  if (action.action === 'wait' && typeof action.seconds === 'number' && action.seconds > 0) {
    return `${base} ${action.seconds}s`
  }
  return base
}

let ruleSeq = 0
export function createRuleId(prefix = 'rule'): string {
  ruleSeq += 1
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return `${prefix}-${crypto.randomUUID().slice(0, 8)}`
  }
  return `${prefix}-${Date.now().toString(36)}-${ruleSeq}`
}

export function createCommandRequestId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `req-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`
}

/**
 * Lightweight client-side validation mirroring the contract constraints before
 * sending drafts to POST /api/supervision/validate or chat/run creation.
 */
export function validateSupervisionConfigLocally(
  config: SupervisionConfig,
  workflowStepIds?: string[],
): ValidationResult {
  const errors: ValidationIssue[] = []
  const warnings: ValidationIssue[] = []

  if (!Number.isInteger(config.retryPolicy.maxRetries) || config.retryPolicy.maxRetries < 0 || config.retryPolicy.maxRetries > 10) {
    errors.push({
      path: 'retryPolicy.maxRetries',
      code: 'INVALID_POLICY',
      message: 'Automatic retries must be an integer between 0 and 10.',
    })
  }
  if (!Number.isFinite(config.retryPolicy.initialDelaySeconds) || config.retryPolicy.initialDelaySeconds < 0) {
    errors.push({
      path: 'retryPolicy.initialDelaySeconds',
      code: 'INVALID_POLICY',
      message: 'Initial delay cannot be negative.',
    })
  }
  if (
    !Number.isFinite(config.retryPolicy.maxDelaySeconds) ||
    config.retryPolicy.maxDelaySeconds < config.retryPolicy.initialDelaySeconds
  ) {
    errors.push({
      path: 'retryPolicy.maxDelaySeconds',
      code: 'INVALID_POLICY',
      message: 'Maximum retry delay must be greater than or equal to the initial delay.',
    })
  }
  config.retryPolicy.eligibleErrors.forEach((category, i) => {
    const meta = FAILURE_CATEGORIES.find((c) => c.id === category)
    if (!meta || !meta.defaultRetryable) {
      errors.push({
        path: `retryPolicy.eligibleErrors[${i}]`,
        code: 'INVALID_POLICY',
        message: meta
          ? `"${meta.label}" is never retried automatically: a person or a safety check must resolve it.`
          : `Unknown error category "${category}".`,
      })
    }
  })
  if (!Number.isInteger(config.limits.maxLoopIterations) || config.limits.maxLoopIterations < 1 || config.limits.maxLoopIterations > 1000) {
    errors.push({
      path: 'limits.maxLoopIterations',
      code: 'INVALID_POLICY',
      message: 'Maximum loop iterations must be between 1 and 1000.',
    })
  }
  if (!Number.isFinite(config.limits.executionTimeoutSeconds) || config.limits.executionTimeoutSeconds < 60) {
    errors.push({
      path: 'limits.executionTimeoutSeconds',
      code: 'INVALID_POLICY',
      message: 'Maximum execution time must be at least 60 seconds.',
    })
  }
  if (!Number.isFinite(config.limits.interventionTimeoutSeconds) || config.limits.interventionTimeoutSeconds < 60) {
    errors.push({
      path: 'limits.interventionTimeoutSeconds',
      code: 'INVALID_POLICY',
      message: 'Human intervention timeout must be at least 60 seconds.',
    })
  }

  const allowedFields = new Set(CONDITION_FIELDS.map((f) => f.id))
  const seenRuleIds = new Set<string>()

  function validateCondition(expr: ConditionExpression, path: string, depth: number) {
    if (depth > 5) {
      errors.push({
        path,
        code: 'UNSAFE_EXPRESSION',
        message: 'Condition nesting exceeds the maximum allowed depth of 5.',
      })
      return
    }
    if (isConditionLeaf(expr)) {
      const stepMatch = /^steps\.([a-zA-Z0-9_-]+)\.(status|output)$/.exec(expr.field)
      if (!allowedFields.has(expr.field) && !stepMatch) {
        errors.push({
          path: `${path}.field`,
          code: 'UNKNOWN_FIELD',
          message: `The field "${expr.field}" is not supported.`,
        })
      } else if (stepMatch && workflowStepIds && workflowStepIds.length > 0 && !workflowStepIds.includes(stepMatch[1]!)) {
        errors.push({
          path: `${path}.field`,
          code: 'UNKNOWN_STEP',
          message: `Workflow step "${stepMatch[1]}" does not exist in this workflow.`,
        })
      }
      if (expr.operator !== 'exists') {
        if (expr.operator === 'in') {
          if (!Array.isArray(expr.value) || expr.value.length === 0) {
            errors.push({
              path: `${path}.value`,
              code: 'INVALID_POLICY',
              message: 'Provide at least one value for the "is one of" condition.',
            })
          }
        } else if (expr.value === undefined || expr.value === null || expr.value === '') {
          errors.push({
            path: `${path}.value`,
            code: 'INVALID_POLICY',
            message: 'Condition value is required.',
          })
        }
      }
      return
    }
    if (isConditionAll(expr)) {
      if (!expr.all.length) {
        errors.push({ path: `${path}.all`, code: 'INVALID_POLICY', message: 'AND group must have at least one condition.' })
      }
      expr.all.forEach((child, i) => validateCondition(child, `${path}.all[${i}]`, depth + 1))
      return
    }
    if (isConditionAny(expr)) {
      if (!expr.any.length) {
        errors.push({ path: `${path}.any`, code: 'INVALID_POLICY', message: 'OR group must have at least one condition.' })
      }
      expr.any.forEach((child, i) => validateCondition(child, `${path}.any[${i}]`, depth + 1))
      return
    }
    validateCondition(expr.not, `${path}.not`, depth + 1)
  }

  config.rules.forEach((rule, index) => {
    const basePath = `rules[${index}]`
    if (!rule.id || !rule.id.trim()) {
      errors.push({ path: `${basePath}.id`, code: 'INVALID_POLICY', message: 'Rule ID is required.' })
    } else if (seenRuleIds.has(rule.id)) {
      errors.push({ path: `${basePath}.id`, code: 'INVALID_POLICY', message: `Duplicate rule ID "${rule.id}".` })
    } else {
      seenRuleIds.add(rule.id)
    }

    validateCondition(rule.condition, `${basePath}.condition`, 0)

    if (rule.type === 'if') {
      if (!rule.then.length) {
        errors.push({ path: `${basePath}.then`, code: 'INVALID_POLICY', message: 'Select at least one action for THEN.' })
      }
      rule.elseIf?.forEach((branch, bi) => {
        validateCondition(branch.condition, `${basePath}.elseIf[${bi}].condition`, 0)
        if (!branch.then.length) {
          errors.push({
            path: `${basePath}.elseIf[${bi}].then`,
            code: 'INVALID_POLICY',
            message: 'Select at least one action for ELSE IF.',
          })
        }
      })
    } else {
      if (!Number.isInteger(rule.maxIterations) || rule.maxIterations < 1 || rule.maxIterations > config.limits.maxLoopIterations) {
        errors.push({
          path: `${basePath}.maxIterations`,
          code: 'INVALID_POLICY',
          message: `Loop iterations must be between 1 and ${config.limits.maxLoopIterations}.`,
        })
      }
      if (!Number.isFinite(rule.timeoutSeconds) || rule.timeoutSeconds < 10) {
        errors.push({
          path: `${basePath}.timeoutSeconds`,
          code: 'INVALID_POLICY',
          message: 'Loop timeout must be at least 10 seconds.',
        })
      }
      if (!rule.body.length) {
        errors.push({
          path: `${basePath}.body`,
          code: 'INVALID_POLICY',
          message: 'Loop must contain at least one body action.',
        })
      } else if (!rule.body.some((a) => a.action === 'wait')) {
        errors.push({
          path: `${basePath}.body`,
          code: 'INVALID_POLICY',
          message: 'A loop must wait between iterations.',
        })
      }
    }
  })

  if (config.requestedCapabilities.includes('auto_fix')) {
    warnings.push({
      path: 'requestedCapabilities',
      code: 'CAPABILITY_REQUIRES_AUTH',
      message: 'Automated code fixes remain subject to server safety guard and repository permissions.',
    })
  }

  return {
    valid: errors.length === 0,
    errors,
    warnings,
  }
}

// ---------------------------------------------------------------------------
// API calls (Section 4.1 Endpoint Inventory)
// ---------------------------------------------------------------------------

export function getSupervision(runId: string, signal?: AbortSignal): Promise<Supervision> {
  return apiRequest<Supervision>('GET', `/runs/${encodeURIComponent(runId)}/supervision`, undefined, signal)
}

export function superviseRun(
  runId: string,
  policyOrSignal?: SuperviseRunPolicyOptions | AbortSignal,
  signal?: AbortSignal,
): Promise<Supervision> {
  let body: Record<string, unknown> = {}
  let abortSignal = signal
  if (policyOrSignal instanceof AbortSignal) {
    abortSignal = policyOrSignal
  } else if (policyOrSignal) {
    body = {
      ...(policyOrSignal.config ? { config: policyOrSignal.config } : {}),
      ...(policyOrSignal.chatId ? { chatId: policyOrSignal.chatId } : {}),
      ...(policyOrSignal.supervisionConfigRevision !== undefined
        ? { supervisionConfigRevision: policyOrSignal.supervisionConfigRevision }
        : {}),
    }
  }
  return apiRequest<Supervision>('POST', `/runs/${encodeURIComponent(runId)}/supervise`, body, abortSignal)
}

export function retrySupervision(
  runId: string,
  expectedRevision: number,
  signal?: AbortSignal,
): Promise<Supervision> {
  const body: SupervisionRetryRequest = { expectedRevision }
  return apiRequest<Supervision>('POST', `/runs/${encodeURIComponent(runId)}/supervision/retry`, body, signal)
}

export function getChatSupervision(chatId: string, signal?: AbortSignal): Promise<ChatSupervisionPolicy> {
  return apiRequest<ChatSupervisionPolicy>(
    'GET',
    `/chats/${encodeURIComponent(chatId)}/supervision`,
    undefined,
    signal,
  )
}

/**
 * Stores the next revision of a chat's policy. expectedRevision is the
 * revision the edit is based on (0 when the chat has no policy yet); the
 * backend answers 409 STALE_REVISION when it is out of date.
 */
export function updateChatSupervision(
  chatId: string,
  config: SupervisionConfig,
  expectedRevision: number,
  signal?: AbortSignal,
): Promise<ChatSupervisionPolicy> {
  return apiRequest<ChatSupervisionPolicy>(
    'PUT',
    `/chats/${encodeURIComponent(chatId)}/supervision`,
    { expectedRevision, config },
    signal,
  )
}

export function validateSupervisionConfig(
  config: Partial<SupervisionConfig>,
  workflowId?: string,
  signal?: AbortSignal,
): Promise<ValidationResult> {
  return apiRequest<ValidationResult>(
    'POST',
    '/supervision/validate',
    {
      ...(workflowId ? { workflowId } : {}),
      config,
    },
    signal,
  )
}

export function getSupervisedExecution(runId: string, signal?: AbortSignal): Promise<SupervisedExecution> {
  return apiRequest<SupervisedExecution>(
    'GET',
    `/runs/${encodeURIComponent(runId)}/supervision/execution`,
    undefined,
    signal,
  )
}

export function getSupervisorDecisions(
  runId: string,
  params?: { limit?: number; cursor?: string },
  signal?: AbortSignal,
): Promise<DecisionHistoryPage> {
  const search = new URLSearchParams()
  if (params?.limit !== undefined) search.set('limit', String(params.limit))
  if (params?.cursor) search.set('cursor', params.cursor)
  const qs = search.toString()
  return apiRequest<DecisionHistoryPage>(
    'GET',
    `/runs/${encodeURIComponent(runId)}/supervision/decisions${qs ? `?${qs}` : ''}`,
    undefined,
    signal,
  )
}

export function submitExecutionCommand(
  runId: string,
  commandRequest: SupervisionCommandRequest,
  signal?: AbortSignal,
): Promise<SupervisionCommandResponse> {
  return apiRequest<SupervisionCommandResponse>(
    'POST',
    `/runs/${encodeURIComponent(runId)}/supervision/commands`,
    commandRequest,
    signal,
  )
}

export const supervisionApi = {
  getSupervision,
  superviseRun,
  retrySupervision,
  getChatSupervision,
  updateChatSupervision,
  validateSupervisionConfig,
  getSupervisedExecution,
  getSupervisorDecisions,
  submitExecutionCommand,
}
