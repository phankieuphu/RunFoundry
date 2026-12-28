import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type CurrentPrincipal, type SecurityAuditEvent, type User } from '@/api/client'
import { ROLE_PERMISSIONS } from '@/api/auth'
import { authState, resetAuthState } from '@/stores/auth'
import SecurityAuditView from '@/views/SecurityAuditView.vue'
import UsersView from '@/views/UsersView.vue'

const routeMock = {
  name: 'users',
  path: '/settings/users',
  fullPath: '/settings/users',
  query: {} as Record<string, string>,
  hash: '',
}

vi.mock('vue-router', () => ({
  useRoute: () => routeMock,
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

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

const viewerPrincipal: CurrentPrincipal = {
  id: 'user:viewer-1',
  kind: 'user',
  username: 'jamie',
  displayName: 'Jamie Tran',
  role: 'viewer',
  permissions: [...ROLE_PERMISSIONS.viewer],
  authMode: 'multi_user',
  sessionExpiresAt: '2026-12-29T10:00:00Z',
}

const sampleUsers: User[] = [
  {
    id: 'u-alex',
    username: 'alex',
    displayName: 'Alex Nguyen',
    email: 'alex@example.com',
    role: 'operator',
    status: 'active',
    revision: 4,
    createdAt: '2026-12-20T10:00:00Z',
    lastLoginAt: '2026-12-28T09:55:00Z',
  },
  {
    id: 'u-morgan',
    username: 'morgan',
    displayName: 'Morgan Chen',
    email: 'morgan@example.com',
    role: 'admin',
    status: 'active',
    revision: 2,
    createdAt: '2026-12-01T10:00:00Z',
    lastLoginAt: '2026-12-28T09:50:00Z',
  },
]

beforeEach(() => {
  resetAuthState()
  routeMock.query = {}
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('UsersView administration', () => {
  it('blocks non-admin users with an accessible PermissionNotice', async () => {
    authState.mode = 'multi_user'
    authState.principal = viewerPrincipal
    authState.initialized = true

    const listSpy = vi.spyOn(api, 'users')
    const wrapper = mount(UsersView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    expect(listSpy).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="users-access-denied"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="add-user-btn"]').exists()).toBe(false)
  })

  it('creates a user and displays one-time setup secret, shows role-change permission diff, and handles LAST_ADMIN_REQUIRED', async () => {
    authState.mode = 'multi_user'
    authState.principal = adminPrincipal
    authState.initialized = true

    vi.spyOn(api, 'users').mockResolvedValue({ items: [...sampleUsers], nextCursor: null })
    vi.spyOn(api, 'roles').mockResolvedValue([])
    const createSpy = vi.spyOn(api, 'createUser').mockResolvedValueOnce({
      user: {
        id: 'u-sam',
        username: 'sam',
        displayName: 'Sam Lee',
        email: 'sam@example.com',
        role: 'supervisor',
        status: 'pending',
        revision: 1,
        createdAt: '2026-12-28T10:00:00Z',
        lastLoginAt: null,
      },
      setup: {
        secret: 'ONE-TIME-SETUP-SECRET-999',
        expiresAt: '2026-12-28T10:30:00Z',
      },
    })
    const updateSpy = vi
      .spyOn(api, 'updateUser')
      .mockResolvedValueOnce({
        ...sampleUsers[0]!,
        role: 'supervisor',
        revision: 5,
      })
      .mockRejectedValueOnce(new ApiError(409, 'Last admin required', 'LAST_ADMIN_REQUIRED'))

    const wrapper = mount(UsersView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="user-row-u-alex"]').exists()).toBe(true)

    // Provision a new user
    await wrapper.get('[data-testid="add-user-btn"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="user-form-username"]').setValue('sam')
    await wrapper.get('[data-testid="user-form-display-name"]').setValue('Sam Lee')
    await wrapper.get('[data-testid="user-form-email"]').setValue('sam@example.com')
    await wrapper.get('[data-testid="user-form-role"]').setValue('supervisor')
    await wrapper.get('[data-testid="user-form"]').trigger('submit')
    await flushPromises()

    expect(createSpy).toHaveBeenCalledWith({
      username: 'sam',
      displayName: 'Sam Lee',
      email: 'sam@example.com',
      role: 'supervisor',
    })
    expect(wrapper.get('[data-testid="setup-secret-value"]').text()).toBe('ONE-TIME-SETUP-SECRET-999')
    await wrapper.get('[data-testid="setup-secret-done"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="setup-secret-value"]').exists()).toBe(false)

    // Edit Alex from Operator -> Supervisor and verify granted permissions diff is displayed
    await wrapper.get('[data-testid="edit-user-u-alex"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="user-form-role"]').setValue('supervisor')
    await flushPromises()

    expect(wrapper.find('[data-testid="role-permission-diff"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="role-diff-granted"]').text()).toContain('Edit supervision policies')
    expect(wrapper.get('[data-testid="role-diff-granted"]').text()).toContain('Authorize corrective actions')

    await wrapper.get('[data-testid="user-form-reason"]').setValue('Promoted to policy owner')
    await wrapper.get('[data-testid="user-form"]').trigger('submit')
    await flushPromises()

    expect(updateSpy).toHaveBeenCalledWith('u-alex', {
      displayName: 'Alex Nguyen',
      email: 'alex@example.com',
      role: 'supervisor',
      expectedRevision: 4,
      reason: 'Promoted to policy owner',
    })

    // Attempt to disable final admin -> surfaces LAST_ADMIN_REQUIRED clearly
    await wrapper.get('[data-testid="disable-user-u-morgan"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="disable-user-dialog"] form').trigger('submit')
    await flushPromises()

    expect(wrapper.get('[data-testid="disable-user-error"]').text()).toContain(
      'At least one active administrator is required',
    )
  })

  it('refreshes user list and surfaces notice on STALE_REVISION conflict', async () => {
    authState.mode = 'multi_user'
    authState.principal = adminPrincipal
    authState.initialized = true

    const listSpy = vi
      .spyOn(api, 'users')
      .mockResolvedValueOnce({ items: [...sampleUsers], nextCursor: null })
      .mockResolvedValueOnce({
        items: [{ ...sampleUsers[0]!, revision: 6 }, sampleUsers[1]!],
        nextCursor: null,
      })
    vi.spyOn(api, 'roles').mockResolvedValue([])
    vi.spyOn(api, 'updateUser').mockRejectedValueOnce(new ApiError(409, 'Stale', 'STALE_REVISION'))

    const wrapper = mount(UsersView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    await wrapper.get('[data-testid="edit-user-u-alex"]').trigger('click')
    await wrapper.get('[data-testid="user-form-display-name"]').setValue('Alex N.')
    await wrapper.get('[data-testid="user-form"]').trigger('submit')
    await flushPromises()

    expect(listSpy).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="user-form-error"]').text()).toContain('updated by another administrator')
  })
})

describe('SecurityAuditView', () => {
  it('blocks users without security.audit.read', async () => {
    authState.mode = 'multi_user'
    authState.principal = viewerPrincipal
    authState.initialized = true

    const auditSpy = vi.spyOn(api, 'securityAudit')
    const wrapper = mount(SecurityAuditView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    expect(auditSpy).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="audit-access-denied"]').exists()).toBe(true)
  })

  it('filters events, paginates with cursors, inspects sanitized details, and strips accidental secret keys', async () => {
    authState.mode = 'multi_user'
    authState.principal = adminPrincipal
    authState.initialized = true

    const event1: SecurityAuditEvent = {
      id: 'ev-1',
      actor: { id: 'user:admin-1', type: 'user', displayName: 'Morgan Chen', role: 'admin' },
      action: 'users.role.update',
      resourceType: 'user',
      resourceId: 'u-alex',
      outcome: 'allowed',
      reasonCode: null,
      requestId: 'req-abc',
      details: {
        previousRole: 'operator',
        nextRole: 'supervisor',
        passwordHash: 'MUST-NEVER-DISPLAY',
      },
      createdAt: '2026-12-28T10:15:00Z',
    }
    const event2: SecurityAuditEvent = {
      id: 'ev-2',
      actor: { id: 'user:viewer-1', type: 'user', displayName: 'Jamie Tran', role: 'viewer' },
      action: 'supervision.stop',
      resourceType: 'run',
      resourceId: 'run-456',
      outcome: 'denied',
      reasonCode: 'ACTION_FORBIDDEN',
      createdAt: '2026-12-28T10:10:00Z',
    }

    const auditSpy = vi
      .spyOn(api, 'securityAudit')
      .mockResolvedValueOnce({ items: [event1], nextCursor: 'cur-2' })
      .mockResolvedValueOnce({ items: [event2], nextCursor: null })

    const wrapper = mount(SecurityAuditView, {
      global: { stubs: { Teleport: true, RouterLink: { template: '<a :href="to"><slot /></a>', props: ['to'] } } },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="audit-row-ev-1"]').exists()).toBe(true)
    await wrapper.get('[data-testid="audit-inspect-ev-1"]').trigger('click')
    await flushPromises()

    const details = wrapper.get('[data-testid="audit-event-details"]')
    expect(details.text()).toContain('Morgan Chen')
    expect(details.text()).toContain('previousRole')
    expect(details.text()).not.toContain('MUST-NEVER-DISPLAY')

    // Load next cursor page
    await wrapper.get('[data-testid="audit-load-more"]').trigger('click')
    await flushPromises()
    expect(auditSpy).toHaveBeenLastCalledWith(expect.objectContaining({ cursor: 'cur-2' }))
    expect(wrapper.find('[data-testid="audit-row-ev-2"]').exists()).toBe(true)
  })
})
