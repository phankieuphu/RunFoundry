import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ConfirmDialog from '@/components/ConfirmDialog.vue'

afterEach(() => {
  document.body.innerHTML = ''
})

describe('ConfirmDialog accessibility and focus management', () => {
  it('links aria-labelledby and aria-describedby, moves focus to Cancel on open, and restores focus on cancel', async () => {
    const trigger = document.createElement('button')
    trigger.textContent = 'Retry step'
    document.body.appendChild(trigger)
    trigger.focus()
    expect(document.activeElement).toBe(trigger)

    const wrapper = mount(ConfirmDialog, {
      attachTo: document.body,
      props: {
        open: false,
        title: 'Retry Signal notification?',
        message: 'Retrying could send a duplicate message.',
        cancelLabel: 'Cancel',
        confirmLabel: 'Confirm resend',
        danger: true,
      },
    })

    await wrapper.setProps({ open: true })
    await flushPromises()

    const dialog = wrapper.get('[data-testid="confirm-dialog"]')
    const labelledBy = dialog.attributes('aria-labelledby')
    const describedBy = dialog.attributes('aria-describedby')
    expect(labelledBy).toBeTruthy()
    expect(describedBy).toBeTruthy()
    expect(dialog.get(`#${labelledBy}`).text()).toBe('Retry Signal notification?')
    expect(dialog.get(`#${describedBy}`).text()).toBe('Retrying could send a duplicate message.')

    // Focus lands on the safe Cancel button when opened
    const cancelBtn = wrapper.get('[data-testid="confirm-dialog-cancel"]').element as HTMLButtonElement
    const confirmBtn = wrapper.get('[data-testid="confirm-dialog-confirm"]').element as HTMLButtonElement
    expect(document.activeElement).toBe(cancelBtn)

    // Tab cycles from Confirm back to Cancel and Shift+Tab cycles from Cancel to Confirm
    await dialog.trigger('keydown', { key: 'Tab', shiftKey: true })
    expect(document.activeElement).toBe(confirmBtn)
    await dialog.trigger('keydown', { key: 'Tab' })
    expect(document.activeElement).toBe(cancelBtn)

    // Escape emits cancel
    await dialog.trigger('keydown', { key: 'Escape' })
    expect(wrapper.emitted('cancel')).toHaveLength(1)

    // Closing the dialog restores focus to the triggering control
    await wrapper.setProps({ open: false })
    await flushPromises()
    expect(document.activeElement).toBe(trigger)

    wrapper.unmount()
  })

  it('prevents cancellation and double-confirm while busy, and announces errors with role="alert"', async () => {
    const wrapper = mount(ConfirmDialog, {
      attachTo: document.body,
      props: {
        open: true,
        title: 'Retry Signal notification?',
        message: 'Retrying could send a duplicate message.',
        cancelLabel: 'Cancel',
        confirmLabel: 'Confirm resend',
        danger: true,
        busy: true,
        error: 'Run is currently busy.',
      },
    })
    await flushPromises()

    const dialog = wrapper.get('[data-testid="confirm-dialog"]')
    const cancelBtn = wrapper.get('[data-testid="confirm-dialog-cancel"]')
    const confirmBtn = wrapper.get('[data-testid="confirm-dialog-confirm"]')

    expect((cancelBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect((confirmBtn.element as HTMLButtonElement).disabled).toBe(true)
    expect(confirmBtn.attributes('aria-busy')).toBe('true')

    const alert = wrapper.get('[data-testid="confirm-dialog-error"]')
    expect(alert.attributes('role')).toBe('alert')
    expect(alert.text()).toContain('Run is currently busy.')

    await dialog.trigger('keydown', { key: 'Escape' })
    await dialog.trigger('click')
    expect(wrapper.emitted('cancel')).toBeUndefined()

    wrapper.unmount()
  })
})
