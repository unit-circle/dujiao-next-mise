import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, type App } from 'vue'
import i18n from '@/i18n'
import { getCodexOrderLink, listOrderProcurements } from '@/utils/procurementOrders'
import DirectClosureNotice from './DirectClosureNotice.vue'
import OrderReference from './OrderReference.vue'
import PaymentReferences from './PaymentReferences.vue'

const api = vi.hoisted(() => ({ getProcurementOrders: vi.fn() }))
const copy = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: api }))
vi.mock('@/utils/clipboard', () => ({ copyText: copy }))
vi.mock('@/utils/notify', () => ({ notifySuccess: vi.fn(), notifyError: vi.fn() }))

const uuid = 'd8034974-aab2-4d38-92ed-130000000001'
const connection = { id: 1, name: 'Store', protocol: 'misebako', base_url: 'https://getcodex.plus/' }
let app: App | undefined
afterEach(() => {
  app?.unmount()
  app = undefined
  vi.clearAllMocks()
})

describe('admin order links', () => {
  it('shows the complete reference and only sends the identifier to the verified supplier', () => {
    const root = document.createElement('div')
    app = createApp({ render: () => h(OrderReference, { number: uuid, connection }) })
    app.use(i18n)
    app.mount(root)
    expect(root.textContent).toContain(uuid)
    const link = root.querySelector('a')!
    expect(link.href).toBe('https://getcodex.plus/workspace/orders?order=' + uuid)
    expect(link.rel).toContain('noreferrer')
    root.querySelector('button')!.click()
    expect(copy).toHaveBeenCalledWith(uuid)
  })

  it('does not guess short IDs or generate links for unrelated connections', () => {
    for (const value of ['', '#1234ABCD', uuid + '?token=x', uuid + '/more']) {
      expect(getCodexOrderLink(value, connection)).toBeUndefined()
    }
    for (const base_url of ['https://getcodex.plus.example.org', 'https://getcodex.plus@example.org', 'http://getcodex.plus', 'https://getcodex.plus/x']) {
      expect(getCodexOrderLink(uuid, { ...connection, base_url })).toBeUndefined()
    }
    expect(getCodexOrderLink(uuid, { ...connection, protocol: 'dujiao-next' })).toBeUndefined()
    expect(getCodexOrderLink(uuid)).toBeUndefined()
  })

  it('retains all pages of matched child purchases and rejects unrelated records', async () => {
    expect(await listOrderProcurements(' ')).toEqual([])
    expect(api.getProcurementOrders).not.toHaveBeenCalled()
    const a = { id: 11, parent_order_no: 'MAIN', local_order_no: 'LEAF-A' }
    const b = { id: 22, parent_order_no: 'MAIN', local_order_no: 'LEAF-B' }
    api.getProcurementOrders
      .mockResolvedValueOnce({ data: { data: [a], pagination: { total_page: 2 } } })
      .mockResolvedValueOnce({ data: { data: [b, { local_order_no: 'MAIN-OTHER' }] } })
    expect(await listOrderProcurements('MAIN')).toEqual([a, b])
    expect(api.getProcurementOrders).toHaveBeenLastCalledWith({ order_no: 'MAIN', page: 2, page_size: 100 })
    api.getProcurementOrders.mockResolvedValueOnce({ data: { data: [a, b] } })
    expect(await listOrderProcurements('LEAF-B')).toEqual([b])
  })

  it.each([
    ['credited', '已退至余额'],
    ['pending', '余额退款处理中'],
    ['review', '退款待人工核查'],
  ] as const)('distinguishes %s from other balance refund outcomes', (refund_status, label) => {
    const root = document.createElement('div')
    app = createApp({ render: () => h(DirectClosureNotice, {
      closure: { reason: 'ineligible', refund_status, amount: '28.20', currency: 'CNY' },
    }) })
    app.use(i18n)
    app.mount(root)
    expect(root.textContent).toContain('账号不符合要求')
    expect(root.textContent).toContain(label)
    expect(root.textContent).toContain('28.20 CNY')
    if (refund_status !== 'credited') expect(root.textContent).not.toContain('已退至余额')
  })
})

describe('admin payment references', () => {
  const render = (payment: { provider_type: string, channel_type: string, gateway_order_no?: string, provider_ref?: string, alipay_trade_no?: string }) => {
    const root = document.createElement('div')
    app = createApp({ render: () => h(PaymentReferences, { payment }) })
    app.use(i18n)
    app.mount(root)
    return root
  }
  const epay = { provider_type: 'epay', channel_type: 'alipay', gateway_order_no: 'DJP123', provider_ref: 'EPAY123' }

  it('keeps all three verified identifiers separately copyable and never links out', () => {
    const root = render({ ...epay, alipay_trade_no: '2026121200000000000123456' })
    expect(Array.from(root.querySelectorAll('dt'), x => x.textContent)).toEqual(['商户订单号', '易支付流水号', '支付宝交易号'])
    expect(root.querySelector('a')).toBeNull()
    root.querySelectorAll('button').forEach(b => b.click())
    expect(copy.mock.calls).toEqual([['DJP123'], ['EPAY123'], ['2026121200000000000123456']])
  })

  it('does not promote merchant placeholders or raw callback data into verified references', () => {
    const payment = { ...epay, provider_ref: ' DJP123 ', provider_payload: { trade_no: 'UNVERIFIED' } }
    const root = render(payment)
    expect(root.textContent).not.toContain('UNVERIFIED')
    expect(Array.from(root.querySelectorAll('dd'), x => x.textContent?.trim())).toEqual(['DJP123', '未获取', '未获取'])
  })

  it('keeps a historical official reference searchable without calling it a verified Alipay number', () => {
    const root = render({ ...epay, provider_type: 'official', provider_ref: 'OLD123' })
    expect(Array.from(root.querySelectorAll('dt'), x => x.textContent)).toEqual(['商户订单号', '平台订单号', '支付宝交易号'])
    expect(Array.from(root.querySelectorAll('dd'), x => x.textContent?.trim())).toEqual(['DJP123', 'OLD123', '未获取'])
  })

  it('does not repeat the Alipay reference on direct payment', () => {
    const root = render({ ...epay, provider_type: 'official', provider_ref: '20261212', alipay_trade_no: '20261212' })
    expect(Array.from(root.querySelectorAll('dd'), x => x.textContent?.trim())).toEqual(['DJP123', '20261212'])
  })

  it('does not show Alipay on other channels or payment references for wallet debits', () => {
    const root = render({ ...epay, channel_type: 'wxpay' })
    expect(root.textContent).not.toContain('支付宝')
    app?.unmount()
    expect(render({ provider_type: 'wallet', channel_type: 'wallet' }).textContent).toBe('')
  })
})
