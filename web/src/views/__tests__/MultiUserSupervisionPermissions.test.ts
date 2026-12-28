import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import {
  api,
  type CurrentPrincipal,
  type Run,
  type SupervisedExecution,
  type Workflow,
} from '@/api/client'
import { ROLE_PERMISSIONS } from '@/api/auth'
import { resetModelPreferencesState } from '@/composables/useModelPreferences'
import { resetRuntimeInfoState } from '@/composables/useRuntimeInfo'
import { resetSupervisionState } from '@/composables/useSupervision'
import { authState, handleIdentitySSEEvent, resetAuthState } from '@/stores/auth'
import { resetChatSupervisionStore } from '@/stores/chats'
import ChatsView from '@/views/ChatsView.vue'
import NewRunView from '@/views/NewRunView.vue'
import RunView from '@/views/RunView.vue'

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
}))

const sampleWorkflow: Workflow = {
  id: 'release-pipeline',
  version: 2,
  steps: [
    { id: 'plan', provider: 'claude', needs: [] },
    { id: 'merge-pr', provider: 'github', action: 'create_pull_request', needs: ['plan'] },
  ],
}

function makePrincipal(role: 'viewer' | 'operator' | 'supervisor' | 'admin'): CurrentPrincipal {
  return {
    id: `user:${role}-1`,
    kind: 'user',
    username: role,
    displayName: `${role[0]!.toUpperCase()}${role.slice(1)} User`,
    role,
    permissions: [...ROLE_PERMISSIONS[role]],
    authMode: 'multi_user',
    sessionExpiresAt: '2026-12-29T10:00:00Z',
  }
}

function makeRun(overrides: Partial<Run> = {}): Run {
  return {
    id: 'run-rbac-1',
    workflow: 'release-pipeline',
    state: 'running',
    created: '2026-12-28T10:00:00Z',
    brief: 'Verify RBAC supervision',
    supervision: {
      runId: 'run-rbac-1',
      sessionId: 'sess-sup-1',
      status: 'waiting_for_user',
      eligible: false,
      reason: null,
      revision: 12,
      updatedAt: '2026-12-28T10:00:04Z',
    },
    steps: sampleWorkflow.steps,
    attempts: [],
    blocked: [],
    continuable: [],
    ...overrides,
  }
}

beforeEach(() => {
  resetAuthState()
  resetModelPreferencesState()
  resetRuntimeInfoState()
  resetSupervisionState()
  resetChatSupervisionStore()
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('Permission-aware supervision controls and attribution', () => {
  it('shows read-only Viewer experience on RunView with individual actor attribution and hides mutation controls', async () => {
    authState.mode = 'multi_user'
    authState.principal = makePrincipal('viewer')
    authState.initialized = true

    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })
    vi.spyOn(api, 'supervisedExecution').mockResolvedValue({
      runId: 'run-rbac-1',
      status: 'paused',
      revision: 12,
      currentStepId: 'merge-pr',
      retryCount: 0,
      loopIteration: 0,
      nextAttemptAt: null,
      allowedCommands: [],
      intervention: {
        id: 'int-123',
        reason: 'approval_required',
        message: 'A required pull request approval is missing.',
        details: { prUrl: 'https://github.com/org/repo/pull/42' },
        availableResolutions: [],
        deadlineAt: null,
      },
      updatedAt: '2026-12-28T10:00:04Z',
    })
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({
      items: [
        {
          id: 'dec-1',
          runId: 'run-rbac-1',
          stepId: 'merge-pr',
          action: 'retry',
          source: 'human',
          explanation: 'Requested a recheck after conflict resolution.',
          errorCategory: null,
          outcome: 'succeeded',
          createdAt: '2026-12-28T10:14:21Z',
          actor: { id: 'user:op-1', type: 'user', displayName: 'Alex Nguyen', role: 'operator' },
        },
        {
          id: 'dec-2',
          runId: 'run-rbac-1',
          stepId: 'merge-pr',
          action: 'retry',
          source: 'default',
          explanation: 'Scheduled retry dispatched.',
          errorCategory: 'network_timeout',
          outcome: 'succeeded',
          createdAt: '2026-12-28T10:14:24Z',
          actor: { id: 'system:scheduler', type: 'system', displayName: 'Scheduler', role: null },
          initiatedBy: { id: 'user:op-1', type: 'user', displayName: 'Alex Nguyen', role: 'operator' },
        },
      ],
      nextCursor: null,
    })
    vi.spyOn(api, 'watchRun').mockImplementation((_id, handlers) => {
      handlers.snapshot(makeRun())
      return vi.fn()
    })

    const wrapper = mount(RunView, {
      props: { id: 'run-rbac-1' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          PipelineGraph: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    // Generic run mutation controls are hidden for Viewer
    expect(wrapper.find('[data-testid="run-pause"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="run-cancel"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="run-new-run-link"]').exists()).toBe(false)

    // Intervention shows Viewer permission notice and keeps View PR visible, without command buttons or note input
    expect(wrapper.get('[data-testid="intervention-permission-notice"]').text()).toContain(
      'Your Viewer role allows you to inspect this run',
    )
    expect(wrapper.find('[data-testid="intervention-view-pr"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="intervention-note-input"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="execution-command-bar"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="execution-readonly-notice"]').exists()).toBe(true)

    // Individual and system-initiated-by actor attribution renders in decision history
    const decisionTexts = wrapper.findAll('[data-testid="decision-attribution"]').map((el) => el.text())
    expect(decisionTexts.some((t) => t.includes('Alex Nguyen'))).toBe(true)
    expect(decisionTexts.some((t) => t.includes('Scheduler') && t.includes('Initiated by') && t.includes('Alex Nguyen'))).toBe(true)
    wrapper.unmount()
  })

  it('refreshes allowedCommands on identity.permissions.updated even when execution revision does not change', async () => {
    authState.mode = 'multi_user'
    authState.principal = makePrincipal('viewer')
    authState.initialized = true

    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })

    const viewerExec: SupervisedExecution = {
      runId: 'run-rbac-1',
      status: 'paused',
      revision: 12,
      currentStepId: 'merge-pr',
      retryCount: 0,
      loopIteration: 0,
      nextAttemptAt: null,
      allowedCommands: [],
      intervention: null,
      updatedAt: '2026-12-28T10:00:04Z',
    }
    const operatorExecSameRevision: SupervisedExecution = {
      ...viewerExec,
      revision: 12, // Identical revision!
      allowedCommands: ['resume', 'stop'],
    }
    const execSpy = vi
      .spyOn(api, 'supervisedExecution')
      .mockResolvedValueOnce(viewerExec)
      .mockResolvedValue(operatorExecSameRevision)
    vi.spyOn(api, 'supervision').mockResolvedValue(makeRun().supervision!)
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({ items: [], nextCursor: null })
    vi.spyOn(api, 'watchRun').mockImplementation((_id, handlers) => {
      handlers.snapshot(makeRun())
      return vi.fn()
    })
    vi.spyOn(api, 'currentPrincipal').mockResolvedValueOnce({
      principal: makePrincipal('operator'),
    })

    const wrapper = mount(RunView, {
      props: { id: 'run-rbac-1' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          PipelineGraph: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="exec-cmd-resume"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="exec-cmd-stop"]').exists()).toBe(false)

    // Promote user to Operator via SSE identity.permissions.updated
    handleIdentitySSEEvent({ type: 'identity.permissions.updated', eventId: 'evt-up-1' })
    await flushPromises()

    expect(execSpy.mock.calls.length).toBeGreaterThanOrEqual(2)
    expect(wrapper.find('[data-testid="exec-cmd-resume"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="exec-cmd-stop"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('restricts NewRunView policy editor for Operators (read-only) and blocks Viewers from starting runs', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'workflow').mockResolvedValue(sampleWorkflow)

    // Viewer cannot start a run
    authState.mode = 'multi_user'
    authState.principal = makePrincipal('viewer')
    authState.initialized = true

    const viewerWrapper = mount(NewRunView, {
      props: { id: 'release-pipeline' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          WorkspacePicker: { template: '<div />' },
          RunAccounts: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(viewerWrapper.find('[data-testid="new-run-permission-notice"]').exists()).toBe(true)
    await viewerWrapper.get('[data-testid="new-run-brief"]').setValue('Attempt start')
    expect((viewerWrapper.get('[data-testid="new-run-submit"]').element as HTMLButtonElement).disabled).toBe(true)
    viewerWrapper.unmount()

    // Operator can start a run, but policy editor is read-only
    authState.principal = makePrincipal('operator')
    const opWrapper = mount(NewRunView, {
      props: { id: 'release-pipeline' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          WorkspacePicker: { template: '<div />' },
          RunAccounts: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(opWrapper.find('[data-testid="new-run-permission-notice"]').exists()).toBe(false)
    await opWrapper.get('[data-testid="new-run-customize-policy"]').trigger('click')
    expect(opWrapper.find('[data-testid="supervision-policy-readonly-notice"]').exists()).toBe(true)
    expect(
      (opWrapper.get('[data-testid="supervision-instructions-input"]').element as HTMLTextAreaElement).disabled,
    ).toBe(true)
    opWrapper.unmount()
  })

  it('hides Supervise toggle in ChatsView for Viewers and keeps policy read-only for Operators', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'workflows').mockResolvedValue([sampleWorkflow])
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })

    authState.mode = 'multi_user'
    authState.principal = makePrincipal('viewer')
    authState.initialized = true

    const viewerChats = mount(ChatsView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()
    expect(viewerChats.find('[data-testid="chats-supervision-section"]').exists()).toBe(false)
    viewerChats.unmount()

    authState.principal = makePrincipal('operator')
    const opChats = mount(ChatsView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()
    await opChats.get('[data-testid="supervise-toggle"]').trigger('click')
    expect(opChats.find('[data-testid="supervision-policy-readonly-notice"]').exists()).toBe(true)
    opChats.unmount()
  })
})
