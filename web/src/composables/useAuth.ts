import { computed } from 'vue'
import {
  authState,
  clearUserSpecificStores,
  handleIdentitySSEEvent,
  handleSessionInvalidated,
  initAuth,
  refreshPrincipal,
  signIn,
  signOut,
} from '@/stores/auth'

export function useAuth() {
  const mode = computed(() => authState.mode)
  const principal = computed(() => authState.principal)
  const isMultiUser = computed(() => authState.mode === 'multi_user')
  const isAuthenticated = computed(() => {
    if (authState.mode === 'multi_user') return authState.principal !== null
    return true
  })
  const isSignedInUser = computed(
    () => authState.principal !== null && authState.principal.kind === 'user',
  )
  const isInitialized = computed(() => authState.initialized)
  const isLoading = computed(() => authState.loading)
  const isSessionExpired = computed(() => authState.sessionExpired)
  const isUnavailable = computed(() => authState.unavailable)
  const permissionRevision = computed(() => authState.permissionRevision)
  const role = computed(() => authState.principal?.role ?? null)
  const displayName = computed(() => authState.principal?.displayName ?? '')

  return {
    state: authState,
    mode,
    principal,
    isMultiUser,
    isAuthenticated,
    isSignedInUser,
    isInitialized,
    isLoading,
    isSessionExpired,
    isUnavailable,
    permissionRevision,
    role,
    displayName,
    initAuth,
    refreshPrincipal,
    signIn,
    signOut,
    clearUserSpecificStores,
    handleSessionInvalidated,
    handleIdentitySSEEvent,
  }
}
