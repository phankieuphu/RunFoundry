import { computed } from 'vue'
import type { Permission, UserRole } from '@/api/auth'
import { authState } from '@/stores/auth'

const ADMIN_PERMISSIONS = new Set<Permission>([
  'users.read',
  'users.manage',
  'sessions.manage',
  'security.audit.read',
])

export function hasPermission(permission: Permission): boolean {
  const principal = authState.principal
  if (authState.mode === 'multi_user') {
    if (!principal) return false
    return principal.permissions.includes(permission)
  }
  // In local or shared_token legacy modes (or uninitialized test harnesses),
  // preserve existing supervision and run behavior while keeping multi-user
  // administration surfaces hidden unless explicitly granted.
  if (principal && principal.permissions.length > 0) {
    return principal.permissions.includes(permission)
  }
  return !ADMIN_PERMISSIONS.has(permission)
}

export function hasAnyPermission(permissions: Permission[]): boolean {
  return permissions.some((p) => hasPermission(p))
}

export function hasAllPermissions(permissions: Permission[]): boolean {
  return permissions.every((p) => hasPermission(p))
}

export function usePermissions() {
  const isMultiUser = computed(() => authState.mode === 'multi_user')
  const role = computed<UserRole | null>(() => authState.principal?.role ?? null)
  const permissions = computed<string[]>(() => authState.principal?.permissions ?? [])

  const isViewer = computed(() => isMultiUser.value && role.value === 'viewer')
  const isOperator = computed(() => isMultiUser.value && role.value === 'operator')
  const isSupervisor = computed(() => isMultiUser.value && role.value === 'supervisor')
  const isAdmin = computed(() => isMultiUser.value && role.value === 'admin')

  const canReadRuns = computed(() => hasPermission('runs.read'))
  const canStartRuns = computed(() => hasPermission('runs.start'))
  const canReadSupervision = computed(() => hasPermission('supervision.read'))
  const canActivateSupervision = computed(() => hasPermission('supervision.activate'))
  const canStopSupervision = computed(() => hasPermission('supervision.stop'))
  const canResumeSupervision = computed(() => hasPermission('supervision.resume'))
  const canRetrySupervision = computed(() => hasPermission('supervision.retry'))
  const canContinueSupervision = computed(() => hasPermission('supervision.continue'))
  const canResolveSupervision = computed(() => hasPermission('supervision.resolve'))
  const canReadSupervisionPolicy = computed(() => hasPermission('supervision.policy.read'))
  const canEditSupervisionPolicy = computed(() => hasPermission('supervision.policy.write'))
  const canAuthorizeRemediation = computed(() => hasPermission('supervision.remediation.authorize'))
  const canReadUsers = computed(() => hasPermission('users.read'))
  const canManageUsers = computed(() => hasPermission('users.manage'))
  const canManageSessions = computed(() => hasPermission('sessions.manage'))
  const canReadSecurityAudit = computed(() => hasPermission('security.audit.read'))
  const canManageSelfCredentials = computed(() => hasPermission('credentials.self.manage'))

  const canOperateSupervision = computed(
    () =>
      canStopSupervision.value ||
      canResumeSupervision.value ||
      canRetrySupervision.value ||
      canContinueSupervision.value ||
      canResolveSupervision.value,
  )

  return {
    isMultiUser,
    role,
    permissions,
    isViewer,
    isOperator,
    isSupervisor,
    isAdmin,
    hasPermission,
    hasAnyPermission,
    hasAllPermissions,
    canReadRuns,
    canStartRuns,
    canReadSupervision,
    canActivateSupervision,
    canStopSupervision,
    canResumeSupervision,
    canRetrySupervision,
    canContinueSupervision,
    canResolveSupervision,
    canReadSupervisionPolicy,
    canEditSupervisionPolicy,
    canAuthorizeRemediation,
    canOperateSupervision,
    canReadUsers,
    canManageUsers,
    canManageSessions,
    canReadSecurityAudit,
    canManageSelfCredentials,
  }
}
