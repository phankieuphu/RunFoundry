import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api } from '@/api/client'
import WorkflowEditor, { type DraftStep } from '@/components/WorkflowEditor.vue'

vi.mock('@/stores/chats', () => ({ refreshChats: vi.fn() }))

function mountEditor(steps: DraftStep[], groups: { id: string; name: string }[] | Error = []) {
  if (groups instanceof Error) vi.spyOn(api, 'signalGroups').mockRejectedValue(groups)
  else vi.spyOn(api, 'signalGroups').mockResolvedValue(groups)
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

  it('offers the Signal account groups by name and saves the chosen group ID', async () => {
    const steps: DraftStep[] = [{ key: 1, id: 'notify', provider: 'signal', action: 'send', prompt: '', message: 'Done' }]
    const wrapper = mountEditor(steps, [
      { id: 'T3Bz+/==', name: 'Ops' },
      { id: 'RGV2cw==', name: 'Devs' },
    ])
    await flushPromises()

    const select = wrapper.get('[data-testid="workflow-step-signal-group"]')
    expect(select.element.tagName).toBe('SELECT')
    expect(select.findAll('option').map((o) => o.text())).toEqual(['Choose when the run starts', 'Ops', 'Devs'])
    await select.setValue('T3Bz+/==')
    expect(steps[0].groupId).toBe('T3Bz+/==')
    await select.setValue('')
    expect(steps[0].groupId).toBeUndefined()
  })

  it('keeps a group ID that is not in the list selectable', async () => {
    const steps: DraftStep[] = [{ key: 1, id: 'notify', provider: 'signal', action: 'send', prompt: '', groupId: 'b3RoZXI=', message: 'Done' }]
    const wrapper = mountEditor(steps, [{ id: 'T3Bz+/==', name: 'Ops' }])
    await flushPromises()

    const select = wrapper.get('[data-testid="workflow-step-signal-group"]')
    expect((select.element as HTMLSelectElement).value).toBe('b3RoZXI=')
    expect(select.text()).toContain('Not in your groups (b3RoZXI=)')
  })

  it('falls back to typing a group ID when the groups cannot be listed', async () => {
    const steps: DraftStep[] = [{ key: 1, id: 'notify', provider: 'signal', action: 'send', prompt: '', message: 'Done' }]
    const wrapper = mountEditor(steps, new Error('signal-cli daemon is not reachable'))
    await flushPromises()

    expect(wrapper.get('[data-testid="workflow-step-signal-group"]').element.tagName).toBe('INPUT')
    expect(wrapper.get('[data-testid="workflow-step-signal-groups-error"]').text()).toContain('not reachable')
  })
})
