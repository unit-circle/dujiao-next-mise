import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import SettingsCheckoutCopyTab from './SettingsCheckoutCopyTab.vue'
import { adminAPI } from '@/api/admin'
import { notifyError } from '@/utils/notify'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { getSettings: vi.fn(), updateSettings: vi.fn() } }))
vi.mock('@/utils/notify', () => ({ notifyError: vi.fn(), notifySuccess: vi.fn() }))

let app: App
let root: HTMLDivElement
const language = ref<'zh-CN' | 'en-US'>('zh-CN')
const component = ref<InstanceType<typeof SettingsCheckoutCopyTab>>()

async function settle() { await Promise.resolve(); await nextTick(); await nextTick() }
async function mount() {
  language.value = 'zh-CN'
  root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(SettingsCheckoutCopyTab, { ref: component, currentLang: language.value }) })
  app.mount(root)
  await settle()
}
function paste(text: string) {
  const event = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(event, 'clipboardData', { value: { getData: (type: string) => type === 'text/plain' ? text : '<script>bad()</script>' } })
  root.querySelector('[contenteditable="true"]')!.dispatchEvent(event)
}
afterEach(() => { app?.unmount(); root?.remove(); vi.resetAllMocks() })

describe('checkout copy settings', () => {
  it('saves copy and pasted line breaks while preserving all locales', async () => {
    vi.mocked(adminAPI.getSettings).mockResolvedValue({ data: { data: { 'zh-CN': { title: '结算' }, 'en-US': { title: 'Checkout' } } } } as never)
    vi.mocked(adminAPI.updateSettings).mockResolvedValue({} as never)
    await mount()
    const title = root.querySelector('textarea')!
    expect(title.value).toBe('结算')
    title.value = '确认订单'
    title.dispatchEvent(new Event('input', { bubbles: true }))
    paste('第一行\n第二行 https://example.org/session?access_token=demo')
    await settle()
    language.value = 'en-US'
    await settle()
    expect(root.querySelector('textarea')!.value).toBe('Checkout')
    language.value = 'zh-CN'
    await settle()
    expect(root.querySelector('[contenteditable]')!.textContent).toContain('第二行')
    await component.value!.save()
    expect(adminAPI.updateSettings).toHaveBeenCalledWith({ key: 'direct_checkout_copy', value: expect.objectContaining({
      'zh-CN': expect.objectContaining({ title: '确认订单', deliveryTopNote: '第一行\n第二行 https://example.org/session?access_token=demo' }),
      'en-US': expect.objectContaining({ title: 'Checkout' }),
    }) })
    expect(root.querySelector('script')).toBeNull()
  })

  it('keeps existing custom links and previews keyword-containing URLs', async () => {
    const url = 'https://example.org/api/auth/session?access_token=demo'
    const value = 'note:v1:' + JSON.stringify([['帮助', url]])
    vi.mocked(adminAPI.getSettings).mockResolvedValue({ data: { data: { 'zh-CN': { deliveryTopNote: value } } } } as never)
    await mount()
    const preview = Array.from(root.querySelectorAll('button')).find(button => button.textContent?.includes('checkoutCopy.preview'))!
    preview.click()
    await settle()
    const link = root.querySelector('a')!
    expect(link.href).toBe(url)
    expect(link.textContent).toBe('帮助')
    expect(link.rel).toBe('noopener noreferrer')
    await component.value!.save()
    expect(adminAPI.updateSettings).toHaveBeenCalledWith({ key: 'direct_checkout_copy', value: expect.objectContaining({ 'zh-CN': expect.objectContaining({ deliveryTopNote: value }) }) })
  })

  it('does not save empty defaults over existing settings after a failed load', async () => {
    vi.mocked(adminAPI.getSettings).mockRejectedValue(new Error('offline'))
    await mount()
    await component.value!.save()
    expect(root.querySelector('fieldset')!.disabled).toBe(true)
    expect(adminAPI.updateSettings).not.toHaveBeenCalled()
  })

  it('rejects oversized notes before saving and retains the text', async () => {
    vi.mocked(adminAPI.getSettings).mockResolvedValue({ data: { data: {} } } as never)
    await mount()
    paste('字'.repeat(1001))
    await settle()
    await component.value!.save()
    expect(adminAPI.updateSettings).not.toHaveBeenCalled()
    expect(notifyError).toHaveBeenCalledWith('checkoutCopy.tooLong')
    expect(root.querySelector('[contenteditable]')!.textContent).toHaveLength(1001)
  })
})
