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

it('stages an unlisted GM Pay address and rechecks the same order without sending', async () => {
  const first = '0x' + '1'.repeat(40)
  const second = '0x' + '2'.repeat(40)
  const prefs = { address:first, extra_addresses: [] as string[], enabled:true, threshold:"10", target:"20", auto_limit:"21", revision: 3 }
  const order = { id:'preview1', state:'blocked', issue:'supplier_unlisted', address:second, chain:'USDT-Polygon', automatic:true, review_required:false }
  api.get.mockImplementation(async (url:string) => url.endsWith('/balances')
    ? wrap({ supplier: { at:null }, okx: { at:null } })
    : wrap({ settings:prefs, configured:true, orders:[order] }))
  api.put.mockImplementation(async (_url:string, data) => {
    prefs.extra_addresses = data.extra_addresses
    return wrap(null)
  })
  api.post.mockImplementation(async () => {
    Object.assign(order,{state:'ready',issue:'',review_required:true})
    return wrap(null)
  })
  const root=mountFunding()
  await settle()
  const field = root.querySelector('textarea')!
  expect(root.textContent).toContain(second)
  field.value = first
  field.dispatchEvent(new Event('input'))
  await settle()
  expect(button(root,'保存设置并测试连接').disabled).toBe(true)
  field.value = ''
  field.dispatchEvent(new Event('input'))
  await settle()
  button(root,'填入待保存名单').click()
  await settle()
  expect(field.value).toBe(second)
  expect(api.put).not.toHaveBeenCalled()
  button(root,'保存设置并测试连接').click()
  await settle()
  expect(prefs.extra_addresses).toEqual([second])
  expect(api.post).not.toHaveBeenCalled()
  button(root,'重新核对本单（不提币）').click()
  await settle()
  expect(api.post).toHaveBeenCalledExactlyOnceWith('/admin/upstream-funding/7/recheck-recipient',{id:order.id})
  expect(root.textContent).toContain('需手动确认')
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

it('imports twelve recipients into a disabled draft and separates the Bitget preview from OKX', async () => {
  const a = (n:number) => '0x' + n.toString(16).repeat(40)
  const doc = {address:a(1),extra_addresses:Array.from({length:9},(_,i)=>a(i+2)),bitget_address:a(11),exchange_address:a(12)}
  const settings = {enabled:true,revision:4,address:a(1),bitget_address:a(2),exchange_address:a(3),threshold:'2',target:'60',auto_limit:'80'}
  api.get.mockImplementation(async (url:string) => url.endsWith('/balances')
    ? wrap({supplier:{at:null},okx:{at:null}})
    : url.includes('/exchange?') ? wrap({asset:'USDT',available:'123.4',routes:['Plasma','Polygon'].map(chain => ({chain,deposit:true,withdraw:true,minimum:'5',fee:'0.012'}))})
    : wrap({settings:{...settings},orders:[],configured:true,exchange_configured:true}))
  api.put.mockImplementation(async (_:string,data:object)=>{Object.assign(settings,data);return wrap({})})
  api.post.mockImplementation(async (_:string,data:object)=>wrap({...data,preview_only:true,fee:'0.012'}))
  const root = mountFunding()
  await settle()
  const file = root.querySelector('input[type=file]')!
  Object.defineProperty(file,'files',{value:[{size:800,text:async()=>JSON.stringify(doc)}]})
  file.dispatchEvent(new Event('change'))
  await settle()
  expect(api.put).not.toHaveBeenCalled()
  expect(root.textContent).toContain('10/10')
  expect(root.querySelector('[role=switch]')?.getAttribute('aria-checked')).toBe('false')
  button(root,'保存设置并测试连接').click()
  await settle()
  expect(api.put).toHaveBeenCalledWith('/admin/upstream-funding/7',expect.objectContaining({...doc,enabled:false}))
  button(root,'Bitget 交易所').click()
  await settle()
  button(root,'查询余额和网络').click()
  await settle()
  const panel = button(root,'查询余额和网络').closest('section')!
  expect(panel.querySelector('select')?.value).toBe('Plasma')
  button(panel,'Bitget 提币').click()
  await settle()
  expect(panel.querySelector('select')?.value).toBe('Polygon')
  await enter(panel.querySelector('input[inputmode=decimal]')!, '10')
  const buttons = [...panel.querySelectorAll('button')].filter(b=>b.textContent?.trim()==='Bitget 出金预览')
  buttons[buttons.length - 1]!.click()
  await settle()
  expect(api.post).toHaveBeenCalledTimes(1)
  expect(api.post).toHaveBeenCalledWith('/admin/upstream-funding/7/exchange/preview',expect.objectContaining({chain:'Polygon',address:doc.bitget_address,amount:'10'}))
  expect(panel.textContent).toContain('10 USDT')
})

it('uses only the current supplier invoice for Binance and never resubmits while looking up a transfer', async () => {
  const base = '/admin/upstream-funding/7'
  const pool = [...'123456789a'].map(c => '0x'+c.repeat(40))
  const invoice = {id:'BS123', source:'binance', chain:'USDT-BSC', binance_chain:'BSC', address:pool[9], usd:'15.00', net:'15.01', fee:'0.10', total:'15.11',
    expires:new Date(Date.now()+600000).toISOString(), created_at:new Date().toISOString()}
  let state = ''
  api.get.mockImplementation(async (path:string) => {
    if (path.endsWith('/balances')) return wrap({supplier:{at:null}, okx:{at:null}})
    if (path!==base) return wrap([])
    return wrap({settings:{revision:1,address:pool[0],extra_addresses:pool.slice(1)},configured:true,binance_configured:true,
      orders:state ? [{...invoice,state}] : []})
  })
  api.post.mockImplementation(async (path:string) => {
    if (path.endsWith('/supplier/preview')) state='ready'
    if (path.endsWith('/supplier/confirm')) { state='submitting'; throw Error('timeout') }
    if (path.endsWith('/supplier/lookup')) state='credited'
    return wrap({})
  })
  const root=mountFunding()
  await settle()
  button(root,'币安').click()
  await settle()
  button(root,'充值到上游商城').click()
  await settle()
  expect(root.textContent).toContain('10/10')
  await enter(root.querySelector('input[inputmode=decimal]')!, '15')
  button(root,'获取充值明细').click()
  await settle()
  expect(api.post).toHaveBeenLastCalledWith(base+'/binance/supplier/preview',{usd:'15',chain:'USDT-BSC'})
  expect(root.querySelector('code')?.textContent).toBe(invoice.address)
  expect(root.textContent).toContain('USDT / BSC (BEP20)')
  expect(root.textContent).not.toContain('Polygon')
  expect(root.textContent).toContain('15.11 USDT')
  const confirm=button(root,'确认提交币安提现')
  root.querySelector<HTMLInputElement>('input[type=checkbox]')!.click()
  await enter(root.querySelector('input[maxlength="6"]')!, '111111')
  expect(confirm.disabled).toBe(true)
  await enter(root.querySelector('input[maxlength="6"]')!, 'aaaaaa')
  confirm.click()
  confirm.click()
  await settle()
  expect(api.post).toHaveBeenLastCalledWith(base+'/binance/supplier/confirm',{id:invoice.id,chain:'USDT-BSC',suffix:'aaaaaa',acknowledged:true})
  expect(api.post).toHaveBeenCalledTimes(2)
  expect(root.textContent).not.toContain('确认提交币安提现')
  button(root,'查询币安记录').click()
  await settle()
  expect(api.post).toHaveBeenLastCalledWith(base+'/binance/supplier/lookup',{id:invoice.id})
  expect(root.textContent).toContain('上游已入账')
})

it('isolates exchange books and requires a fresh Binance confirmation without resending after a timeout', async () => {
  const base = '/admin/upstream-funding/7'
  const dest = { id:'saved', asset:'USDT', label:'测试钱包', address:'0x'+'a'.repeat(40), chain:'MATIC', contract:'0x'+'c'.repeat(40) }
  let state = ''
  api.get.mockImplementation(async (path:string) => {
    if (path === base+'/balances') return wrap({ supplier:{at:null}, okx:{at:null} })
    if (path === base+'/books/bitget') return wrap([{...dest,label:'Bitget 专用'}])
    if (path === base+'/books/binance') return wrap([dest])
    if (path === base+'/books/binance/networks?asset=USDT') return wrap({available:'100',networks:[{...dest,fee:'0.1',minimum:'1',maximum:'99'}]})
    if (path === base+'/binance') return wrap(state ? [{...dest,id:'preview01',state,amount:'10',fee:'0.1',expires:'2030-01-01',created_at:'2026-12-17'}] : [])
    return wrap({settings:{revision:1,address:'0x'+'1'.repeat(40)},orders:[],configured:true,exchange_configured:true,binance_configured:true})
  })
  api.post.mockImplementation(async (path:string) => {
    if (path === base+'/binance/preview') state = 'ready'
    if (path === base+'/binance/confirm') { state = 'submitting'; throw Error('timeout') }
    return wrap({})
  })
  const root = mountFunding()
  await settle()
  expect(root.querySelector<HTMLFormElement>('form')?.style.display).toBe('none')
  button(root,'设置').click()
  await settle()
  expect(root.querySelector<HTMLFormElement>('form')?.style.display).not.toBe('none')
  button(root,'Bitget 交易所').click()
  await settle()
  expect(root.textContent).not.toContain('新增提现地址')
  button(root,'Bitget 提币').click()
  await settle()
  expect(root.textContent).toContain('Bitget 专用')
  expect(root.textContent).not.toContain('欧易连接')
  button(root,'币安').click()
  await settle()
  expect(root.textContent).not.toContain('Bitget 专用')
  expect(root.textContent).toContain('测试钱包')
  button(root,'查询网络和余额').click()
  await settle()
  const select = root.querySelector('select')!
  select.value = dest.id
  select.dispatchEvent(new Event('change'))
  await settle()
  await enter(root.querySelector('input[inputmode=decimal]')!, '10')
  expect(root.textContent).toContain('提现金额（含网络费）')
  expect(root.textContent).toContain('MATIC 网络费')
  expect(root.textContent).toContain('预计链上到账9.9 USDT')
  button(root,'预览币安提现').click()
  await settle()
  expect(api.post).toHaveBeenCalledWith(base+'/binance/preview',{binding:dest.id, amount:'10'})
  expect(root.textContent).toContain('币安预计扣款（含网络费）10 USDT')
  expect(root.textContent).toContain('预计链上到账9.9 USDT')
  const confirm = button(root,'确认提交币安提现')
  const suffix = root.querySelector<HTMLInputElement>('input[maxlength="6"]')!
  expect(confirm.disabled).toBe(true)
  await enter(suffix,'bbbbbb')
  root.querySelector<HTMLInputElement>('input[type=checkbox]')!.click()
  await settle()
  expect(confirm.disabled).toBe(true)
  await enter(suffix,'aaaaaa')
  expect(confirm.disabled).toBe(false)
  confirm.click()
  confirm.click()
  await settle()
  expect(api.post).toHaveBeenCalledTimes(2)
  expect(api.post).toHaveBeenLastCalledWith(base+'/binance/confirm',{id:'preview01',suffix:'aaaaaa',acknowledged:true})
  expect(root.textContent).toContain('提交结果待核对')
  button(root,'查询币安记录').click()
  await settle()
  expect(api.post).toHaveBeenLastCalledWith(base+'/binance/lookup',{id:'preview01'})
})

it('requires address acknowledgement again after editing the note or network', async () => {
  const path='/admin/upstream-funding/7/books/bitget'
  const route={chain:'Plasma',contract:'0x'+'c'.repeat(40)}
  api.get.mockImplementation(async (url:string) => {
    if (url.endsWith('/balances')) return wrap({supplier:{at:null},okx:{at:null}})
    if (url===path) return wrap([])
    if (url.startsWith(path+'/networks')) return wrap({networks:[route]})
    return wrap({settings:{revision:2},orders:[],configured:true,exchange_configured:true})
  })
  api.post.mockResolvedValue(wrap({}))
  const root=mountFunding()
  await settle()
  button(root,'Bitget 交易所').click()
  await settle()
  expect(root.textContent).not.toContain('新增提现地址')
  button(root,'Bitget 提币').click()
  await settle()
  button(root,'新增提现地址').click()
  await settle()
  button(root,'查询可选网络').click()
  await settle()
  const form=button(root,'保存地址').closest('form')!
  const net=form.querySelector('select')!
  net.value=route.chain
  net.dispatchEvent(new Event('change'))
  const note=form.querySelector<HTMLInputElement>('input[maxlength="48"]')!
  await enter(note,'A')
  const addr='0x'+'a'.repeat(40)
  await enter(form.querySelector('input[placeholder="0x…"]')!,addr)
  const ack=form.querySelector<HTMLInputElement>('input[type=checkbox]')!
  ack.click()
  await settle()
  await enter(note,'B')
  expect(ack.checked).toBe(false)
  ack.click()
  await settle()
  button(form,'保存地址').click()
  await settle()
  expect(api.post).toHaveBeenCalledWith(path,{...route,label:'B',address:addr,asset:'USDT',acknowledged:true})
})

it('opens only the saved Bitget Exchange destination and checks a past deposit without submitting', async () => {
  const addr = '0x'+'a'.repeat(40)
  const other = '0x'+'b'.repeat(40)
  const binding={id:'exchange',asset:'USDT',address:addr,chain:'USDT-Plasma',contract:'0xcc',label:'交易所'}
  const row={...binding,id:'old',state:'completed',to_exchange:true,receipt_state:'pending',net:'12',fee:'0.1',tx_id:'mock-hash',created_at:'2026-12-01'}
  api.get.mockImplementation(async (path:string) => {
    if (path.endsWith('/balances')) return wrap({supplier:{at:null},okx:{at:null}})
    if (path.endsWith('/evm')) return wrap({bindings:[binding,{...binding,address:other,id:'other'}],orders:[row,{...row,id:'wallet',address:other,to_exchange:false}]})
    if (path.includes('/evm/networks')) return wrap({available:'23',networks:[{...binding,fee:'0.1',minimum:'1',maximum:'50',precision:6}],exchange_chains:[binding.chain]})
    return wrap({settings:{exchange_address:addr,bitget_address:other,revision:3},configured:true,exchange_configured:true,orders:[]})
  })
  api.post.mockImplementation(async () => {
    Object.assign(row,{receipt_state:'received',received_amount:'12',received_at:'2026-12-01T01:00:00Z'})
    return wrap(row)
  })
  const root=mountFunding()
  await settle()
  expect(root.textContent).not.toContain('EVM 提币')
  button(root,'提到 Bitget 交易所').click()
  await settle()
  await settle()
  const panel=root.querySelector('section[aria-label="提到 Bitget 交易所"]')!
  expect(panel.textContent).not.toContain(other)
  expect(panel.querySelector('select')?.value).toBe('exchange')
  expect(panel.textContent).toContain('等待交易所确认到账')
  expect(api.post).not.toHaveBeenCalled()
  button(panel,'重新核对').click()
  await settle()
  expect(api.post.mock.calls).toEqual([['/admin/upstream-funding/7/evm/lookup',{id:'old'}]])
  expect(panel.textContent).toContain('已核实到账')
  expect(panel.textContent).toContain('实际到账 12 USDT')
})

it('previews a Bitget funding payout, requires acknowledgement and never resubmits on timeout', async () => {
  const base='/admin/upstream-funding/7/exchange/payout'
  const address='0x'+'a'.repeat(40)
  const row={id:'example',asset:'USDT',chain:'Polygon',amount:'10',address,fee:'0.07',label:'Wallet',state:'ready',expires:new Date(Date.now()+300000).toISOString()}
  let list:typeof row[]=[]
  api.get.mockImplementation(async (url:string)=>{
    if(url.endsWith('/balances'))return wrap({supplier:{},okx:{}})
    if(url.endsWith('/books/bitget'))return wrap([])
    if(url===base)return wrap(list.map(o=>({...o})))
    if(url===base+'?asset=USDT')return wrap({available:'24',asset:'USDT',routes:[{chain:'Polygon',fee:'0.07',minimum:'5',withdraw:true}]})
    return wrap({settings:{revision:6,bitget_address:address},configured:true,exchange_configured:true,payout_configured:true,orders:[]})
  })
  api.post.mockImplementation(async (url:string)=>{
    if(url===base+'/preview'){list=[row];return wrap(row)}
    if(url===base+'/confirm'){row.state='submitting';throw new Error('timeout')}
    if(url===base+'/lookup'){row.state='completed';return wrap(row)}
    throw new Error('unexpected request')
  })
  const root=mountFunding()
  await settle()
  button(root,'Bitget 交易所').click()
  await settle()
  button(root,'Bitget 提币').click()
  await settle()
  button(root,'查询余额和网络').click()
  await settle()
  await enter(root.querySelector('input[inputmode=decimal]')!,'10')
  button(root,'Bitget 出金预览').click()
  await settle()
  const confirm=button(root,'确认提交 Bitget 提币')
  const panel=confirm.closest('section')!
  expect(confirm.disabled).toBe(true)
  await enter(panel.querySelector('input[maxlength="6"]')!,'aaaaaa')
  expect(confirm.disabled).toBe(true)
  panel.querySelector<HTMLInputElement>('input[type=checkbox]')!.click()
  await settle()
  expect(confirm.disabled).toBe(false)
  confirm.click();confirm.click()
  await settle()
  expect(root.textContent).toContain('提交结果待核对')
  button(root,'查询 Bitget 提币记录').click()
  await settle()
  expect(root.textContent).toContain('Bitget 已转出')
  expect(api.post.mock.calls.map(c=>c[0])).toEqual([base+'/preview',base+'/confirm',base+'/lookup'])
  expect(api.post.mock.calls[1]?.[1]).toEqual({id:'example',acknowledged:true,suffix:'aaaaaa'})
})

it('adds a custom OKX address directly and keeps supplier settings intact',async()=>{
  const base='/admin/upstream-funding/7/evm'
  const route={chain:'USDT-Polygon',contract:'0x'+'c'.repeat(40),fee:'0.1'}
  const row={...route,id:'new',label:'新钱包',asset:'USDT',address:'0x'+'d'.repeat(40)}
  let added=false
  api.get.mockImplementation(async (url:string)=>{
    if(url.endsWith('/balances'))return wrap({supplier:{at:null},okx:{at:null}})
    if(url===base)return wrap({bindings:added?[row]:[],orders:[]})
    if(url.startsWith(base+'/networks'))return wrap({networks:[route],available:'42'})
    return wrap({configured:true,orders:[],settings:{revision:1,address:'0x'+'a'.repeat(40)}})
  })
  api.post.mockImplementation(async()=>{added=true;return wrap({})})
  const root=mountFunding()
  await settle()
  button(root,'新增提现地址').click()
  await settle()
  const panel=root.querySelector('details')!
  expect(panel.open).toBe(true)
  const inputs=panel.querySelectorAll('input')
  await enter(inputs[0]!,row.label)
  await enter(inputs[1]!,row.address)
  inputs[2]!.click()
  await settle()
  inputs[3]!.click()
  await settle()
  button(panel,'保存所选网络').click()
  await settle()
  expect(api.post.mock.calls).toEqual([[base+'/bindings',{label:row.label,address:row.address,asset:row.asset,acknowledged:true,networks:[{chain:row.chain,contract:row.contract}]}]])
  expect(api.put).not.toHaveBeenCalled()
  expect(root.querySelector<HTMLSelectElement>('select[aria-label="收款地址"]')?.value).toBe(row.address)
})

it.each(['okx','bitget','binance'])('opens only the selected Anysh binding on %s without a transfer',async(source)=>{
  const base='/admin/upstream-funding/7'
  const book=source==='okx'?base+'/evm':base+'/books/'+source
  const row={id:'card',asset:'USDC',label:'我的卡台',anysh:true,address:'0x'+'d'.repeat(40),chain:source==='okx'?'USDC-Base':source==='binance'?'BSC':'Base',contract:'0x'+'c'.repeat(40)}
  const rows=[row,{...row,id:'other',anysh:false,address:'0x'+'e'.repeat(40),label:'其他收款方'}]
  const route={...row,fee:'0.03',withdraw:true,minimum:'1',maximum:'100',precision:6}
  api.get.mockImplementation(async(url:string)=>{
    if(url.endsWith('/balances'))return wrap({supplier:{at:null},okx:{at:null}})
    if(url.endsWith('/anysh/wallet'))return wrap({balance:'100.90',currency:'USD'})
    if(url===book)return wrap(source==='okx'?{bindings:rows,orders:[]}:rows)
    if(url.endsWith('/evm'))return wrap({bindings:[],orders:[]})
    if(url.endsWith('/binance') || url.endsWith('/payout'))return wrap([])
    if(url.includes('?asset='))return wrap({asset:'USDC',available:'100',networks:[route],routes:[route]})
    return wrap({anysh_configured:true,configured:true,payout_configured:true,binance_configured:true,exchange_configured:true,orders:[],settings:{revision:2,bitget_address:'0x'+'a'.repeat(40)}})
  })
  const root=mountFunding()
  await settle()
  button(root,'Anysh 卡台').click()
  await settle()
  const panel = root.querySelector('section[aria-label="Anysh 卡台"]')!
  expect(panel.textContent).toContain('100.90 USD')
  expect(button(panel,'币安').getAttribute('aria-pressed')).toBe('true')
  button(panel,source==='bitget'?'Bitget 交易所':source==='binance'?'币安':'欧易').click()
  await settle()
  expect(panel.textContent).not.toContain('其他收款方')
  button(panel,'使用此地址').click()
  await settle()
  await settle()
  const selected=[...root.querySelectorAll('select')].map(s=>s.value)
  expect(selected).toContain(row.id)
  expect(root.textContent).toContain(row.address)
  if (source === 'binance') {
    const amount = root.querySelector<HTMLInputElement>('input[inputmode=decimal]')!
    expect(root.textContent).toContain('BSC (BEP20) 网络费0.03 USDC')
    expect(root.textContent).toContain('Anysh 最低入金')
    await enter(amount, '1.030000000000000001')
    expect(root.textContent).toContain('预计链上到账1.000000000000000001 USDC')
    await enter(amount, '0.03')
    expect(root.textContent).toContain('提现金额必须大于网络费')
    expect(root.textContent).not.toContain('1.000000000000000001')
    await enter(amount, '10.03')
    expect(root.textContent).toContain('预计链上到账10 USDC')
  }
  expect(api.post).not.toHaveBeenCalled()
  expect(api.put).not.toHaveBeenCalled()
})

it('can add an Anysh recipient without connecting the card API',async()=>{
  const path='/admin/upstream-funding/7/evm'
  const route={chain:'USDT-Polygon',contract:'0x'+'f'.repeat(40)}
  api.get.mockImplementation(async(url:string)=>{
    if(url.endsWith('/balances'))return wrap({supplier:{at:null},okx:{at:null}})
    if(url===path)return wrap({bindings:[]})
    if(url.includes('/evm/networks'))return wrap({networks:[route]})
    return wrap({configured:true,orders:[],settings:{revision:2}})
  })
  api.post.mockResolvedValue(wrap({}))
  const root=mountFunding()
  await settle()
  button(root,'Anysh 卡台').click()
  await settle()
  button(root,'新增提现地址').click()
  await settle()
  button(root,'查询可选网络').click()
  await settle()
  const form=button(root,'保存地址').closest('form')!
  const select=form.querySelector('select')!
  select.value=route.chain
  select.dispatchEvent(new Event('change'))
  const address='0x'+'a'.repeat(40)
  await enter(form.querySelector('input[placeholder="0x…"]')!,address)
  form.querySelector<HTMLInputElement>('input[type=checkbox]')!.click()
  await settle()
  button(form,'保存地址').click()
  await settle()
  expect(api.post.mock.calls).toEqual([[path+'/bindings',{asset:'USDT',label:'Anysh',anysh:true,address,networks:[route],acknowledged:true}]])
  expect(api.get.mock.calls.some(([path])=>path.includes('/anysh/wallet'))).toBe(false)
})

it('keeps an unrelated OKX confirmation out of an Anysh handoff',async()=>{
  const entry={anysh:true,id:'route',label:'Anysh',address:'0x'+'a'.repeat(40),chain:'USDT-Polygon',asset:'USDT'}
  api.get.mockImplementation(async(url:string)=>{
    if(url.endsWith('/balances'))return wrap({supplier:{at:null},okx:{at:null}})
    if(url.endsWith('/evm'))return wrap({bindings:[entry],active:{...entry,id:'earlier',binding_id:entry.id,state:'ready',net:'1',expires:'2030-01-01'}})
    return wrap({configured:true,orders:[],settings:{revision:1}})
  })
  const root=mountFunding()
  await settle()
  button(root,'Anysh 卡台').click()
  await settle()
  button(root,'使用此地址').click()
  await settle()
  expect(root.textContent).toContain('本次 Anysh 入金尚未创建')
  expect(root.textContent).not.toContain('确认并提交到欧易')
  button(root,'查看原单').click()
  await settle()
  expect(root.textContent).toContain('确认并提交到欧易')
  expect(api.post).not.toHaveBeenCalled()
})

it('keeps an Anysh balance match separate from a confirmed credit and only requests a check', async()=>{
  const row={id:'check1',source:'bitget',label:'Anysh',asset:'USDT',amount:'10',currency:'USD',chain:'Plasma',baseline:'10',balance:'20',change:'10',evidence:'pending',outcome:'checking',started_at:new Date().toISOString(),closed_at:''}
  api.get.mockImplementation(async(path:string)=>{
    if(path.endsWith('/anysh/deposits'))return wrap([{...row}])
    if(path.endsWith('/anysh/wallet'))return wrap({balance:'20',currency:'USD'})
    return wrap({settings:{revision:2},orders:[],configured:false,anysh_configured:true})
  })
  api.post.mockImplementationOnce(async()=>{row.closed_at=row.started_at;row.outcome='likely';row.evidence='matched';return wrap(row)})
  const root=mountFunding()
  await settle()
  button(root,'Anysh 卡台').click()
  await settle()
  expect(api.post).not.toHaveBeenCalled()
  expect(root.querySelector('article')?.textContent).toContain('+10 USD')
  expect(root.querySelector('article')?.textContent).not.toContain('疑似到账')
  button(root,'立即核对').click()
  await settle()
  expect(api.post.mock.calls).toEqual([[expect.stringMatching(/\/anysh\/deposits\/check1\/check$/),{}]])
  expect(root.querySelector('article')?.textContent).toContain('疑似到账')
  expect(root.querySelector('article')?.textContent).not.toContain('立即核对')
})
