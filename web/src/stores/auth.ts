import { reactive } from 'vue'
import {
  api,
  ApiError,
  closeAllEventSources,
  registerAuthFailureHandler,
  setCsrfToken,
  subscribeIdentityEvents,
  type AuthMode,
  type CurrentPrincipal,
  type IdentitySSEEvent,
} from '@/api/client'
import { formatAuthError, MIN_PASSWORD_LENGTH } from '@/api/auth'
import { resetModelPreferencesState } from '@/composables/useModelPreferences'
import { resetSupervisionState } from '@/composables/useSupervision'
import { resetChatsStore } from '@/stores/chats'
import { resetRunsStore } from '@/stores/runs'

export interface AuthState {
  mode: AuthMode | null
  principal: CurrentPrincipal | null
  initialized: boolean
  loading: boolean
  sessionExpired: boolean
  permissionRevision: number
  unavailable: boolean
  error: string | null
  liveAnnouncement: string
  minPasswordLength: number
  maxTokenLifetimeDays: number
}

export const authState = reactive<AuthState>({
  mode: null,
  principal: null,
  initialized: false,
  loading: false,
  sessionExpired: false,
  permissionRevision: 0,
  unavailable: false,
  error: null,
  liveAnnouncement: '',
  minPasswordLength: MIN_PASSWORD_LENGTH,
  maxTokenLifetimeDays: 90,
})

// Monotonically incremented on account changes / sign-in / sign-out so late
// in-flight responses from a previous user are discarded.
let authEpoch = 0
let inflightInit: Promise<void> | null = null
let inflightRefresh: Promise<CurrentPrincipal | null> | null = null

export function getAuthEpoch(): number {
  return authEpoch
}

export function clearUserSpecificStores(): void {
  resetChatsStore()
  resetRunsStore()
  resetSupervisionState()
  resetModelPreferencesState()
}

function samePermissions(a: CurrentPrincipal | null, b: CurrentPrincipal | null): boolean {
  if (!a && !b) return true
  if (!a || !b) return false
  if (a.id !== b.id || a.role !== b.role || a.kind !== b.kind) return false
  if (a.permissions.length !== b.permissions.length) return false
  const setA = new Set(a.permissions)
  return b.permissions.every((p) => setA.has(p))
}

function announce(message: string): void {
  // Toggle when identical so screen readers still announce repeat notices.
  authState.liveAnnouncement = authState.liveAnnouncement === message ? `${message} ` : message
}

export async function initAuth(force = false): Promise<void> {
  if (!force && authState.initialized) return
  if (!force && inflightInit) return inflightInit

  const epoch = authEpoch
  authState.loading = true
  authState.error = null
  authState.unavailable = false

  const task = (async () => {
    try {
      let mode: AuthMode = 'local'
      try {
        const modeInfo = await api.authMode()
        if (epoch !== authEpoch) return
        mode = modeInfo.mode
        if (typeof modeInfo.minPasswordLength === 'number' && modeInfo.minPasswordLength > 0) {
          authState.minPasswordLength = modeInfo.minPasswordLength
        }
        if (typeof modeInfo.maxTokenLifetimeDays === 'number' && modeInfo.maxTokenLifetimeDays > 0) {
          authState.maxTokenLifetimeDays = modeInfo.maxTokenLifetimeDays
        }
      } catch (e) {
        if (epoch !== authEpoch) return
        if (e instanceof ApiError && (e.status === 404 || e.status === 405)) {
          // Legacy backend without multi-user auth endpoints: preserve local behavior.
          authState.mode = 'local'
          authState.principal = null
          authState.initialized = true
          return
        }
        if (e instanceof ApiError && (e.status === 503 || e.code === 'AUTH_UNAVAILABLE')) {
          authState.unavailable = true
          authState.error = formatAuthError(e)
          authState.initialized = true
          return
        }
        // Fail closed on unexpected error during mode discovery.
        authState.unavailable = true
        authState.error = formatAuthError(e)
        authState.initialized = true
        return
      }

      authState.mode = mode

      try {
        const { principal } = await api.currentPrincipal()
        if (epoch !== authEpoch) return
        const changed = !samePermissions(authState.principal, principal)
        authState.principal = principal
        authState.sessionExpired = false
        if (changed) authState.permissionRevision += 1
      } catch (e) {
        if (epoch !== authEpoch) return
        if (e instanceof ApiError && e.status === 401) {
          if (authState.principal !== null) {
            authState.sessionExpired = true
            announce('Your session has expired. Please sign in again.')
          }
          authState.principal = null
          setCsrfToken(null)
        } else if (e instanceof ApiError && (e.status === 503 || e.code === 'AUTH_UNAVAILABLE')) {
          authState.principal = null
          authState.unavailable = true
          authState.error = formatAuthError(e)
        } else {
          authState.principal = null
          authState.error = formatAuthError(e)
        }
      }

      authState.initialized = true
    } finally {
      if (epoch === authEpoch) {
        authState.loading = false
        inflightInit = null
      }
    }
  })()

  inflightInit = task
  return task
}

export async function refreshPrincipal(): Promise<CurrentPrincipal | null> {
  if (inflightRefresh) return inflightRefresh

  const epoch = authEpoch
  const task = (async () => {
    try {
      const { principal } = await api.currentPrincipal()
      if (epoch !== authEpoch) return null
      const previous = authState.principal
      const changed = !samePermissions(previous, principal)
      authState.principal = principal
      authState.mode = principal.authMode || authState.mode
      authState.sessionExpired = false
      authState.unavailable = false
      authState.error = null
      if (changed) {
        authState.permissionRevision += 1
        if (previous && previous.id === principal.id && previous.role !== principal.role) {
          announce(`Your access role was updated to ${principal.role ?? 'standard'}. Controls have been refreshed.`)
        } else if (previous && previous.id === principal.id) {
          announce('Your permissions have changed. Controls have been refreshed.')
        }
      }
      return principal
    } catch (e) {
      if (epoch !== authEpoch) return null
      if (e instanceof ApiError && e.status === 401) {
        handleSessionInvalidated(
          e.code === 'SESSION_EXPIRED'
            ? 'Your session has expired. Please sign in again.'
            : 'Authentication is required. Please sign in again.',
        )
        return null
      }
      if (e instanceof ApiError && (e.status === 503 || e.code === 'AUTH_UNAVAILABLE')) {
        authState.unavailable = true
        authState.error = formatAuthError(e)
      }
      return null
    } finally {
      if (epoch === authEpoch) {
        inflightRefresh = null
      }
    }
  })()

  inflightRefresh = task
  return task
}

export async function signIn(username: string, password: string): Promise<CurrentPrincipal> {
  const prevPrincipalId = authState.principal?.id ?? null
  authState.error = null
  authState.unavailable = false

  const response = await api.login({ username: username.trim(), password })

  // Switching identities: close old SSE streams and drop any previous user's cached state.
  if (prevPrincipalId && prevPrincipalId !== response.principal.id) {
    closeAllEventSources()
    clearUserSpecificStores()
  }

  authEpoch += 1
  inflightInit = null
  inflightRefresh = null
  authState.mode = response.principal.authMode || authState.mode || 'multi_user'
  authState.principal = {
    ...response.principal,
    permissions: Array.isArray(response.principal.permissions) ? [...response.principal.permissions] : [],
  }
  authState.initialized = true
  authState.sessionExpired = false
  authState.unavailable = false
  authState.error = null
  authState.permissionRevision += 1
  announce(`Signed in as ${authState.principal.displayName}.`)
  return authState.principal
}

export async function signOut(): Promise<void> {
  authEpoch += 1
  inflightInit = null
  inflightRefresh = null
  closeAllEventSources()
  try {
    await api.logout()
  } catch {
    // Always clear local session state even if server session was already revoked.
  } finally {
    setCsrfToken(null)
    authState.principal = null
    authState.sessionExpired = false
    authState.error = null
    authState.permissionRevision += 1
    clearUserSpecificStores()
    announce('You have signed out.')
  }
}

export function handleSessionInvalidated(message?: string): void {
  const hadPrincipal = authState.principal !== null
  authEpoch += 1
  inflightInit = null
  inflightRefresh = null
  closeAllEventSources()
  setCsrfToken(null)
  authState.principal = null
  authState.sessionExpired = true
  if (message) authState.error = message
  authState.permissionRevision += 1
  if (hadPrincipal) {
    clearUserSpecificStores()
  }
  announce(message || 'Your session has expired. Please sign in again.')
}

export function handleIdentitySSEEvent(event: IdentitySSEEvent): void {
  if (event.type === 'identity.permissions.updated') {
    // Force permissionRevision bump after refreshing principal from server
    // (or immediately if principal matches and server returns updated scopes).
    const before = authState.permissionRevision
    void refreshPrincipal().then(() => {
      if (authState.permissionRevision === before) {
        authState.permissionRevision += 1
        announce('Your permissions were updated. Controls have been refreshed.')
      }
    })
    return
  }

  if (event.type === 'identity.session.revoked') {
    handleSessionInvalidated('Your session was revoked. Please sign in again.')
    return
  }

  if (event.type === 'identity.account.disabled') {
    handleSessionInvalidated(
      'Your account has been disabled by an administrator. Contact your administrator for assistance.',
    )
  }
}

/** Test helper to reset auth store cleanly between unit tests. */
export function resetAuthState(): void {
  authEpoch += 1
  inflightInit = null
  inflightRefresh = null
  setCsrfToken(null)
  closeAllEventSources()
  authState.mode = null
  authState.principal = null
  authState.initialized = false
  authState.loading = false
  authState.sessionExpired = false
  authState.permissionRevision = 0
  authState.unavailable = false
  authState.error = null
  authState.liveAnnouncement = ''
  authState.minPasswordLength = MIN_PASSWORD_LENGTH
  authState.maxTokenLifetimeDays = 90
}

// Wire global API auth failure and SSE identity event hooks once at module load.
registerAuthFailureHandler((error) => {
  if (error.status === 401 && error.code === 'SESSION_EXPIRED') {
    handleSessionInvalidated('Your session has expired. Please sign in again.')
    return
  }
  if (error.status === 403 && error.code === 'CSRF_INVALID') {
    void refreshPrincipal()
  }
})

subscribeIdentityEvents((event) => {
  handleIdentitySSEEvent(event)
})
