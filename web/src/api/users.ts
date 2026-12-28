import { apiRequest } from './client'
import type { Permission, UserRole, UserStatus } from './auth'

export interface User {
  id: string
  username: string
  displayName: string
  email: string | null
  role: UserRole
  status: UserStatus
  revision: number
  createdAt: string
  lastLoginAt: string | null
}

export interface UserPage {
  items: User[]
  nextCursor: string | null
  total?: number
}

export interface ListUsersParams {
  q?: string
  role?: UserRole | ''
  status?: UserStatus | ''
  limit?: number
  cursor?: string
}

export interface CreateUserRequest {
  username: string
  displayName: string
  email?: string | null
  role: UserRole
}

export interface SetupSecretInfo {
  secret: string
  expiresAt: string
}

export interface CreateUserResponse {
  user: User
  setup: SetupSecretInfo
}

export interface UpdateUserRequest {
  displayName?: string
  email?: string | null
  role?: UserRole
  status?: UserStatus
  expectedRevision: number
  reason?: string
}

export interface PasswordResetResponse {
  secret: string
  expiresAt: string
}

export interface RoleDefinition {
  id: UserRole
  name: string
  description: string
  permissions: Permission[]
}

export async function listUsers(params?: ListUsersParams, signal?: AbortSignal): Promise<UserPage> {
  const search = new URLSearchParams()
  if (params?.q?.trim()) search.set('q', params.q.trim())
  if (params?.role) search.set('role', params.role)
  if (params?.status) search.set('status', params.status)
  if (params?.limit !== undefined) search.set('limit', String(params.limit))
  if (params?.cursor) search.set('cursor', params.cursor)
  const qs = search.toString()
  const res = await apiRequest<UserPage | User[]>('GET', `/users${qs ? `?${qs}` : ''}`, undefined, signal)
  if (Array.isArray(res)) {
    return { items: res, nextCursor: null, total: res.length }
  }
  return {
    items: Array.isArray(res.items) ? res.items : [],
    nextCursor: res.nextCursor ?? null,
    total: res.total,
  }
}

export function createUser(body: CreateUserRequest, signal?: AbortSignal): Promise<CreateUserResponse> {
  return apiRequest<CreateUserResponse>('POST', '/users', {
    username: body.username.trim(),
    displayName: body.displayName.trim(),
    email: body.email?.trim() ? body.email.trim() : null,
    role: body.role,
  }, signal)
}

export function getUser(id: string, signal?: AbortSignal): Promise<User> {
  return apiRequest<User>('GET', `/users/${encodeURIComponent(id)}`, undefined, signal)
}

export function updateUser(id: string, body: UpdateUserRequest, signal?: AbortSignal): Promise<User> {
  return apiRequest<User>('PATCH', `/users/${encodeURIComponent(id)}`, body, signal)
}

export function issuePasswordReset(id: string, signal?: AbortSignal): Promise<PasswordResetResponse> {
  return apiRequest<PasswordResetResponse>(
    'POST',
    `/users/${encodeURIComponent(id)}/password-reset`,
    {},
    signal,
  )
}

export function revokeUserSessions(id: string, signal?: AbortSignal): Promise<void> {
  return apiRequest<void>('POST', `/users/${encodeURIComponent(id)}/revoke-sessions`, {}, signal)
}

export async function getRoles(signal?: AbortSignal): Promise<RoleDefinition[]> {
  const res = await apiRequest<RoleDefinition[] | { items: RoleDefinition[] }>(
    'GET',
    '/roles',
    undefined,
    signal,
  )
  return Array.isArray(res) ? res : (res.items ?? [])
}

export const usersApi = {
  listUsers,
  createUser,
  getUser,
  updateUser,
  issuePasswordReset,
  revokeUserSessions,
  getRoles,
}
