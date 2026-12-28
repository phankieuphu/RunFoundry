import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type CurrentPrincipal } from '@/api/client'
import { ROLE_PERMISSIONS } from '@/api/auth'
import UserMenu from '@/components/identity/UserMenu.vue'
import { authState, resetAuthState } from '@/stores/auth'
import AccountSetupView from '@/views/AccountSetupView.vue'
import AccountView from '@/views/AccountView.vue'
import LoginView from '@/views/LoginView.vue'

const pushMock = vi.fn()
const replaceMock = vi.fn()
const routeMock = {
  name: 'login',
  path: '/login',
  fullPath: '/login',
  query: {} as Record<string, string>,
  hash: '',
}

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock, replace: replaceMock }),
  useRoute: () => routeMock,
}))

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

beforeEach(() => {
  resetAuthState()
  pushMock.mockReset()
  replaceMock.mockReset()
  routeMock.name = 'login'
  routeMock.path = '/login'
  routeMock.fullPath = '/login'
  routeMock.query = {}
  routeMock.hash = ''
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('LoginView', () => {
  it('signs in, clears password state, and redirects to intended internal route', async () => {
    authState.mode = 'multi_user'
    authState.initialized = true
    routeMock.query = { redirect: '/runs/run-123' }

    const loginSpy = vi.spyOn(api, 'login').mockResolvedValueOnce({
      principal: operatorPrincipal,
      csrfToken: 'csrf-1',
    })

    const wrapper = mount(LoginView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    // Password visibility toggle works accessibly
    const pwInput = wrapper.get('[data-testid="login-password"]')
    expect(pwInput.attributes('type')).toBe('password')
    await wrapper.get('[data-testid="login-toggle-password"]').trigger('click')
    expect(pwInput.attributes('type')).toBe('text')
    expect(wrapper.get('[data-testid="login-toggle-password"]').attributes('aria-pressed')).toBe('true')

    await wrapper.get('[data-testid="login-username"]').setValue('alex')
    await pwInput.setValue('correct-horse-battery-staple')
    await wrapper.get('[data-testid="login-form"]').trigger('submit')
    await flushPromises()

    expect(loginSpy).toHaveBeenCalledWith({
      username: 'alex',
      password: 'correct-horse-battery-staple',
    })
    expect((pwInput.element as HTMLInputElement).value).toBe('')
    expect(replaceMock).toHaveBeenCalledWith('/runs/run-123')
  })

  it('displays generic error on INVALID_CREDENTIALS and ignores external redirect URLs', async () => {
    authState.mode = 'multi_user'
    authState.initialized = true
    routeMock.query = { redirect: '//evil.example/phish' }

    vi.spyOn(api, 'login')
      .mockRejectedValueOnce(new ApiError(401, 'Bad password for user alex', 'INVALID_CREDENTIALS'))
      .mockResolvedValueOnce({ principal: operatorPrincipal })

    const wrapper = mount(LoginView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    await wrapper.get('[data-testid="login-username"]').setValue('alex')
    await wrapper.get('[data-testid="login-password"]').setValue('wrong-pass')
    await wrapper.get('[data-testid="login-form"]').trigger('submit')
    await flushPromises()

    // Generic message does not echo account-specific details
    expect(wrapper.get('[data-testid="login-error"]').text()).toBe(
      'Invalid username or password. Check your credentials and try again.',
    )

    // Second attempt succeeds -> falls back to '/' instead of '//evil.example/phish'
    await wrapper.get('[data-testid="login-password"]').setValue('valid-passphrase-15-chars')
    await wrapper.get('[data-testid="login-form"]').trigger('submit')
    await flushPromises()
    expect(replaceMock).toHaveBeenCalledWith('/')
  })
})

describe('AccountSetupView', () => {
  it('validates 15-character minimum password length and completes initial account setup', async () => {
    authState.mode = 'multi_user'
    authState.initialized = true
    routeMock.name = 'account-setup'
    const setupSpy = vi.spyOn(api, 'completeAccountSetup').mockResolvedValueOnce(undefined)

    const wrapper = mount(AccountSetupView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    await wrapper.get('[data-testid="setup-secret-input"]').setValue('setup-secret-abc')
    await wrapper.get('[data-testid="setup-password-input"]').setValue('too-short')
    await wrapper.get('[data-testid="setup-confirm-input"]').setValue('too-short')
    await wrapper.get('[data-testid="setup-form"]').trigger('submit')
    await flushPromises()

    expect(setupSpy).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('at least 15 characters')

    await wrapper.get('[data-testid="setup-password-input"]').setValue('long-secure-passphrase-123')
    await wrapper.get('[data-testid="setup-confirm-input"]').setValue('long-secure-passphrase-123')
    await wrapper.get('[data-testid="setup-form"]').trigger('submit')
    await flushPromises()

    expect(setupSpy).toHaveBeenCalledWith({
      secret: 'setup-secret-abc',
      password: 'long-secure-passphrase-123',
    })
    expect(wrapper.find('[data-testid="setup-success"]').exists()).toBe(true)
  })
})

describe('AccountView (profile, password, sessions, personal API tokens)', () => {
  it('loads sessions and tokens, creates a scoped token with one-time secret reveal, and revokes a token', async () => {
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true

    vi.spyOn(api, 'ownSessions').mockResolvedValueOnce([
      {
        id: 'sess-1',
        clientSummary: 'Chrome on macOS',
        createdAt: '2026-12-28T09:00:00Z',
        lastSeenAt: '2026-12-28T10:00:00Z',
        expiresAt: '2026-12-28T21:00:00Z',
        current: true,
      },
    ])
    vi.spyOn(api, 'personalTokens').mockResolvedValueOnce([
      {
        id: 'tok-existing',
        name: 'Nightly reporter',
        prefix: 'rf_pat_abc',
        scopes: ['runs.read'],
        createdAt: '2026-12-20T10:00:00Z',
        expiresAt: '2027-02-20T10:00:00Z',
        lastUsedAt: null,
      },
    ])
    const createTokenSpy = vi.spyOn(api, 'createPersonalToken').mockResolvedValueOnce({
      token: {
        id: 'tok-new',
        name: 'CI trigger',
        prefix: 'rf_pat_xyz',
        scopes: ['runs.read', 'supervision.read'],
        createdAt: '2026-12-28T10:05:00Z',
        expiresAt: '2027-01-27T10:05:00Z',
        lastUsedAt: null,
      },
      secret: 'rf_pat_xyz_ONE_TIME_SECRET_VALUE',
    })
    const revokeTokenSpy = vi.spyOn(api, 'revokePersonalToken').mockResolvedValueOnce(undefined)

    const wrapper = mount(AccountView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="account-display-name"]').text()).toBe('Alex Nguyen')

    // Switch to Personal API tokens tab
    await wrapper.get('[data-testid="account-tab-tokens"]').trigger('click')
    expect(wrapper.find('[data-testid="token-row-tok-existing"]').exists()).toBe(true)

    // Open Create Token dialog: admin scopes must NOT be offered to an Operator
    await wrapper.get('[data-testid="create-token-open"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="token-scope-users.manage"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="token-scope-runs.read"]').exists()).toBe(true)

    await wrapper.get('[data-testid="token-name-input"]').setValue('CI trigger')
    await wrapper.get('[data-testid="create-token-dialog"] form').trigger('submit')
    await flushPromises()

    expect(createTokenSpy).toHaveBeenCalledTimes(1)
    // The server rejects a request carrying both expiresAt and expiresInDays.
    const tokenRequest = createTokenSpy.mock.calls[0]![0]
    expect(tokenRequest.expiresInDays).toBeGreaterThan(0)
    expect(tokenRequest).not.toHaveProperty('expiresAt')
    expect(wrapper.get('[data-testid="token-secret-value"]').text()).toBe('rf_pat_xyz_ONE_TIME_SECRET_VALUE')

    // Closing dialog wipes the one-time secret
    await wrapper.get('[data-testid="token-secret-done"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="token-secret-value"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="token-row-tok-new"]').exists()).toBe(true)

    // Revoke existing token via confirmation dialog
    await wrapper.get('[data-testid="revoke-token-tok-existing"]').trigger('click')
    await wrapper.get('[data-testid="confirm-dialog-confirm"]').trigger('click')
    await flushPromises()
    expect(revokeTokenSpy).toHaveBeenCalledWith('tok-existing')
    expect(wrapper.find('[data-testid="token-row-tok-existing"]').exists()).toBe(false)
    wrapper.unmount()
  })
})

describe('UserMenu role-aware navigation and sign-out', () => {
  it('hides admin navigation for Operators and exposes Users & Access + Security audit for Admins', async () => {
    authState.mode = 'multi_user'
    authState.principal = operatorPrincipal
    authState.initialized = true

    const opMenu = mount(UserMenu, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await opMenu.get('[data-testid="user-menu-trigger"]').trigger('click')
    expect(opMenu.find('[data-testid="user-menu-profile"]').exists()).toBe(true)
    expect(opMenu.find('[data-testid="user-menu-users"]').exists()).toBe(false)
    expect(opMenu.find('[data-testid="user-menu-audit"]').exists()).toBe(false)
    opMenu.unmount()

    authState.principal = {
      ...operatorPrincipal,
      id: 'user:admin-1',
      displayName: 'Morgan Chen',
      role: 'admin',
      permissions: [...ROLE_PERMISSIONS.admin],
    }
    vi.spyOn(api, 'logout').mockResolvedValueOnce(undefined)

    const adminMenu = mount(UserMenu, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await adminMenu.get('[data-testid="user-menu-trigger"]').trigger('click')
    expect(adminMenu.find('[data-testid="user-menu-users"]').exists()).toBe(true)
    expect(adminMenu.find('[data-testid="user-menu-audit"]').exists()).toBe(true)

    await adminMenu.get('[data-testid="user-menu-signout"]').trigger('click')
    await flushPromises()
    expect(authState.principal).toBeNull()
    expect(pushMock).toHaveBeenCalledWith({ name: 'login' })
    adminMenu.unmount()
  })
})
