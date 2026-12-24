import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import BinanceAnysh from './BinanceAnysh.vue'
import { fundingMessages } from '@/i18n/upstreamFunding'
const api = vi.hoisted(() => ({get: vi.fn(),post: vi.fn()}))
vi.mock('@/api/client', () => ({api}))
let app: App | undefined
const wrap = (data: unknown) => ({data: {data}})
const settle = async () => {for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
afterEach(() => {app?.unmount();document.body.replaceChildren();vi.useRealTimers();vi.resetAllMocks()})
function row(state='ready') {return {id:'local-1',state,requested:'100.00',network:'BEP20',fee:'0.1',total:'101.330045',withdrawal_state:'',quote_expires:new Date(Date.now()+60000).toISOString(),invoice:{id:'upstream-1',order_no:'DEP-1',expected_amount_usdt:'101.230045',receive_address:'0x'+'2'.repeat(40),expires_at:new Date(Date.now()+3600000).toISOString()}}}
async function mount(rows: unknown[]) {
  vi.useFakeTimers()
  api.get.mockImplementation(async (path: string) => wrap(path.endsWith('/config') ? {minimum_amount_usdt:'10.00',networks:[{network:'BEP20',asset:'USDT'}]} : rows))
  const root=document.createElement('div');document.body.append(root)
  app=createApp(BinanceAnysh,{base:'/admin/upstream-funding/7'})
  app.use(createI18n({legacy:false,locale:'zh-CN',messages:{'zh-CN':{funding:fundingMessages['zh-CN']}}}))
  app.mount(root);await settle();return root
}
function button(root: Element,label: string) {const b=[...root.querySelectorAll('button')].find(b=>b.textContent?.trim()===label);if(!b)throw new Error(label);return b}
it('shows requested, exact receipt, fee and total separately; loading and polling never pay',async()=>{
  const root=await mount([row()])
  for(const text of ['100.00 USD','101.230045 USDT','0.1 USDT','101.330045 USDT','不能取整或省略尾数'])expect(root.textContent).toContain(text)
  expect(button(root,'确认从币安付款').disabled).toBe(true)
  await vi.advanceTimersByTimeAsync(35000)
  expect(api.post).not.toHaveBeenCalled()
})
it('requires address confirmation and blocks expired previews, preserving all digits',async()=>{
  const root=await mount([row()])
  const input=root.querySelector<HTMLInputElement>('input[maxlength="6"]')!;input.value='222222';input.dispatchEvent(new Event('input',{bubbles:true}))
  const ack=root.querySelector<HTMLInputElement>('input[type="checkbox"]')!;ack.checked=true;ack.dispatchEvent(new Event('change',{bubbles:true}));await settle()
  expect(button(root,'确认从币安付款').disabled).toBe(false)
  await vi.advanceTimersByTimeAsync(65000);await settle()
  expect(button(root,'确认从币安付款').disabled).toBe(true)
  expect(api.post).not.toHaveBeenCalled()
})
it('creates only a deposit on form submission and sends the amount as a string',async()=>{
  const root=await mount([]);api.post.mockResolvedValue(wrap(row('awaiting_payment')))
  const input=root.querySelector<HTMLInputElement>('input[inputmode="decimal"]')!;input.value='100.07';input.dispatchEvent(new Event('input',{bubbles:true}));await settle()
  root.querySelector('form')!.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true}));await settle()
  expect(api.post).toHaveBeenCalledExactlyOnceWith('/admin/upstream-funding/7/binance/anysh/create',{amount:'100.07',network:'BEP20'})
})
it('does not offer another payment or cancellation after an unknown withdrawal',async()=>{
  const r=row('submitting');r.withdrawal_state='submitting';const root=await mount([r])
  expect(root.textContent).toContain('提币结果待核对')
  expect([...root.querySelectorAll('button')].some(b=>b.textContent?.includes('确认从币安付款'))).toBe(false)
  expect([...root.querySelectorAll('button')].some(b=>b.textContent?.includes('取消未付款订单'))).toBe(false)
  button(root,'查询原单状态').click();await settle()
  expect(api.post.mock.calls.map(c=>c[0])).toEqual(['/admin/upstream-funding/7/binance/anysh/check'])
})
it('does not present PAYMENT_CONFIRMED as credited',async()=>{
  const r=row('confirming');r.withdrawal_state='completed';const root=await mount([r])
  expect(root.textContent).toContain('付款已确认，等待入账');expect(root.textContent).not.toContain('上游已入账')
})
