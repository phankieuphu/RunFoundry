import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import { api, SIGN_IN_HINT } from '@/api/client'
import { createDefaultSupervisionConfig, type SupervisionConfig } from '@/api/supervision'
import SuperviseToggle from '@/components/supervision/SuperviseToggle.vue'
import SupervisionConfigPanel from '@/components/supervision/SupervisionConfigPanel.vue'

afterEach(() => {
  vi.restoreAllMocks()
})

describe('SuperviseToggle', () => {
  it('toggles state via accessible switch role and displays sign-in guidance when required', async () => {
    const wrapper = mount(SuperviseToggle, {
      props: {
        modelValue: false,
        requiresSignIn: true,
      },
    })

    const btn = wrapper.get('[data-testid="supervise-toggle"]')
    expect(btn.attributes('role')).toBe('switch')
    expect(btn.attributes('aria-checked')).toBe('false')
    expect(wrapper.find('[data-testid="supervise-auth-notice"]').exists()).toBe(false)

    await btn.trigger('click')
    expect(wrapper.emitted('update:modelValue')).toEqual([[true]])

    await wrapper.setProps({ modelValue: true })
    expect(btn.attributes('aria-checked')).toBe('true')
    const auth = wrapper.get('[data-testid="supervise-auth-notice"]')
    expect(auth.attributes('role')).toBe('alert')
    expect(auth.text()).toBe(SIGN_IN_HINT)
  })
})

describe('SupervisionConfigPanel, rule editor, retry policy, and validation', () => {
  function mountStatefulPanel(initial?: SupervisionConfig) {
    const config = ref<SupervisionConfig>(initial ?? createDefaultSupervisionConfig(true))
    const wrapper = mount(
      {
        components: { SupervisionConfigPanel },
        setup() {
          return { config }
        },
        template: '<SupervisionConfigPanel v-model="config" workflow-id="feature-impl" :step-ids="[\'build\', \'create-pr\']" />',
      },
    )
    return { wrapper, config }
  }

  it('edits instructions, retry settings, limits, and capabilities while updating summary', async () => {
    const { wrapper, config } = mountStatefulPanel()

    await wrapper.get('[data-testid="supervision-instructions-input"]').setValue('Pause if approval is missing.')
    expect(config.value.instructions).toBe('Pause if approval is missing.')

    // Open Advanced settings
    await wrapper.get('[data-testid="toggle-advanced-settings"]').trigger('click')
    expect(wrapper.find('[data-testid="advanced-settings-section"]').exists()).toBe(true)

    await wrapper.get('[data-testid="retry-max-input"]').setValue('4')
    await wrapper.get('[data-testid="retry-initial-delay-input"]').setValue('10')
    await wrapper.get('[data-testid="retry-backoff-select"]').setValue('linear')
    await wrapper.get('[data-testid="retry-fallback-select"]').setValue('stop')

    expect(config.value.retryPolicy.maxRetries).toBe(4)
    expect(config.value.retryPolicy.initialDelaySeconds).toBe(10)
    expect(config.value.retryPolicy.backoff).toBe('linear')
    expect(config.value.retryPolicy.fallback).toBe('stop')
    expect(wrapper.get('[data-testid="retry-schedule-preview"]').text()).toContain('Retry 1: 10s → Retry 2: 20s')
    expect(wrapper.get('[data-testid="supervision-retry-summary"]').text()).toContain('Stop workflow')

    // Toggle eligible category and limits
    // Only transient categories are offered: the backend never retries the rest.
    expect(wrapper.find('[data-testid="retry-category-ci_failed"]').exists()).toBe(false)
    await wrapper.get('[data-testid="retry-category-server_error"]').setValue(false)
    expect(config.value.retryPolicy.eligibleErrors).not.toContain('server_error')
    await wrapper.get('[data-testid="retry-category-server_error"]').setValue(true)
    expect(config.value.retryPolicy.eligibleErrors).toContain('server_error')

    await wrapper.get('[data-testid="limits-max-loops-input"]').setValue('50')
    expect(config.value.limits.maxLoopIterations).toBe(50)

    // Capability warning displays when requesting auto_fix
    await wrapper.get('[data-testid="capability-auto_fix"]').setValue(true)
    expect(config.value.requestedCapabilities).toContain('auto_fix')
    expect(wrapper.get('[data-testid="supervision-validation-warnings"]').text()).toContain('safety guard')
  })

  it('adds, edits, nests AND/OR conditions, adds Else-If/Else, adds While loops, reorders, and removes rules', async () => {
    const { wrapper, config } = mountStatefulPanel()

    await wrapper.get('[data-testid="toggle-configure-rules"]').trigger('click')
    expect(wrapper.get('[data-testid="rules-empty"]').text()).toContain('No custom rules configured')

    // Add conditional rule
    await wrapper.get('[data-testid="add-conditional-rule"]').trigger('click')
    expect(config.value.rules).toHaveLength(1)
    const firstId = config.value.rules[0]!.id

    // Combine leaf condition into AND group
    await wrapper.get('[data-testid="condition-add-and"]').trigger('click')
    expect(wrapper.find('[data-testid="condition-group"]').exists()).toBe(true)
    expect('all' in config.value.rules[0]!.condition).toBe(true)

    // Switch to OR
    await wrapper.get('[data-testid="condition-group-any"]').trigger('click')
    expect('any' in config.value.rules[0]!.condition).toBe(true)

    // Add ELSE IF and ELSE branches
    await wrapper.get('[data-testid="rule-add-elseif-0"]').trigger('click')
    await wrapper.get('[data-testid="rule-add-else-0"]').trigger('click')
    expect(wrapper.find('[data-testid="rule-0-elseif-0"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="rule-0-else"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="rule-preview-0"]').text()).toContain('ELSE IF')
    expect(wrapper.get('[data-testid="rule-preview-0"]').text()).toContain('ELSE')

    // Add While loop rule
    await wrapper.get('[data-testid="add-while-rule"]').trigger('click')
    expect(config.value.rules).toHaveLength(2)
    const secondId = config.value.rules[1]!.id
    expect(config.value.rules[1]!.type).toBe('while')

    await wrapper.get('[data-testid="loop-max-iterations-input"]').setValue('15')
    expect(config.value.rules[1]!.type === 'while' && config.value.rules[1]!.maxIterations).toBe(15)
    expect(wrapper.get('[data-testid="loop-preview"]').text()).toContain('max 15 iterations')

    // Reorder rules via keyboard-accessible Move Up button
    await wrapper.get('[data-testid="rule-move-up-1"]').trigger('click')
    expect(config.value.rules[0]!.id).toBe(secondId)
    expect(config.value.rules[1]!.id).toBe(firstId)

    // Remove first rule
    await wrapper.get('[data-testid="rule-remove-0"]').trigger('click')
    expect(config.value.rules).toHaveLength(1)
    expect(config.value.rules[0]!.id).toBe(firstId)
  })

  it('runs server validation and maps errors back to the exact rule and summary', async () => {
    const validateSpy = vi
      .spyOn(api, 'validateSupervision')
      .mockResolvedValueOnce({
        valid: false,
        errors: [
          {
            path: 'rules[0].condition.field',
            code: 'UNKNOWN_FIELD',
            message: 'The selected field is unavailable.',
          },
        ],
        warnings: [],
      })
      .mockResolvedValueOnce({ valid: true, errors: [], warnings: [] })

    const { wrapper } = mountStatefulPanel()
    await wrapper.get('[data-testid="toggle-configure-rules"]').trigger('click')
    await wrapper.get('[data-testid="add-conditional-rule"]').trigger('click')

    await wrapper.get('[data-testid="validate-supervision-btn"]').trigger('click')
    await flushPromises()

    expect(validateSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="supervision-validation-errors"]').text()).toContain('The selected field is unavailable.')
    expect(wrapper.get('[data-testid="rule-errors-0"]').text()).toContain('The selected field is unavailable.')

    // Second validation succeeds
    await wrapper.get('[data-testid="validate-supervision-btn"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="supervision-validate-ok"]').text()).toContain('Policy validated successfully')
  })
})
