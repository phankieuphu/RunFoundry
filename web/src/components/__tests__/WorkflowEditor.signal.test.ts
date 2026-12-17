import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api } from '@/api/client'
import WorkflowEditor, { type DraftStep } from '@/components/WorkflowEditor.vue'

vi.mock('@/stores/chats', () => ({ refreshChats: vi.fn() }))

function mountEditor(steps: DraftStep[]) {
  vi.spyOn(api, 'library').mockResolvedValue([])
  vi.spyOn(api, 'profiles').mockResolvedValue([])
  vi.spyOn(api, 'githubAccounts').mockResolvedValue([])
  return mount(WorkflowEditor, {
    props: {
      adding: false,
      editId: 'notify-flow',
      draftId: 'notify-flow',
      retries: 0,
      steps,
      liveAgent: false,
      providers: ['claude'],
      workflows: [],
      loading: false,
      ready: true,
      saving: false,
      error: '',
      yaml: '',
    },
    global: { stubs: { Teleport: true, RouterLink: { template: '<a><slot /></a>' } } },
  })
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe('WorkflowEditor Signal steps', () => {
  it('edits a Signal step as a message, not an AI prompt, and saves it without a prompt', async () => {
    const steps: DraftStep[] = [
      { key: 1, id: 'notify', provider: 'signal', action: 'send', prompt: '', groupId: 'YWJj+/ZA==', message: 'Done: {{ input.brief }}' },
    ]
    const wrapper = mountEditor(steps)
    await flushPromises()

    expect(wrapper.find('[data-testid="workflow-step-signal-message"]').exists()).toBe(true)
    expect(wrapper.find('#wf-step-prompt').exists()).toBe(false)
    expect((wrapper.find('[data-testid="workflow-step-signal-group"]').element as HTMLInputElement).value).toBe('YWJj+/ZA==')
    expect(wrapper.text()).toContain('signal · Send message')

    await wrapper.find('[data-testid="workflow-editor"]').trigger('submit')
    expect(wrapper.emitted('save')).toHaveLength(1)
  })

  it('does not save a workflow whose Signal step has no message', async () => {
    // The selected step relies on native `required`; another invalid step is selected instead of saving.
    const steps: DraftStep[] = [
      { key: 1, id: 'report', provider: 'claude', prompt: 'Summarize {{ input.brief }}' },
      { key: 2, id: 'notify', provider: 'signal', action: 'send', prompt: '', message: '  ' },
    ]
    const wrapper = mountEditor(steps)
    await flushPromises()

    await wrapper.find('[data-testid="workflow-editor"]').trigger('submit')
    expect(wrapper.emitted('save')).toBeUndefined()
    const message = wrapper.find('[data-testid="workflow-step-signal-message"]')
    expect(message.exists()).toBe(true)
    expect(message.attributes('required')).toBeDefined()
  })
})
