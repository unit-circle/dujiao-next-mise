import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import UpstreamFunding from './UpstreamFunding.vue'
import { fundingMessages } from '@/i18n/upstreamFunding'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ api }))
let app: App | undefined
const wrap = (data: unknown) => ({ data: { data } })
const settle = async () => { for (let i = 0; i < 5; i++) { await Promise.resolve(); await nextTick() } }
afterEach(() => { app?.unmount(); document.body.replaceChildren(); vi.useRealTimers(); vi.clearAllMocks() })

function mountFunding(locale: keyof typeof fundingMessages = 'zh-CN') {
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp(UpstreamFunding, { connectionId: 7 })
  app.use(createI18n({ legacy: false, locale, messages: { [locale]: { funding: fundingMessages[locale] } } }))
  app.mount(root)
  return root
}

function button(root: Element, name: string) {
  const found = [...root.querySelectorAll('button')].find(el => el.textContent?.trim() === name)
  if (!found) throw new Error('Missing button ' + name)
  return found
}

async function enter(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await settle()
}

it('refreshes both balances on entry and on timer, preserves last good reading and never submits money on refresh', async () => {
  vi.useFakeTimers()
  let stale = false
  const stamp = new Date().toISOString()
  api.get.mockImplementation(async (path: string) => path.endsWith('/balances')
    ? wrap({ supplier: { value: '15.00', at: stamp }, okx: stale ? { value: '', at: null } : { value: '85.05', at: stamp } })
    : wrap({ configured: true, orders: [], settings: { enabled: false, revision: 1 } }))
  const root = mountFunding()
  await settle()
  expect(root.textContent).toContain('15.00 USD')
  expect(root.textContent).toContain('85.05 USDT')
  expect(root.querySelector('[role=switch]')?.getAttribute('aria-checked')).toBe('false')
  stale = true
  await vi.advanceTimersByTimeAsync(30000)
  expect(root.textContent).toContain('85.05 USDT')
  expect(root.textContent).toContain('查询失败')
  expect(api.get.mock.calls.filter(([p]) => p.endsWith('/balances'))).toHaveLength(2)
  expect(api.post).not.toHaveBeenCalled()
})

function mockFunding(orders: unknown[] = []) {
  api.get.mockImplementation(async (url: string) => url.endsWith('/balances')
    ? wrap({ supplier: { at: null }, okx: { at: null } })
    : wrap({ settings: { enabled: false, address: '0x' + '1'.repeat(40) }, orders, configured: true }))
}

const termsPath = '/admin/upstream-funding/7/terms'
const limits = { chain: 'USDT-Polygon', minimum: '1.25', maximum: '5000', fee: '0.0036', precision: '6' }

it('checks Polygon with or without an amount using only GET even while a previous order blocks the preview', async () => {
  mockFunding([{ id: 'paused', state: 'blocked', issue: 'terms:disabled', automatic: true, usd: '20' }])
  const root = mountFunding()
  await settle()
  expect(button(root, '获取充值明细').disabled).toBe(true)
  expect(root.querySelector('[role=alert]')?.textContent).toContain('欧易未开放 USDT-Polygon 提币')
  expect(root.textContent).toContain('当时的提示 · 欧易未开放 USDT-Polygon 提币')
  expect(root.textContent).toContain('检查不会创建订单或发起提币')
  const check = button(root, '检查 Polygon 提币条件')
  expect(check.type).toBe('button')
  api.get.mockResolvedValueOnce(wrap(limits))
  check.click()
  check.click()
  await settle()
  expect(api.get.mock.calls.filter(([path]) => path === termsPath)).toEqual([[termsPath, { params: {} }]])
  expect(root.textContent).toContain('未检查金额')
  expect(root.textContent).toContain('单笔限额 1.25 – 5000 USDT')
  expect(root.textContent).toContain('欧易手续费 0.0036 USDT')
  expect(root.textContent).toContain('最多 6 位小数')
  const amount = root.querySelector<HTMLInputElement>('input[required]')!
  await enter(amount, '1.10')
  expect(root.textContent).not.toContain('未检查金额')
  api.get.mockResolvedValueOnce(wrap({ ...limits, issue: 'terms:minimum:1.25' }))
  check.click()
  await settle()
  expect(api.get).toHaveBeenLastCalledWith(termsPath, { params: { amount: '1.10' } })
  expect(root.textContent).toContain('提币金额低于单笔最低限额 1.25 USDT')
  await enter(amount, '10.00')
  api.get.mockResolvedValueOnce(wrap(limits))
  check.click()
  await settle()
  expect(root.textContent).toContain('所填金额符合限额和精度要求')
  expect(api.post).not.toHaveBeenCalled()
  expect(api.put).not.toHaveBeenCalled()
})

it('clears old terms for failures or amount edits and ignores late responses', async () => {
  mockFunding()
  const root = mountFunding()
  await settle()
  const check = button(root, '检查 Polygon 提币条件')
  const amount = root.querySelector<HTMLInputElement>('input[required]')!
  api.get.mockResolvedValueOnce(wrap(limits))
  check.click()
  await settle()
  expect(root.textContent).toContain('欧易手续费 0.0036 USDT')
  let finish!: (response: unknown) => void
  api.get.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  check.click()
  await settle()
  expect(root.textContent).not.toContain('欧易手续费 0.0036 USDT')
  await enter(amount, '2')
  api.get.mockRejectedValueOnce(new Error('raw-body'))
  check.click()
  await settle()
  finish(wrap(limits))
  await settle()
  expect(root.textContent).toContain('提币条件查询失败')
  expect(root.textContent).not.toContain('欧易手续费 0.0036 USDT')
  expect(root.textContent).not.toContain('raw-body')
  api.get.mockResolvedValueOnce(wrap({ ...limits, fee: 'raw-body' }))
  check.click()
  await settle()
  expect(root.textContent).toContain('提币条件数据不完整')
  expect(root.textContent).not.toContain('raw-body')
  await enter(amount, 'invalid')
  check.click()
  await settle()
  expect(root.textContent).toContain('提币金额无效')
  await enter(amount, '0.1234567')
  check.click()
  await settle()
  expect(root.textContent).toContain('最多允许 6 位')
  expect(api.get.mock.calls.filter(([path]) => path === termsPath)).toHaveLength(4)
  expect(api.post).not.toHaveBeenCalled()
})

it('reloads the failure reason after a rejected confirmation even when a previous poll arrives late', async () => {
  const config = { configured: true, settings: { address: '0x' + '1'.repeat(40) } }
  const ready = { id: 'example', automatic: false, usd: '10', state: 'ready' }
  const retryable = { ...ready, issue: 'terms:timeout' }
  const balances = wrap({ supplier: { at: null }, okx: { at: null } })
  let count = 0
  let finish!: (response: unknown) => void
  api.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/balances')) return balances
    count++
    if (count === 2) return new Promise(resolve => { finish = resolve })
    return wrap({ ...config, orders: [count === 1 ? ready : retryable] })
  })
  api.post.mockRejectedValueOnce(new Error('确认失败'))
  const root = mountFunding()
  await settle()
  button(root, '刷新余额').click()
  await settle()
  button(root, '确认从欧易转账').click()
  await settle()
  expect(root.querySelector('[role=alert]')?.textContent).toContain('查询提币条件时等待欧易响应超时')
  finish(wrap({ ...config, orders: [ready] }))
  await settle()
  expect(root.textContent).toContain('当时的提示 · 查询提币条件时等待欧易响应超时')
  expect(button(root, '确认从欧易转账').disabled).toBe(false)
  expect(api.post.mock.calls).toEqual([['/admin/upstream-funding/7/confirm', { id: 'example' }]])
})

it.each(['zh-CN', 'zh-TW', 'en-US'] as const)('localizes saved checks and never renders arbitrary provider messages in %s', async locale => {
  const messages = fundingMessages[locale]
  const codes = ['transport', 'timeout', 'http:503', 'api:50120', 'data', 'chain', 'disabled', 'contract',
    'fee_currency', 'burn', 'precision:6', 'minimum:2.5', 'maximum:100', 'fee', 'invalid_amount']
  const reasons = ['network_limits', 'wd:58207', 'terms:minimum:raw-body', 'wd:raw-body', 'raw-body', ...codes.map(code => 'terms:' + code)]
  mockFunding(reasons.map((issue, id) => ({ id: String(id), issue, automatic: id % 2 === 0, state: 'cancelled', usd: '25' })))
  const root = mountFunding(locale)
  await settle()
  expect(root.textContent).toContain(messages.network_limits)
  expect(root.textContent).toContain(messages.wd_58207)
  for (const code of codes) {
    const [kind, value] = code.split(':')
    const message = messages[('terms_' + kind) as keyof typeof messages]
    expect(root.textContent).toContain(message.replace('{value}', value || ''))
  }
  expect(root.textContent).not.toContain('raw-body')
  expect(root.textContent).not.toContain('terms:')
  expect(root.textContent).not.toContain('funding.')
  expect(api.post).not.toHaveBeenCalled()
})

it('restores the saved supplier address and keeps its selector separate from the Bitget address', async () => {
  const supplier = '0x' + '1'.repeat(40)
  const wallet = '0x' + '2'.repeat(40)
  const prefs = { enabled: false, revision: 4, address: supplier, bitget_address: '' }
  api.get.mockImplementation(async (url: string) => url.endsWith('/balances')
    ? wrap({ supplier: { at: null }, okx: { at: null } })
    : wrap({ settings: prefs, orders: [], configured: true }))
  api.put.mockImplementation(async (_path, data) => {
    Object.assign(prefs, { bitget_address: data.bitget_address, address: data.address })
    return wrap(null)
  })
  let root = mountFunding()
  await settle()
  const select = root.querySelector('select')!
  expect(select.selectedOptions[0]?.textContent).toContain(supplier)
  select.value = 'edit'
  select.dispatchEvent(new Event('change'))
  await settle()
  expect(button(root, '获取充值明细').disabled).toBe(true)
  select.value = 'saved'
  select.dispatchEvent(new Event('change'))
  await settle()
  expect(button(root, '获取充值明细').disabled).toBe(false)
  const walletField = [...root.querySelectorAll('label')].find(el => el.textContent?.includes('Bitget Wallet 收款地址'))!.querySelector('input')!
  await enter(walletField, wallet)
  button(root, '保存设置并测试连接').click()
  await settle()
  expect(api.put).toHaveBeenCalledWith('/admin/upstream-funding/7', expect.objectContaining({ address: supplier, bitget_address: wallet }))
  app?.unmount()
  document.body.replaceChildren()
  root = mountFunding()
  await settle()
  expect(root.querySelector('select')!.selectedOptions[0]?.textContent).toContain(supplier)
  expect([...root.querySelectorAll('input')].some(i => i.value === wallet)).toBe(true)
  expect(api.post).not.toHaveBeenCalled()
})

it('previews the saved Bitget address, confirms once and looks up the original withdrawal', async () => {
  const path = '/admin/upstream-funding/7/bitget'
  const address = '0x' + '2'.repeat(40)
  const row = {
    id: '', state: 'ready', address, chain: 'USDT-Polygon', net: '10', fee: '0.0036', total: '10.0036',
    expires: new Date(Date.now() + 60000).toISOString(), created_at: new Date().toISOString(), withdrawal_id: '',
  }
  api.get.mockImplementation(async (url: string) => {
    if (url === path) return wrap({ active: row.id && row.state !== 'completed' ? row : null, orders: row.id ? [row] : [] })
    if (url.endsWith('/balances')) return wrap({ supplier: { at: null }, okx: { at: null } })
    return wrap({ settings: { address: '0x' + '1'.repeat(40), bitget_address: address }, configured: true, orders: [] })
  })
  api.post.mockImplementation(async (url, body) => {
    if (url === path + '/preview') row.id = body.id
    if (url === path + '/confirm') row.state = 'submitting'
    if (url === path + '/lookup') { row.state = 'completed'; row.withdrawal_id = 'test-receipt' }
    return wrap(null)
  })
  const root = mountFunding()
  await settle()
  button(root, '提到 Bitget Wallet').click()
  await settle()
  const panel = root.querySelector('section[aria-label="提到 Bitget Wallet"]')!
  await enter(panel.querySelector('input')!, '10')
  button(panel, '预览提币').click()
  await settle()
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(api.post).toHaveBeenCalledWith(path + '/preview', { id: row.id, amount: '10' })
  expect(panel.textContent).toContain(address)
  expect(panel.textContent).toContain('欧易合计扣款 10.0036 USDT')
  const walletInput = [...root.querySelectorAll('input')].find(i => i.value === address)!
  await enter(walletInput, '0x' + '3'.repeat(40))
  expect(button(panel, '确认提到 Bitget Wallet').disabled).toBe(true)
  await enter(walletInput, address)
  const confirm = button(panel, '确认提到 Bitget Wallet')
  confirm.click()
  confirm.click()
  await settle()
  expect(api.post.mock.calls.filter(([url]) => url === path + '/confirm')).toEqual([[path + '/confirm', { id: row.id }]])
  expect(button(panel, '预览提币').disabled).toBe(true)
  button(panel, '查询欧易提币记录').click()
  await settle()
  expect(api.post).toHaveBeenLastCalledWith(path + '/lookup', { id: row.id })
  expect(panel.textContent).toContain('已转出')
  expect(panel.textContent).toContain('test-receipt')
})

it('tests Wallet credentials separately, masks stored values and preserves pending edits to OKX settings', async () => {
  const base = '/admin/upstream-funding/7'
  const saved = { revision: 2, address: '0x' + '1'.repeat(40), bitget_address: '0x' + '2'.repeat(40) }
  let connected = false
  api.get.mockImplementation(async (url: string) => {
    if (url === base + '/bitget') return wrap({ active: null, orders: [] })
    if (url.endsWith('/balances')) return wrap({ supplier: { at: null }, okx: { at: null } })
    return wrap({ settings: saved, configured: true, bitget_configured: connected, orders: [] })
  })
  api.put.mockImplementation(async (path, data) => {
    if (path === base + '/bitget/credentials') {
      if (data.key && data.secret) { saved.revision++; connected = true }
    }
    return wrap(null)
  })
  const root = mountFunding()
  await settle()
  const draftAddress = '0x' + '3'.repeat(40)
  await enter([...root.querySelectorAll('input')].find(e => e.value === saved.bitget_address)!, draftAddress)
  button(root, '提到 Bitget Wallet').click()
  await settle()
  const form = button(root, '保存并测试钱包查询连接').closest('form')!
  const [key, secret] = form.querySelectorAll<HTMLInputElement>('input[type=password]')
  const save = button(form, '保存并测试钱包查询连接')
  expect(save.disabled).toBe(true)
  await enter(key!, 'example-wallet-key')
  expect(save.disabled).toBe(true)
  await enter(secret!, 'example-wallet-secret')
  save.click()
  await settle()
  expect(api.put).toHaveBeenLastCalledWith(base + '/bitget/credentials', { key: 'example-wallet-key', secret: 'example-wallet-secret', revision: 2 })
  expect(root.textContent).toContain('钱包查询连接成功')
  expect(key!.value).toBe('')
  expect(secret!.value).toBe('')
  expect(key!.placeholder).toBe('••••••••')
  expect(save.textContent).toBe('测试已保存的钱包连接')
  expect([...root.querySelectorAll('input')].some(input => input.value === draftAddress)).toBe(true)
  save.click()
  await settle()
  expect(api.put).toHaveBeenLastCalledWith(base + '/bitget/credentials', { key: '', secret: '', revision: 3 })
  expect(api.post).not.toHaveBeenCalled()
})

it('checks a completed historical withdrawal by its own ID and displays the verified deposit separately from OKX', async () => {
  vi.useFakeTimers()
  const path = '/admin/upstream-funding/7/bitget'
  const address = '0x' + '2'.repeat(40)
  const baseRecord = { state: 'completed', address, chain: 'USDT-Polygon', net: '10', fee: '0.003', total: '10.003', created_at: '2026-01-01T12:00:00Z' }
  const settled = { ...baseRecord, id: 'historical', tx_id: '', receipt_state: '', received_amount: '', received_at: '', receipt_checked_at: '' }
  const unmatched = { ...baseRecord, id: 'unmatched', receipt_state: 'mismatch' }
  api.get.mockImplementation(async (url: string) => {
    if (url === path) return wrap({ active: null, orders: [unmatched, settled] })
    if (url.endsWith('/balances')) return wrap({ supplier: { at: null }, okx: { at: null } })
    return wrap({ settings: { revision: 8, bitget_address: address }, configured: true, bitget_configured: true, orders: [] })
  })
  api.post.mockImplementation(async () => {
    Object.assign(settled, { tx_id: 'example-chain-hash', receipt_state: 'received', received_amount: '10', received_at: '2026-01-01T12:01:00Z', receipt_checked_at: '2026-01-01T12:03:00Z' })
    return wrap(null)
  })
  const root = mountFunding()
  await settle()
  button(root, '提到 Bitget Wallet').click()
  await settle()
  const panel = root.querySelector('section[aria-label="提到 Bitget Wallet"]')!
  expect(panel.textContent).toContain('欧易已转出')
  expect(panel.textContent).toContain('等待欧易返回交易哈希')
  expect(panel.textContent).toContain('链上转账与订单不符')
  expect(panel.textContent).not.toContain('已核实到账')
  settled.tx_id = 'example-chain-hash'
  await vi.advanceTimersByTimeAsync(30000)
  expect(panel.textContent).toContain('等待链上确认')
  expect(api.post).not.toHaveBeenCalled()
  const row = [...panel.querySelectorAll('code')].find(c => c.textContent === settled.tx_id)!.closest('.border-b')!
  button(row, '核对钱包到账').click()
  await settle()
  expect(api.post.mock.calls).toEqual([[path + '/lookup', { id: 'historical' }]])
  expect(panel.textContent).toContain('已核实到账')
  expect(panel.textContent).toContain('实际到账 10 USDT')
  expect(panel.textContent).toContain('到账时间')
  expect(panel.textContent).toContain('上次核对')
})
