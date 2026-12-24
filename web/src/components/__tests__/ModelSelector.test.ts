import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api, ApiError, type AIModel } from '@/api/client'
import ModelSelector from '@/components/ModelSelector.vue'
import { resetModelPreferencesState } from '@/composables/useModelPreferences'

const sampleModels: AIModel[] = [
  {
    id: 'claude:opus',
    name: 'Claude Opus',
    provider: 'claude',
    available: true,
    isDefault: true,
    capabilities: ['chat', 'run'],
  },
  {
    id: 'claude:sonnet',
    name: 'Claude Sonnet',
    provider: 'claude',
    available: true,
    isDefault: false,
    capabilities: ['chat', 'run'],
  },
  {
    id: 'codex:o3',
    name: 'Codex o3',
    provider: 'codex',
    available: false,
    isDefault: false,
    capabilities: ['run'],
    unavailableReason: 'Not authenticated',
  },
]

beforeEach(() => {
  resetModelPreferencesState()
})

afterEach(() => {
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})

describe('ModelSelector', () => {
  it('offers "Use workflow defaults" and clears a saved, now unavailable model', async () => {
    vi.spyOn(api, 'models').mockResolvedValue(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({ modelId: 'codex:o3', updatedAt: '2026-12-24T08:00:00Z' })
    const clear = vi.spyOn(api, 'clearModelPreference').mockResolvedValue({ modelId: null, updatedAt: null })

    const wrapper = mount(ModelSelector, { attachTo: document.body })
    await flushPromises()
    const select = wrapper.get('[data-testid="model-selector-select"]')
    expect(wrapper.find('[data-testid="model-selector-unavailable"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="model-selector-workflow-defaults"]').text()).toBe('Use workflow defaults')

    await select.setValue('')
    await flushPromises()

    expect(clear).toHaveBeenCalledTimes(1)
    expect((select.element as HTMLSelectElement).value).toBe('')
    expect(wrapper.find('[data-testid="model-selector-unavailable"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="model-selector-status"]').text()).toContain('Using workflow defaults.')
    wrapper.unmount()
  })

  it('selects "Use workflow defaults" when no model is saved', async () => {
    vi.spyOn(api, 'models').mockResolvedValue(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({ modelId: null, updatedAt: null })
    const wrapper = mount(ModelSelector, { attachTo: document.body })
    await flushPromises()
    const select = wrapper.get('[data-testid="model-selector-select"]')
    expect((select.element as HTMLSelectElement).value).toBe('')
    expect(select.text()).not.toContain('· Default')
    wrapper.unmount()
  })

  it('shows loading state, renders provider and model names, and restores saved preference', async () => {
    let resolveModels!: (value: AIModel[]) => void
    vi.spyOn(api, 'models').mockImplementation(
      () => new Promise<AIModel[]>((resolve) => (resolveModels = resolve)),
    )
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({
      modelId: 'claude:sonnet',
      updatedAt: '2026-12-24T08:00:00Z',
    })

    const wrapper = mount(ModelSelector, { attachTo: document.body })
    const select = wrapper.get('[data-testid="model-selector-select"]')
    const label = wrapper.get('label')

    // Accessible programmatic label association and loading state
    expect(label.attributes('for')).toBe(select.attributes('id'))
    expect((select.element as HTMLSelectElement).disabled).toBe(true)
    expect(select.attributes('aria-busy')).toBe('true')
    expect(select.text()).toContain('Loading models…')

    resolveModels(sampleModels)
    await flushPromises()

    expect((select.element as HTMLSelectElement).disabled).toBe(false)
    expect((select.element as HTMLSelectElement).value).toBe('claude:sonnet')
    expect(select.text()).toContain('Claude Opus (claude)')
    expect(select.text()).toContain('Claude Sonnet (claude)')
    expect(select.text()).toContain('Codex o3 (codex) — Unavailable (Not authenticated)')

    wrapper.unmount()
  })

  it('persists selection, shows saving and saved announcements, and preserves focus', async () => {
    vi.spyOn(api, 'models').mockResolvedValueOnce(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({
      modelId: 'claude:opus',
      updatedAt: '2026-12-24T08:00:00Z',
    })
    let resolveSave!: (value: { modelId: string; updatedAt: string }) => void
    const setPrefSpy = vi.spyOn(api, 'setModelPreference').mockImplementation(
      () => new Promise((resolve) => (resolveSave = resolve)),
    )

    const wrapper = mount(ModelSelector, { attachTo: document.body })
    await flushPromises()

    const select = wrapper.get('[data-testid="model-selector-select"]')
    ;(select.element as HTMLSelectElement).focus()
    await select.setValue('claude:sonnet')

    // Saving state disables select and announces in aria-live region
    expect(setPrefSpy).toHaveBeenCalledTimes(1)
    expect(setPrefSpy).toHaveBeenCalledWith('claude:sonnet')
    expect((select.element as HTMLSelectElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="model-selector-status"]').attributes('aria-live')).toBe('polite')
    expect(wrapper.get('[data-testid="model-selector-status"]').text()).toContain('Saving…')

    resolveSave({ modelId: 'claude:sonnet', updatedAt: '2026-12-24T08:05:00Z' })
    await flushPromises()

    expect((select.element as HTMLSelectElement).disabled).toBe(false)
    expect((select.element as HTMLSelectElement).value).toBe('claude:sonnet')
    expect(wrapper.get('[data-testid="model-selector-status"]').text()).toContain('Model preference saved.')
    expect(document.activeElement).toBe(select.element)

    wrapper.unmount()
  })

  it('displays empty state when no compatible models are configured', async () => {
    vi.spyOn(api, 'models').mockResolvedValueOnce([])
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({ modelId: null, updatedAt: null })

    const wrapper = mount(ModelSelector)
    await flushPromises()

    expect((wrapper.get('[data-testid="model-selector-select"]').element as HTMLSelectElement).disabled).toBe(true)
    expect(wrapper.get('[data-testid="model-selector-empty"]').text()).toContain('No compatible AI models')
  })

  it('shows unavailable saved preference without silently substituting another model', async () => {
    vi.spyOn(api, 'models').mockResolvedValueOnce(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({
      modelId: 'codex:o3',
      updatedAt: '2026-12-24T08:00:00Z',
    })

    const wrapper = mount(ModelSelector)
    await flushPromises()

    const select = wrapper.get('[data-testid="model-selector-select"]')
    expect((select.element as HTMLSelectElement).value).toBe('codex:o3')
    const warning = wrapper.get('[data-testid="model-selector-unavailable"]')
    expect(warning.attributes('role')).toBe('alert')
    expect(warning.text()).toContain('Codex o3')
    expect(warning.text()).toContain('unavailable')
  })

  it('preserves previous valid preference on failed update and retries on click', async () => {
    vi.spyOn(api, 'models').mockResolvedValueOnce(sampleModels)
    vi.spyOn(api, 'modelPreference').mockResolvedValueOnce({
      modelId: 'claude:opus',
      updatedAt: '2026-12-24T08:00:00Z',
    })
    const setPrefSpy = vi
      .spyOn(api, 'setModelPreference')
      .mockRejectedValueOnce(new ApiError(422, 'The selected model is unavailable.', 'MODEL_UNAVAILABLE'))
      .mockResolvedValueOnce({ modelId: 'claude:sonnet', updatedAt: '2026-12-24T08:06:00Z' })

    const wrapper = mount(ModelSelector)
    await flushPromises()

    const select = wrapper.get('[data-testid="model-selector-select"]')
    await select.setValue('claude:sonnet')
    await flushPromises()

    // Previous valid selection preserved
    expect((select.element as HTMLSelectElement).value).toBe('claude:opus')
    const alert = wrapper.get('[data-testid="model-selector-error"]')
    expect(alert.attributes('role')).toBe('alert')
    expect(alert.text()).toContain('The selected model is unavailable.')

    // Retry re-submits the failed model selection
    await wrapper.get('[data-testid="model-selector-retry"]').trigger('click')
    await flushPromises()

    expect(setPrefSpy).toHaveBeenCalledTimes(2)
    expect(setPrefSpy).toHaveBeenNthCalledWith(2, 'claude:sonnet')
    expect((select.element as HTMLSelectElement).value).toBe('claude:sonnet')
    expect(wrapper.find('[data-testid="model-selector-error"]').exists()).toBe(false)
  })

  it('shows unauthorized state on 401 and workflow overrides when steps declare explicit models', async () => {
    vi.spyOn(api, 'models').mockRejectedValueOnce(new ApiError(401, 'Authentication required', 'UNAUTHORIZED'))
    vi.spyOn(api, 'modelPreference').mockRejectedValueOnce(new ApiError(401, 'Authentication required', 'UNAUTHORIZED'))

    const wrapper = mount(ModelSelector, {
      props: {
        workflowSteps: [
          { id: 'plan', provider: 'claude', model: 'claude-sonnet-4', needs: [] },
          { id: 'build', provider: 'claude', needs: ['plan'] },
        ],
      },
    })
    await flushPromises()

    expect(wrapper.get('[data-testid="model-selector-unauthorized"]').attributes('role')).toBe('alert')
    expect(wrapper.get('[data-testid="model-selector-unauthorized"]').text()).toContain('runfoundry open')
    expect(wrapper.get('[data-testid="model-selector-overrides"]').text()).toContain('plan (claude-sonnet-4)')
  })
})
