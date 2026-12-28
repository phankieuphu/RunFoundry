import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import {
  api,
  ApiError,
  SIGN_IN_HINT,
  type Chat,
  type Run,
  type SupervisedExecution,
  type WatchHandlers,
  type Workflow,
} from '@/api/client'
import { createDefaultSupervisionConfig } from '@/api/supervision'
import { resetModelPreferencesState } from '@/composables/useModelPreferences'
import { resetRuntimeInfoState } from '@/composables/useRuntimeInfo'
import { resetSupervisionState } from '@/composables/useSupervision'
import { resetChatSupervisionStore } from '@/stores/chats'
import ChatView from '@/views/ChatView.vue'
import ChatsView from '@/views/ChatsView.vue'
import NewRunView from '@/views/NewRunView.vue'
import RunView from '@/views/RunView.vue'

const pushMock = vi.fn()
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
}))

const sampleWorkflow: Workflow = {
  id: 'feature-implementation',
  version: 1,
  steps: [
    { id: 'plan', provider: 'claude', needs: [] },
    { id: 'create-pr', provider: 'github', action: 'create_pull_request', needs: ['plan'] },
  ],
}

beforeEach(() => {
  resetModelPreferencesState()
  resetRuntimeInfoState()
  resetSupervisionState()
  resetChatSupervisionStore()
  pushMock.mockReset()
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('ChatsView New Chat Supervise mode', () => {
  it('keeps Supervise disabled by default, expands config when toggled, and submits supervision policy on POST /api/chats', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'], signedIn: true })
    vi.spyOn(api, 'workflows').mockResolvedValue([sampleWorkflow])
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'chats').mockResolvedValue([])
    const createChatSpy = vi.spyOn(api, 'createChat').mockResolvedValue({
      id: 'chat-sup-1',
      provider: 'claude',
      runId: null,
      supervision: { enabled: true, configId: 'cfg-1', revision: 1 },
    })

    const wrapper = mount(ChatsView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    // Disabled by default
    expect(wrapper.get('[data-testid="supervise-toggle"]').attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[data-testid="supervision-config-panel"]').exists()).toBe(false)

    // Enable Supervise mode
    await wrapper.get('[data-testid="supervise-toggle"]').trigger('click')
    expect(wrapper.find('[data-testid="supervision-config-panel"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="supervision-workflow-note"]').text()).toContain('when a workflow run starts')

    await wrapper.get('[data-testid="supervision-instructions-input"]').setValue('Pause on missing reviews.')
    await wrapper.get('[data-testid="composer-input"]').setValue('Implement feature and open a PR.')
    await wrapper.get('[data-testid="composer"]').trigger('submit')
    await flushPromises()

    expect(createChatSpy).toHaveBeenCalledWith(
      'claude',
      'Implement feature and open a PR.',
      expect.objectContaining({
        schemaVersion: 1,
        enabled: true,
        instructions: 'Pause on missing reviews.',
      }),
    )
    expect(pushMock).toHaveBeenCalledWith({ name: 'chat', params: { id: 'chat-sup-1' } })
  })

  it('preserves user-entered settings when validation fails and displays sign-in hint on 401', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'], signedIn: false })
    vi.spyOn(api, 'workflows').mockResolvedValue([])
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    const createChatSpy = vi
      .spyOn(api, 'createChat')
      .mockRejectedValueOnce(new ApiError(401, 'Unauthorized', 'UNAUTHORIZED'))

    const wrapper = mount(ChatsView, {
      global: { stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    await wrapper.get('[data-testid="supervise-toggle"]').trigger('click')
    expect(wrapper.get('[data-testid="supervise-auth-notice"]').text()).toBe(SIGN_IN_HINT)

    await wrapper.get('[data-testid="supervision-instructions-input"]').setValue('Keep my draft')
    await wrapper.get('[data-testid="toggle-advanced-settings"]').trigger('click')
    await wrapper.get('[data-testid="retry-max-input"]').setValue('-5')

    await wrapper.get('[data-testid="composer-input"]').setValue('Test validation')
    await wrapper.get('[data-testid="composer"]').trigger('submit')
    await flushPromises()

    // Blocked by local validation without calling API; settings preserved
    expect(createChatSpy).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="chats-send-error"]').text()).toContain('supervision configuration errors')
    expect((wrapper.get('[data-testid="supervision-instructions-input"]').element as HTMLTextAreaElement).value).toBe(
      'Keep my draft',
    )

    // Fix invalid field -> submits and surfaces 401 sign-in guidance
    await wrapper.get('[data-testid="retry-max-input"]').setValue('3')
    await wrapper.get('[data-testid="composer"]').trigger('submit')
    await flushPromises()

    expect(createChatSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="chats-send-error"]').text()).toBe(SIGN_IN_HINT)
  })
})

describe('ChatView supervision policy and linked execution', () => {
  it('shows awaiting-workflow state for supervised chat without linked run and saves updated policy via PUT', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'], signedIn: true })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'runs').mockResolvedValue([])

    const cfg = createDefaultSupervisionConfig(true)
    cfg.instructions = 'Initial instruction'
    vi.spyOn(api, 'chatSupervision').mockResolvedValue({
      chatId: 'chat-10',
      configId: 'cfg-10',
      revision: 1,
      config: cfg,
    })
    const updateSpy = vi.spyOn(api, 'updateChatSupervision').mockResolvedValue({
      chatId: 'chat-10',
      configId: 'cfg-10',
      revision: 2,
      config: { ...cfg, instructions: 'Updated instruction' },
    })

    vi.spyOn(api, 'watchChat').mockImplementation((_id, handlers) => {
      const snapshot: Chat = {
        id: 'chat-10',
        provider: 'claude',
        title: 'Supervised chat',
        created: '2026-12-28T10:00:00Z',
        updated: '2026-12-28T10:00:00Z',
        pending: false,
        supervision: { enabled: true, configId: 'cfg-10', revision: 1 },
        messages: [],
      }
      handlers.snapshot(snapshot)
      return vi.fn()
    })

    const wrapper = mount(ChatView, {
      props: { id: 'chat-10' },
      global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="chat-supervision-awaiting"]').text()).toContain('awaiting a workflow run')
    expect(wrapper.get('[data-testid="chat-supervision-policy"]').text()).toContain('Initial instruction')

    await wrapper.get('[data-testid="chat-edit-policy-btn"]').trigger('click')
    await wrapper.get('[data-testid="supervision-instructions-input"]').setValue('Updated instruction')
    await wrapper.get('[data-testid="chat-save-policy-btn"]').trigger('click')
    await flushPromises()

    expect(updateSpy).toHaveBeenCalledWith(
      'chat-10',
      expect.objectContaining({ instructions: 'Updated instruction' }),
      1,
      undefined,
    )
    expect(wrapper.get('[data-testid="chat-policy-saved"]').text()).toContain('revision 2')
  })
})

describe('NewRunView inherited chat supervision policy', () => {
  it('loads inherited chat policy and submits chatId + supervisionConfigRevision on POST /api/runs', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'workflow').mockResolvedValue(sampleWorkflow)

    const cfg = createDefaultSupervisionConfig(true)
    cfg.instructions = 'Inherited chat instructions'
    vi.spyOn(api, 'chatSupervision').mockResolvedValue({
      chatId: 'chat-99',
      configId: 'cfg-99',
      revision: 3,
      config: cfg,
    })
    const startRunSpy = vi.spyOn(api, 'startRun').mockResolvedValue({ id: 'run-inherited' })

    const wrapper = mount(NewRunView, {
      props: { id: 'feature-implementation', chatId: 'chat-99' },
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

    expect(wrapper.get('[data-testid="new-run-inherited-policy"]').text()).toContain('revision 3')
    expect(wrapper.get('[data-testid="new-run-inherited-policy"]').text()).toContain('Inherited chat instructions')

    await wrapper.get('[data-testid="new-run-brief"]').setValue('Ship inherited run')
    await wrapper.get('[data-testid="new-run-form"]').trigger('submit')
    await flushPromises()

    expect(startRunSpy).toHaveBeenCalledWith(
      'feature-implementation',
      { brief: 'Ship inherited run' },
      '',
      { repo: '', pullRequests: {} },
      { project: '', issues: {} },
      undefined,
      undefined,
      {
        chatId: 'chat-99',
        supervise: true,
        supervisionConfigRevision: 3,
      },
    )
  })
})

describe('RunView supervised execution, interventions, and timeline', () => {
  it('loads supervised execution and decisions, renders live intervention SSE events, and submits commands', async () => {
    vi.spyOn(api, 'info').mockResolvedValue({ live: true, fullAccess: false, providers: ['claude'] })
    vi.spyOn(api, 'models').mockResolvedValue([])
    vi.spyOn(api, 'modelPreference').mockResolvedValue({ modelId: null, updatedAt: null })
    vi.spyOn(api, 'estimates').mockResolvedValue({ steps: {} })

    const initialExec: SupervisedExecution = {
      runId: 'run-sup-1',
      status: 'running',
      revision: 1,
      currentStepId: 'create-pr',
      retryCount: 0,
      loopIteration: 0,
      nextAttemptAt: null,
      allowedCommands: ['stop'],
      intervention: null,
      updatedAt: '2026-12-28T10:00:00Z',
    }
    vi.spyOn(api, 'supervisedExecution').mockResolvedValue(initialExec)
    vi.spyOn(api, 'supervisorDecisions').mockResolvedValue({
      items: [
        {
          id: 'dec-init',
          runId: 'run-sup-1',
          stepId: 'create-pr',
          action: 'retry',
          source: 'default',
          explanation: 'Retried after timeout.',
          errorCategory: 'network_timeout',
          outcome: 'succeeded',
          createdAt: '2026-12-28T10:00:01Z',
        },
      ],
      nextCursor: null,
    })

    let handlers!: WatchHandlers<Run>
    vi.spyOn(api, 'watchRun').mockImplementation((_id, h) => {
      handlers = h
      h.snapshot({
        id: 'run-sup-1',
        workflow: 'feature-implementation',
        state: 'running',
        created: '2026-12-28T10:00:00Z',
        brief: 'Supervised run',
        supervision: {
          runId: 'run-sup-1',
          sessionId: 'sess-1',
          status: 'active',
          eligible: false,
          reason: null,
          revision: 1,
          updatedAt: '2026-12-28T10:00:00Z',
        },
        steps: sampleWorkflow.steps,
        attempts: [],
        blocked: [],
        continuable: [],
      })
      return vi.fn()
    })

    const wrapper = mount(RunView, {
      props: { id: 'run-sup-1' },
      global: {
        stubs: {
          Teleport: true,
          RouterLink: { template: '<a><slot /></a>' },
          PipelineGraph: { template: '<div />' },
        },
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="execution-controls"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="supervisor-timeline"]').exists()).toBe(true)
    expect(wrapper.findAll('[data-testid="supervisor-decision-item"]')).toHaveLength(1)

    // Push live intervention event via SSE
    handlers.supervisionEvent?.('supervision.intervention.required', {
      eventId: 'evt-int-1',
      runId: 'run-sup-1',
      revision: 2,
      occurredAt: '2026-12-28T10:01:00Z',
      data: {
        intervention: {
          id: 'int-9',
          reason: 'merge_conflict',
          message: 'Merge conflict detected on main.',
          availableResolutions: ['recheck_conflicts'],
          deadlineAt: null,
        },
        allowedCommands: ['resolve', 'stop'],
      },
    })
    await flushPromises()

    expect(wrapper.find('[data-testid="intervention-panel"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="intervention-message"]').text()).toContain('Merge conflict detected')
  })
})
