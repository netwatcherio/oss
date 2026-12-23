import { afterEach, describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import TabBar from './TabBar.vue'
import ConfirmDialog from './ConfirmDialog.vue'
import ToastHost from './ToastHost.vue'
import { confirmDialog, settleConfirm } from '@/composables/useConfirm'
import { toast } from '@/composables/useToast'

const TABS = [
    { id: 'overview', label: 'Overview', icon: 'bi-grid' },
    { id: 'probes', label: 'Probes', badge: 3 },
    { id: 'system', label: 'System' },
]

function mountTabs(initial = 'overview') {
    const model = ref(initial)
    const wrapper = mount(defineComponent({
        setup: () => () => h(TabBar, {
            tabs: TABS,
            idPrefix: 't',
            ariaLabel: 'Sections',
            modelValue: model.value,
            'onUpdate:modelValue': (v: string) => { model.value = v },
        }),
    }), { attachTo: document.body })
    return { wrapper, model }
}

describe('TabBar', () => {
    afterEach(() => { document.body.innerHTML = '' })

    it('renders a tablist with one selected, focusable tab', () => {
        const { wrapper } = mountTabs('probes')
        expect(wrapper.find('[role=tablist]').attributes('aria-label')).toBe('Sections')
        const tabs = wrapper.findAll('[role=tab]')
        expect(tabs.map(t => t.attributes('aria-selected'))).toEqual(['false', 'true', 'false'])
        expect(tabs.map(t => t.attributes('tabindex'))).toEqual(['-1', '0', '-1'])
        expect(tabs[1]!.attributes('aria-controls')).toBe('t-panel-probes')
        expect(tabs[1]!.text()).toContain('3')
    })

    it('selects on click', async () => {
        const { wrapper, model } = mountTabs()
        await wrapper.findAll('[role=tab]')[2]!.trigger('click')
        expect(model.value).toBe('system')
    })

    it('moves with arrow keys, wrapping, and Home/End', async () => {
        const { wrapper, model } = mountTabs()
        const tab = (i: number) => wrapper.findAll('[role=tab]')[i]!
        await tab(0).trigger('keydown', { key: 'ArrowRight' })
        expect(model.value).toBe('probes')
        await tab(1).trigger('keydown', { key: 'ArrowLeft' })
        expect(model.value).toBe('overview')
        await tab(0).trigger('keydown', { key: 'ArrowLeft' })
        expect(model.value).toBe('system')
        await tab(2).trigger('keydown', { key: 'Home' })
        expect(model.value).toBe('overview')
        await tab(0).trigger('keydown', { key: 'End' })
        expect(model.value).toBe('system')
        expect(document.activeElement?.id).toBe('t-tab-system')
    })

    it('ignores other keys', async () => {
        const { wrapper, model } = mountTabs()
        await wrapper.findAll('[role=tab]')[0]!.trigger('keydown', { key: 'a' })
        expect(model.value).toBe('overview')
    })
})

describe('ConfirmDialog', () => {
    afterEach(() => {
        settleConfirm(false)
        document.body.innerHTML = ''
    })

    const dialog = () => document.querySelector('[data-testid=confirm-dialog]') as HTMLElement | null

    it('renders nothing until asked', () => {
        mount(ConfirmDialog, { attachTo: document.body })
        expect(dialog()).toBeNull()
    })

    it('shows the request and resolves with the button pressed', async () => {
        mount(ConfirmDialog, { attachTo: document.body })
        const p = confirmDialog({ title: 'Delete rule?', message: '"High loss" will be removed.', confirmLabel: 'Delete rule', destructive: true })
        await nextTick()
        expect(dialog()?.getAttribute('role')).toBe('alertdialog')
        expect(dialog()?.textContent).toContain('"High loss" will be removed.')
        const confirmBtn = document.querySelector('[data-testid=confirm-dialog-confirm]') as HTMLButtonElement
        expect(confirmBtn.className).toContain('btn-danger')
        confirmBtn.click()
        await expect(p).resolves.toBe(true)
        await nextTick()
        expect(dialog()).toBeNull()
    })

    it('starts destructive dialogs focused on Cancel', async () => {
        mount(ConfirmDialog, { attachTo: document.body })
        confirmDialog({ title: 'Revoke?', destructive: true })
        await nextTick(); await nextTick()
        expect(document.activeElement?.textContent?.trim()).toBe('Cancel')
    })

    it('cancels on Escape', async () => {
        mount(ConfirmDialog, { attachTo: document.body })
        const p = confirmDialog({ title: 'Sure?' })
        await nextTick()
        dialog()!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
        await expect(p).resolves.toBe(false)
    })
})

describe('ToastHost', () => {
    afterEach(() => toast.clear())

    it('renders toasts with the right live-region roles and dismisses them', async () => {
        const wrapper = mount(ToastHost)
        toast.success('Saved')
        toast.error('Failed to save')
        await nextTick()
        expect(wrapper.find('[data-testid=toast-success]').attributes('role')).toBe('status')
        expect(wrapper.find('[data-testid=toast-error]').attributes('role')).toBe('alert')
        await wrapper.find('[data-testid=toast-success] button').trigger('click')
        expect(wrapper.findAll('.nw-toast').length).toBe(1)
    })
})
