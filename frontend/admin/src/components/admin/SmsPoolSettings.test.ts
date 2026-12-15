import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import SmsPoolSettings from './SmsPoolSettings.vue'
import { smsReceiveMessages } from '@/i18n/smsReceive'

const api = vi.hoisted(() => ({ poolSettings: vi.fn(), savePoolSettings: vi.fn(), poolBalance: vi.fn(), poolPrices: vi.fn() }))
vi.mock('@/api/smsReceive', () => ({ smsReceiveAdminAPI: api }))
let app: App
let root: HTMLDivElement
async function settle() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }
function button(text: string) { return Array.from(root.querySelectorAll('button')).find(b => b.textContent?.includes(text))! }
async function input(selector: string, value: string) { const el = root.querySelector(selector) as HTMLInputElement; el.value = value; el.dispatchEvent(new Event('input', { bubbles: true })); await settle() }
beforeEach(async () => {
  vi.clearAllMocks()
  api.poolSettings.mockResolvedValue({ data: { data: { api_key_set: true, configured: true, exchange_rate: '6.7', markup_cny: '1' } } })
  api.savePoolSettings.mockResolvedValue({ data: {} })
  api.poolBalance.mockResolvedValue({ data: { data: { balance_usd: '5.16' } } })
  api.poolPrices.mockResolvedValue({ data: { data: { items: [{ country_id: 12, country_name: 'Philippines', country_code: 'PH', pool_id: 7, cost_usd: '0.05', price_cny: '1.34' }] } } })
  root = document.createElement('div'); document.body.append(root)
  app = createApp(SmsPoolSettings)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { smsReceive: smsReceiveMessages['zh-CN'] } } }))
  app.mount(root)
  await settle()
})
afterEach(() => { app?.unmount(); root?.remove() })

describe('SMSPool settings and quote preview', () => {
  it('only queries on explicit clicks, renders server prices and filters countries', async () => {
    expect(api.poolBalance).not.toHaveBeenCalled()
    expect(api.poolPrices).not.toHaveBeenCalled()
    button('查询余额').click(); await settle()
    expect(root.textContent).toContain('$5.16')
    button('刷新报价').click(); await settle()
    expect(root.textContent).toContain('Philippines')
    expect(root.textContent).toContain('¥1.34')
    await input('input[aria-label]', 'TH')
    expect(root.textContent).not.toContain('Philippines')
  })
  it('requires saving changed values before quoting, and clears typed keys after failure', async () => {
    await input('input[type=password]', 'synthetic-key-not-a-real-credential')
    expect(button('刷新报价').disabled).toBe(true)
    expect(button('查询余额').disabled).toBe(true)
    api.savePoolSettings.mockRejectedValue(new Error('Synthetic save error'))
    root.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); await settle()
    expect((root.querySelector('input[type=password]') as HTMLInputElement).value).toBe('')
    expect(root.textContent).not.toContain('synthetic-key-not-a-real-credential')
    expect(api.poolPrices).not.toHaveBeenCalled()
    expect(root.textContent).toContain('Synthetic save error')
  })
})
