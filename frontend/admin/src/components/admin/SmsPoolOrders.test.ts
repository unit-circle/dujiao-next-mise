import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import SmsPoolOrders from './SmsPoolOrders.vue'
import { smsReceiveMessages } from '@/i18n/smsReceive'
const api = vi.hoisted(() => ({ poolOrders: vi.fn(), poolCheck: vi.fn() }))
vi.mock('@/api/smsReceive', () => ({ smsReceiveAdminAPI: api }))
const row = { id: 'local-order', user_id: 7, provider_id: 'supplier-order', commerce_order_no: 'payment-order', pool_id: 3, country_name: 'Philippines', phone: '+639000000000', price_cny: '1.02', quoted_cost_usd: '0.15', actual_cost_usd: '0.15', status: 'waiting', provider_status: 'waiting', check_state: 'matched', cancel_requested: true }
let app: App, root: HTMLDivElement
async function settle() { for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() } }
function button(text: string) { return Array.from(root.querySelectorAll('button')).find(b => b.textContent?.includes(text))! }
beforeEach(async () => {
  vi.clearAllMocks(); vi.useFakeTimers()
  api.poolOrders.mockResolvedValue({ data: { data: { items: [row], total: 1, status_counts: { waiting: 1 } } } })
  api.poolCheck.mockResolvedValue({ data: { data: { ...row, provider_status: 'refunded', check_state: 'mismatch' } } })
  root = document.createElement('div'); document.body.append(root)
  app = createApp(SmsPoolOrders); app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { smsReceive: smsReceiveMessages['zh-CN'] } } })); app.mount(root); await settle()
})
afterEach(() => { app.unmount(); root.remove(); vi.useRealTimers() })
describe('SMSPool reconciliation monitor', () => {
  it('renders local/provider/payment IDs and checks only on explicit action', async () => {
    expect(root.textContent).toContain('supplier-order'); expect(root.textContent).toContain('payment-order')
    expect(root.textContent).toContain('$0.15'); expect(root.textContent).toContain('取消已申请')
    expect(api.poolCheck).not.toHaveBeenCalled()
    button('核对上游').click(); await settle()
    expect(api.poolCheck).toHaveBeenCalledWith('local-order'); expect(root.textContent).toContain('状态不一致')
  })
  it('applies exact search/status filters and does not query provider during automatic refresh', async () => {
    const input = root.querySelector('input')!; input.value = 'supplier-order'; input.dispatchEvent(new Event('input', { bubbles: true }))
    const select = root.querySelector('select')!; select.value = 'refunded'; select.dispatchEvent(new Event('change', { bubbles: true })); await settle()
    root.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); await settle()
    expect(api.poolOrders).toHaveBeenLastCalledWith({ page: 1, page_size: 20, search: 'supplier-order', status: 'refunded' })
    vi.advanceTimersByTime(30000); await settle(); expect(api.poolCheck).not.toHaveBeenCalled()
  })
})
