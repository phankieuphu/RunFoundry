import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { RouteLocationNormalized } from 'vue-router'
import {
  api,
  ApiError,
  getCsrfToken,
  setCsrfToken,
  type CurrentPrincipal,
} from '@/api/client'
import { ROLE_PERMISSIONS } from '@/api/auth'
import { authNavigationGuard } from '@/router'
import {
  authState,
  initAuth,
  refreshPrincipal,
  resetAuthState,
  signIn,
  signOut,
} from '@/stores/auth'
import { recentChats, setChatSupervisionSummary, chatSupervisionById } from '@/stores/chats'
import { recentRuns, runExecutions, updateRunExecution } from '@/stores/runs'
import { hasPermission } from '@/composables/usePermissions'

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

type SSEListener = (event: Event) => void

class FakeEventSource {
  static CONNECTING = 0
  static OPEN = 1
  static CLOSED = 2
  static instances: FakeEventSource[] = []

  readyState = FakeEventSource.OPEN
  closed = false
  private listeners = new Map<string, SSEListener[]>()

  constructor(public readonly url: string) {
    FakeEventSource.instances.push(this)
  }

  addEventListener(type: string, fn: SSEListener) {
    const list = this.listeners.get(type) ?? []
    list.push(fn)
    this.listeners.set(type, list)
  }

  emit(type: string, data?: string) {
    const event = data !== undefined ? new MessageEvent(type, { data }) : new Event(type)
    for (const fn of this.listeners.get(type) ?? []) {
      fn(event)
    }
  }

  close() {
    this.closed = true
    this.readyState = FakeEventSource.CLOSED
  }
}

const operatorPrincipal: CurrentPrincipal = {
  id: 'user:op-1',
  kind: 'user',
  username: 'alex',
  displayName: 'Alex Nguyen',
  role: 'operator',
  permissions: [...ROLE_PERMISSIONS.operator],
  authMode: 'multi_user',
  sessionExpiresAt: '2026-12-29T10:00:00Z',
}

const adminPrincipal: CurrentPrincipal = {
  id: 'user:admin-1',
  kind: 'user',
  username: 'morgan',
  displayName: 'Morgan Chen',
  role: 'admin',
  permissions: [...ROLE_PERMISSIONS.admin],
  authMode: 'multi_user',
  sessionExpiresAt: '2026-12-29T10:00:00Z',
}

beforeEach(() => {
  FakeEventSource.instances = []
  resetAuthState()
})

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  setCsrfToken(null)
})

describe('Auth store initialization and legacy compatibility', () => {
  it('falls back cleanly to local mode when /api/auth/mode returns 404', async () => {
    vi.spyOn(api, 'authMode').mockRejectedValueOnce(new ApiError(404, 'Not found'))

    await initAuth()

    expect(authState.initialized).toBe(true)
    expect(authState.mode).toBe('local')
    expect(authState.unavailable).toBe(false)
    expect(hasPermission('runs.start')).toBe(true)
    expect(hasPermission('users.manage')).toBe(false)
  })

  it('fails closed when /api/auth/mode returns 503 AUTH_UNAVAILABLE', async () => {
    vi.spyOn(api, 'authMode').mockRejectedValueOnce(
      new ApiError(503, 'Service unavailable', 'AUTH_UNAVAILABLE'),
    )

    await initAuth()

    expect(authState.initialized).toBe(true)
    expect(authState.unavailable).toBe(true)
    expect(authState.principal).toBeNull()
  })

  it('resolves multi_user mode and authenticated principal on startup', async () => {
    vi.spyOn(api, 'authMode').mockResolvedValueOnce({
      mode: 'multi_user',
      minPasswordLength: 16,
      maxTokenLifetimeDays: 60,
    })
    vi.spyOn(api, 'currentPrincipal').mockResolvedValueOnce({
      principal: operatorPrincipal,
      csrfToken: 'csrf-init-1',
    })

    await initAuth()

    expect(authState.mode).toBe('multi_user')
    expect(authState.principal?.displayName).toBe('Alex Nguyen')
    expect(authState.minPasswordLength).toBe(16)
    expect(authState.maxTokenLifetimeDays).toBe(60)
    expect(hasPermission('runs.start')).toBe(true)
    expect(hasPermission('supervision.policy.write')).toBe(false)
    expect(hasPermission('users.manage')).toBe(false)
  })
})

describe('Login, CSRF token attachment, logout, and store cleanup', () => {
  it('stores CSRF token on login, sends X-CSRF-Token on mutations, and clears user stores & SSE on logout', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(jsonResponse({ principal: operatorPrincipal, csrfToken: 'csrf-tok-99' }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))
      .mockResolvedValueOnce(new Response(null, { status: 204 }))

    await signIn('alex', 'correct-horse-battery-staple')

    expect(getCsrfToken()).toBe('csrf-tok-99')
    expect(authState.principal?.id).toBe('user:op-1')

    // Populate user-specific stores and open an SSE stream.
    recentChats.value = [
      { id: 'c1', provider: 'claude', title: 'Private chat', created: '2026-12-28T00:00:00Z', updated: '2026-12-28T00:00:00Z' },
    ]
    setChatSupervisionSummary('c1', { enabled: true, revision: 1 })
    recentRuns.value = [{ id: 'r1', workflow: 'wf', state: 'running', created: '2026-12-28T00:00:00Z' }]
    updateRunExecution({
      runId: 'r1',
      status: 'running',
      revision: 1,
      currentStepId: 's1',
      retryCount: 0,
      loopIteration: 0,
      nextAttemptAt: null,
      allowedCommands: ['stop'],
      intervention: null,
      updatedAt: '2026-12-28T00:00:00Z',
    })
    api.watchRun('r1', { snapshot: vi.fn(), text: vi.fn(), failed: vi.fn() })
    expect(FakeEventSource.instances).toHaveLength(1)

    // Trigger a mutating API call to confirm X-CSRF-Token header is sent.
    await api.cancelRun('r1')
    expect(fetchSpy.mock.calls[1]?.[1]?.headers).toEqual({ 'X-CSRF-Token': 'csrf-tok-99' })

    // Logout closes EventSource, clears CSRF token, and wipes all user-specific stores.
    await signOut()
    expect(authState.principal).toBeNull()
    expect(getCsrfToken()).toBeNull()
    expect(FakeEventSource.instances[0]!.closed).toBe(true)
    expect(recentChats.value).toHaveLength(0)
    expect(Object.keys(chatSupervisionById)).toHaveLength(0)
    expect(recentRuns.value).toHaveLength(0)
    expect(Object.keys(runExecutions)).toHaveLength(0)
  })

  it('closes previous SSE streams and clears stores when signing in as a different user', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    vi.spyOn(api, 'login')
      .mockResolvedValueOnce({ principal: operatorPrincipal, csrfToken: 'c1' })
      .mockResolvedValueOnce({ principal: adminPrincipal, csrfToken: 'c2' })

    await signIn('alex', 'correct-horse-battery-staple')
    recentChats.value = [
      { id: 'c-alex', provider: 'claude', title: 'Alex chat', created: '2026-12-28T00:00:00Z', updated: '2026-12-28T00:00:00Z' },
    ]
    api.watchChat('c-alex', { snapshot: vi.fn(), text: vi.fn(), failed: vi.fn() })

    await signIn('morgan', 'another-strong-passphrase-15')

    expect(authState.principal?.id).toBe('user:admin-1')
    expect(FakeEventSource.instances[0]!.closed).toBe(true)
    expect(recentChats.value).toHaveLength(0)
  })
})

describe('SSE identity revocation and permission updates', () => {
  it('closes EventSource, clears user state, and sets sessionExpired on identity.session.revoked', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true
    recentRuns.value = [{ id: 'r1', workflow: 'wf', state: 'running', created: '2026-12-28T00:00:00Z' }]

    api.watchRun('r1', { snapshot: vi.fn(), text: vi.fn(), failed: vi.fn() })
    const stream = FakeEventSource.instances[0]!

    stream.emit('identity.session.revoked', JSON.stringify({ eventId: 'evt-rev-1' }))

    expect(stream.closed).toBe(true)
    expect(authState.principal).toBeNull()
    expect(authState.sessionExpired).toBe(true)
    expect(recentRuns.value).toHaveLength(0)
  })

  it('refreshes principal and increments permissionRevision on identity.permissions.updated', async () => {
    vi.stubGlobal('EventSource', FakeEventSource)
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true
    const beforeRev = authState.permissionRevision

    vi.spyOn(api, 'currentPrincipal').mockResolvedValueOnce({
      principal: {
        ...operatorPrincipal,
        role: 'viewer',
        permissions: [...ROLE_PERMISSIONS.viewer],
      },
    })

    api.watchRun('r1', { snapshot: vi.fn(), text: vi.fn(), failed: vi.fn() })
    FakeEventSource.instances[0]!.emit('identity.permissions.updated', JSON.stringify({ eventId: 'evt-perm-1' }))

    await vi.waitFor(() => {
      expect(authState.principal?.role).toBe('viewer')
    })
    expect(authState.permissionRevision).toBeGreaterThan(beforeRev)
    expect(hasPermission('supervision.stop')).toBe(false)
  })

  it('marks sessionExpired when backend returns 401 SESSION_EXPIRED on an API call', async () => {
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true

    vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      jsonResponse({ error: 'Session expired', code: 'SESSION_EXPIRED' }, 401),
    )

    await expect(api.runs()).rejects.toBeInstanceOf(ApiError)
    expect(authState.sessionExpired).toBe(true)
    expect(authState.principal).toBeNull()
  })

  it('discards stale refreshPrincipal responses after signOut', async () => {
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true

    let resolveLate!: (value: { principal: CurrentPrincipal }) => void
    vi.spyOn(api, 'currentPrincipal').mockReturnValueOnce(
      new Promise((resolve) => {
        resolveLate = resolve
      }),
    )
    vi.spyOn(api, 'logout').mockResolvedValueOnce(undefined)

    const pendingRefresh = refreshPrincipal()
    await signOut()
    resolveLate({ principal: operatorPrincipal })
    await pendingRefresh

    expect(authState.principal).toBeNull()
  })
})

describe('Protected route guard (authNavigationGuard)', () => {
  function fakeRoute(overrides: Partial<RouteLocationNormalized>): RouteLocationNormalized {
    return {
      path: '/',
      fullPath: '/',
      name: 'home',
      meta: {},
      params: {},
      query: {},
      hash: '',
      matched: [],
      redirectedFrom: undefined,
      ...overrides,
    }
  }

  it('redirects unauthenticated visitors in multi_user mode to /login with intended route', async () => {
    vi.spyOn(api, 'authMode').mockResolvedValueOnce({ mode: 'multi_user' })
    vi.spyOn(api, 'currentPrincipal').mockRejectedValueOnce(new ApiError(401, 'Unauthorized', 'UNAUTHORIZED'))

    const result = await authNavigationGuard(
      fakeRoute({ path: '/runs/run-42', fullPath: '/runs/run-42', name: 'run' }),
    )
    expect(result).toEqual({
      name: 'login',
      query: { redirect: '/runs/run-42' },
    })
  })

  it('allows public routes (/login, /setup) when unauthenticated and preserves local mode without redirect', async () => {
    authState.mode = 'multi_user'
    authState.principal = null
    authState.initialized = true

    const publicRes = await authNavigationGuard(
      fakeRoute({ path: '/setup', fullPath: '/setup', name: 'account-setup', meta: { public: true } }),
    )
    expect(publicRes).toBe(true)

    resetAuthState()
    vi.spyOn(api, 'authMode').mockResolvedValueOnce({ mode: 'local' })
    vi.spyOn(api, 'currentPrincipal').mockRejectedValueOnce(new ApiError(401, 'Not signed in'))

    const localRes = await authNavigationGuard(fakeRoute({ path: '/runs', fullPath: '/runs', name: 'runs' }))
    expect(localRes).toBe(true)
  })
})
