import { apiRequest, ApiError, setCsrfToken } from './client'

export type AuthMode = 'local' | 'shared_token' | 'multi_user'

export type UserRole = 'viewer' | 'operator' | 'supervisor' | 'admin'

export type UserStatus = 'pending' | 'active' | 'disabled' | 'locked'

export type PrincipalKind = 'user' | 'personal_token' | 'local' | 'shared_token' | 'system'

export type Permission =
  | 'runs.read'
  | 'runs.start'
  | 'supervision.read'
  | 'supervision.activate'
  | 'supervision.stop'
  | 'supervision.resume'
  | 'supervision.retry'
  | 'supervision.continue'
  | 'supervision.resolve'
  | 'supervision.policy.read'
  | 'supervision.policy.write'
  | 'supervision.remediation.authorize'
  | 'users.read'
  | 'users.manage'
  | 'sessions.manage'
  | 'security.audit.read'
  | 'credentials.self.manage'

export interface PermissionMeta {
  id: Permission
  label: string
  category: 'Runs' | 'Supervision' | 'Policies & Recovery' | 'Administration' | 'Account'
  description: string
}

export const ALL_PERMISSIONS: PermissionMeta[] = [
  { id: 'runs.read', label: 'View runs', category: 'Runs', description: 'Inspect workflow runs and execution status' },
  { id: 'runs.start', label: 'Start runs', category: 'Runs', description: 'Start runs using approved policies' },
  { id: 'supervision.read', label: 'View supervision', category: 'Supervision', description: 'View supervision status and decision history' },
  { id: 'supervision.activate', label: 'Activate supervision', category: 'Supervision', description: 'Activate supervision using approved settings' },
  { id: 'supervision.stop', label: 'Stop execution', category: 'Supervision', description: 'Stop running supervised workflows' },
  { id: 'supervision.resume', label: 'Resume execution', category: 'Supervision', description: 'Resume eligible paused executions' },
  { id: 'supervision.retry', label: 'Retry failed steps', category: 'Supervision', description: 'Retry eligible failed workflow steps' },
  { id: 'supervision.continue', label: 'Continue past optional failures', category: 'Supervision', description: 'Continue execution past optional failed steps' },
  { id: 'supervision.resolve', label: 'Resolve routine interventions', category: 'Supervision', description: 'Resolve standard workflow interventions' },
  { id: 'supervision.policy.read', label: 'View supervision policies', category: 'Policies & Recovery', description: 'Inspect supervision rules and retry settings' },
  { id: 'supervision.policy.write', label: 'Edit supervision policies', category: 'Policies & Recovery', description: 'Create or modify supervision policies' },
  { id: 'supervision.remediation.authorize', label: 'Authorize corrective actions', category: 'Policies & Recovery', description: 'Approve eligible corrective recovery actions' },
  { id: 'users.read', label: 'View users', category: 'Administration', description: 'Inspect user accounts and assigned roles' },
  { id: 'users.manage', label: 'Manage users and roles', category: 'Administration', description: 'Create, edit, disable, and reset user accounts' },
  { id: 'sessions.manage', label: 'Manage user sessions', category: 'Administration', description: 'Revoke active sessions for other users' },
  { id: 'security.audit.read', label: 'View security audit', category: 'Administration', description: 'Inspect administrative security audit history' },
  { id: 'credentials.self.manage', label: 'Manage personal credentials', category: 'Account', description: 'Change own password, sessions, and API tokens' },
]

export const ROLE_ORDER: UserRole[] = ['viewer', 'operator', 'supervisor', 'admin']

export const ROLE_LABELS: Record<UserRole, string> = {
  viewer: 'Viewer',
  operator: 'Operator',
  supervisor: 'Supervisor',
  admin: 'Admin',
}

export const ROLE_DESCRIPTIONS: Record<UserRole, string> = {
  viewer: 'Inspect authorized runs, supervision status, and decision history.',
  operator: 'Start supervised work and perform permitted operational interventions.',
  supervisor: 'Manage supervision policies and authorize eligible recovery actions.',
  admin: 'Manage identities, roles, sessions, and platform security settings.',
}

export const ROLE_PERMISSIONS: Record<UserRole, Permission[]> = {
  viewer: [
    'runs.read',
    'supervision.read',
    'supervision.policy.read',
    'credentials.self.manage',
  ],
  operator: [
    'runs.read',
    'runs.start',
    'supervision.read',
    'supervision.activate',
    'supervision.stop',
    'supervision.resume',
    'supervision.retry',
    'supervision.continue',
    'supervision.resolve',
    'supervision.policy.read',
    'credentials.self.manage',
  ],
  supervisor: [
    'runs.read',
    'runs.start',
    'supervision.read',
    'supervision.activate',
    'supervision.stop',
    'supervision.resume',
    'supervision.retry',
    'supervision.continue',
    'supervision.resolve',
    'supervision.policy.read',
    'supervision.policy.write',
    'supervision.remediation.authorize',
    'credentials.self.manage',
  ],
  admin: [
    'runs.read',
    'runs.start',
    'supervision.read',
    'supervision.activate',
    'supervision.stop',
    'supervision.resume',
    'supervision.retry',
    'supervision.continue',
    'supervision.resolve',
    'supervision.policy.read',
    'supervision.policy.write',
    'supervision.remediation.authorize',
    'users.read',
    'users.manage',
    'sessions.manage',
    'security.audit.read',
    'credentials.self.manage',
  ],
}

export const MIN_PASSWORD_LENGTH = 15

export interface AuthModeResponse {
  mode: AuthMode
  minPasswordLength?: number
  maxTokenLifetimeDays?: number
}

export interface CurrentPrincipal {
  id: string
  kind: PrincipalKind
  username?: string
  displayName: string
  email?: string | null
  role: UserRole | null
  status?: UserStatus
  permissions: string[]
  authMode: AuthMode
  sessionExpiresAt: string | null
}

export interface LoginRequest {
  username: string
  password: string
}

export interface LoginResponse {
  principal: CurrentPrincipal
  csrfToken?: string
}

export interface MeResponse {
  principal?: CurrentPrincipal
  csrfToken?: string
  // Backend may return CurrentPrincipal directly or wrapped in { principal, csrfToken }.
  id?: string
  kind?: PrincipalKind
  displayName?: string
  role?: UserRole | null
  permissions?: string[]
  authMode?: AuthMode
  sessionExpiresAt?: string | null
}

export interface SetupAccountRequest {
  secret: string
  password: string
}

export interface ResetPasswordRequest {
  secret: string
  password: string
}

export interface ChangePasswordRequest {
  currentPassword: string
  newPassword: string
}

export interface UserSession {
  id: string
  clientSummary: string
  createdAt: string
  lastSeenAt: string
  expiresAt: string
  current?: boolean
}

export interface PersonalAccessToken {
  id: string
  name: string
  prefix: string
  scopes: string[]
  createdAt: string
  expiresAt: string
  lastUsedAt: string | null
}

export interface CreatePersonalTokenRequest {
  name: string
  scopes: string[]
  expiresAt?: string
  expiresInDays?: number
}

export interface CreatePersonalTokenResponse {
  token: PersonalAccessToken
  secret: string
}

export interface AuditActor {
  id: string
  type: PrincipalKind
  displayName: string
  role: UserRole | null
}

export type IdentitySSEEventType =
  | 'identity.permissions.updated'
  | 'identity.session.revoked'
  | 'identity.account.disabled'

export interface IdentitySSEEvent {
  type: IdentitySSEEventType
  eventId?: string
  userId?: string
  reason?: string
  occurredAt?: string
  data?: Record<string, unknown>
}

export const AUTH_ERROR_MESSAGES: Record<string, string> = {
  INVALID_REQUEST: 'Check the highlighted fields and try again.',
  UNAUTHORIZED: 'Sign in to continue.',
  INVALID_CREDENTIALS: 'Invalid username or password. Check your credentials and try again.',
  SESSION_EXPIRED: 'Your session has expired. Please sign in again.',
  ACTION_FORBIDDEN: 'You do not have permission to perform this action.',
  CSRF_INVALID: 'Your security token expired. Please refresh and try again.',
  USER_NOT_FOUND: 'This user account is no longer available.',
  USERNAME_EXISTS: 'That username is already in use. Choose a different username.',
  STALE_REVISION: 'This account was updated by another administrator. The latest details have been loaded.',
  LAST_ADMIN_REQUIRED: 'At least one active administrator is required and cannot be disabled or demoted.',
  IDEMPOTENCY_CONFLICT: 'A conflicting command with the same request ID was rejected.',
  INVALID_ROLE: 'Select a valid role.',
  INVALID_TOKEN_SCOPE: 'One or more selected scopes are not permitted for your account.',
  AUTH_RATE_LIMITED: 'Too many authentication attempts. Wait a moment before trying again.',
  AUTH_UNAVAILABLE: 'Authentication service is temporarily unavailable. Try again shortly.',
}

export function formatAuthError(error: unknown, fallback = 'Request failed. Please try again.'): string {
  if (error instanceof ApiError) {
    if (error.code === 'INVALID_CREDENTIALS') {
      return AUTH_ERROR_MESSAGES.INVALID_CREDENTIALS!
    }
    if (error.code === 'AUTH_RATE_LIMITED') {
      const retryAfter = extractRetryAfterSeconds(error.details)
      if (retryAfter && retryAfter > 0) {
        return `Too many authentication attempts. Try again in ${retryAfter} second${retryAfter === 1 ? '' : 's'}.`
      }
      return AUTH_ERROR_MESSAGES.AUTH_RATE_LIMITED!
    }
    if (error.code && AUTH_ERROR_MESSAGES[error.code]) {
      return AUTH_ERROR_MESSAGES[error.code]!
    }
    if (error.status === 503) return AUTH_ERROR_MESSAGES.AUTH_UNAVAILABLE!
    if (error.status === 429) return AUTH_ERROR_MESSAGES.AUTH_RATE_LIMITED!
    if (error.message) return error.message
  }
  if (error instanceof Error && error.message) return error.message
  return fallback
}

export function extractRetryAfterSeconds(details: unknown): number | null {
  if (!details || typeof details !== 'object') return null
  const obj = details as Record<string, unknown>
  const raw = obj.retryAfterSeconds ?? obj.retryAfter ?? obj.retry_after
  if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) return Math.ceil(raw)
  return null
}

export function normalizePrincipalResponse(raw: MeResponse): {
  principal: CurrentPrincipal
  csrfToken?: string
} {
  if (raw.principal && typeof raw.principal.id === 'string') {
    return {
      principal: {
        ...raw.principal,
        permissions: Array.isArray(raw.principal.permissions) ? raw.principal.permissions : [],
      },
      csrfToken: raw.csrfToken,
    }
  }
  return {
    principal: {
      id: raw.id ?? '',
      kind: raw.kind ?? 'local',
      displayName: raw.displayName ?? 'User',
      role: raw.role ?? null,
      permissions: Array.isArray(raw.permissions) ? raw.permissions : [],
      authMode: raw.authMode ?? 'local',
      sessionExpiresAt: raw.sessionExpiresAt ?? null,
    },
    csrfToken: raw.csrfToken,
  }
}

export function formatRoleLabel(role: UserRole | null | undefined): string {
  if (!role) return 'Standard'
  return ROLE_LABELS[role] ?? role
}

export function formatActorLabel(actor: AuditActor | null | undefined): string {
  if (!actor) return 'Unknown'
  if (actor.displayName) return actor.displayName
  if (actor.type === 'system') return actor.id.replace(/^system:/, 'System · ')
  if (actor.type === 'local') return 'Local session'
  if (actor.type === 'shared_token') return 'Shared token'
  return actor.id
}

export function getAuthMode(signal?: AbortSignal): Promise<AuthModeResponse> {
  return apiRequest<AuthModeResponse>('GET', '/auth/mode', undefined, signal)
}

export async function login(body: LoginRequest, signal?: AbortSignal): Promise<LoginResponse> {
  const res = await apiRequest<LoginResponse>('POST', '/auth/login', body, signal)
  if (res.csrfToken) {
    setCsrfToken(res.csrfToken)
  }
  return res
}

export async function logout(signal?: AbortSignal): Promise<void> {
  try {
    await apiRequest<void>('POST', '/auth/logout', undefined, signal)
  } finally {
    setCsrfToken(null)
  }
}

export async function getCurrentPrincipal(
  signal?: AbortSignal,
): Promise<{ principal: CurrentPrincipal; csrfToken?: string }> {
  const raw = await apiRequest<MeResponse>('GET', '/auth/me', undefined, signal)
  const normalized = normalizePrincipalResponse(raw)
  if (normalized.csrfToken) {
    setCsrfToken(normalized.csrfToken)
  }
  return normalized
}

export function completeAccountSetup(body: SetupAccountRequest, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('POST', '/auth/setup', body, signal)
}

export function resetPassword(body: ResetPasswordRequest, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('POST', '/auth/reset', body, signal)
}

export function changePassword(body: ChangePasswordRequest, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('PUT', '/auth/password', body, signal)
}

export async function listOwnSessions(signal?: AbortSignal): Promise<UserSession[]> {
  const res = await apiRequest<UserSession[] | { items: UserSession[] }>(
    'GET',
    '/auth/sessions',
    undefined,
    signal,
  )
  return Array.isArray(res) ? res : (res.items ?? [])
}

export function revokeOwnSession(id: string, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('DELETE', `/auth/sessions/${encodeURIComponent(id)}`, undefined, signal)
}

export async function listPersonalTokens(signal?: AbortSignal): Promise<PersonalAccessToken[]> {
  const res = await apiRequest<PersonalAccessToken[] | { items: PersonalAccessToken[] }>(
    'GET',
    '/auth/tokens',
    undefined,
    signal,
  )
  return Array.isArray(res) ? res : (res.items ?? [])
}

export function createPersonalToken(
  body: CreatePersonalTokenRequest,
  signal?: AbortSignal,
): Promise<CreatePersonalTokenResponse> {
  return apiRequest<CreatePersonalTokenResponse>('POST', '/auth/tokens', body, signal)
}

export function revokePersonalToken(id: string, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('DELETE', `/auth/tokens/${encodeURIComponent(id)}`, undefined, signal)
}

export const authApi = {
  getAuthMode,
  login,
  logout,
  getCurrentPrincipal,
  completeAccountSetup,
  resetPassword,
  changePassword,
  listOwnSessions,
  revokeOwnSession,
  listPersonalTokens,
  createPersonalToken,
  revokePersonalToken,
}
