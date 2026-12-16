import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import EvmWithdrawal from './EvmWithdrawal.vue'
import { fundingMessages } from '@/i18n/upstreamFunding'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ api }))
const base = '/admin/upstream-funding/7/evm'
const address = '0x' + '1'.repeat(40)
const network = {chain:'ETH-Base',contract:'',fee:'0.001',minimum:'0.01',maximum:'2',precision:8}
const binding = {id:'route1',address,label:'My wallet',asset:'ETH',chain:network.chain,contract:''}
const row = {id:'order1',binding_id:binding.id,address,asset:'ETH',chain:network.chain,contract:'',
  state:'ready',net:'1',fee:'0.001',total:'1.001',expires:'2030-01-01',created_at:'2026-12-01'}
let app: App
const flush = async () => { for (let i=0;i<6;i++) {await Promise.resolve(); await nextTick()} }
afterEach(() => {app.unmount();document.body.replaceChildren();vi.resetAllMocks()})
function mount(view: {bindings: typeof binding[]; active?:typeof row; orders?:typeof row[]}) {
  api.get.mockImplementation(async (path:string) => ({data:{data:path===base ? view : {networks:[network],available:'2'}}}))
  const root=document.createElement('div')
  document.body.append(root)
  app=createApp(EvmWithdrawal,{base,configured:true,formatIssue:(v:string)=>v})
  app.use(createI18n({legacy:false,locale:'zh-CN',messages:{'zh-CN':{funding:fundingMessages['zh-CN']}}}))
  app.mount(root)
  return root
}
async function enter(el: HTMLInputElement | HTMLSelectElement, value:string) {
  el.value=value
  el.dispatchEvent(new Event(el.tagName==='SELECT'?'change':'input',{bubbles:true}))
  await flush()
}
function btn(el:Element,text:string) {
  const button=[...el.querySelectorAll('button')].find(b=>b.textContent?.trim()===text)
  if(!button) throw new Error(text)
  return button
}
it('binds only explicitly acknowledged networks and sends only the preview id at confirmation',async()=>{
  const view:{bindings:typeof binding[]; active?:typeof row}={bindings:[]}
  const root=mount(view)
  await flush()
  await enter(root.querySelector('input')!, 'eth')
  btn(root,'查询网络和余额').click()
  await flush()
  expect(api.get).toHaveBeenCalledWith(base+'/networks?asset=ETH')
  const inputs=root.querySelectorAll<HTMLInputElement>('details input')
  await enter(inputs[0]!,binding.label)
  await enter(inputs[1]!,address)
  inputs[2]!.click()
  await flush()
  expect(btn(root,'保存所选网络').disabled).toBe(true)
  inputs[3]!.click()
  await flush()
  api.post.mockImplementation(async (path:string)=>{
    if(path.endsWith('/bindings')) view.bindings=[binding]
    if(path.endsWith('/preview')) view.active=row
    if(path.endsWith('/confirm')) view.active={...row,state:'sent'}
  })
  btn(root,'保存所选网络').click()
  await flush()
  expect(api.post).toHaveBeenCalledWith(base+'/bindings',{asset:'ETH',label:binding.label,address,acknowledged:true,networks:[{chain:'ETH-Base',contract:''}]})
  const selections=root.querySelectorAll('select')
  await enter(selections[0]!,address)
  await enter(selections[1]!,binding.id)
  await enter(root.querySelector<HTMLInputElement>('input[inputmode=decimal]')!,'1')
  btn(root,'预览提币').click()
  await flush()
  expect(api.post).toHaveBeenLastCalledWith(base+'/preview',{id:expect.any(String),binding:binding.id,amount:'1'})
  expect(root.textContent).toContain('1.001 ETH')
  expect(root.textContent).toContain(address)
  btn(root,'确认并提交到欧易').click()
  await flush()
  expect(api.post).toHaveBeenLastCalledWith(base+'/confirm',{id:'order1'})
  expect(root.textContent).toContain('欧易已受理')
  expect(api.post).toHaveBeenCalledTimes(3)
})
it('does not confirm an unbound saved order or describe an OKX transfer as received',async()=>{
  const root=mount({bindings:[],active:row,orders:[{...row,id:'older',state:'completed'}]})
  await flush()
  expect(btn(root,'确认并提交到欧易').disabled).toBe(true)
  expect(root.textContent).toContain('欧易已转出')
  expect(root.textContent).not.toContain('已核实到账')
  expect(api.post).not.toHaveBeenCalled()
})

it('selects address defaults and offers only matching exchange networks without confirming',async()=>{
  const wallet = '0x'+'2'.repeat(40)
  const networks = ['Polygon','Plasma','Base'].map(n=>({...network,chain:'USDT-'+n}))
  api.get.mockImplementation(async (path:string) => ({data:{data:path===base ? {bindings:[]} :
    {networks,available:'50',exchange_chains:['USDT-Plasma','USDT-Polygon']}}}))
  const root=document.createElement('div')
  document.body.append(root)
  app=createApp(EvmWithdrawal,{base,configured:true,wallet,exchange:address,formatIssue:(v:string)=>v})
  app.use(createI18n({legacy:false,locale:'zh-CN',messages:{'zh-CN':{funding:fundingMessages['zh-CN']}}}))
  app.mount(root)
  await flush()
  btn(root,'Bitget 交易所 · Plasma').click()
  await flush()
  const chosen = () => [...root.querySelectorAll<HTMLInputElement>('details input:checked')].map(el=>el.value)
  expect(chosen()).toEqual(['USDT-Plasma'])
  expect(root.textContent).not.toContain('USDT-Base')
  root.querySelector<HTMLInputElement>('input[value="USDT-Polygon"]')!.click()
  await flush()
  expect(chosen()).toEqual(['USDT-Polygon','USDT-Plasma'])
  btn(root,'Bitget Wallet · Polygon').click()
  await flush()
  expect(chosen()).toEqual(['USDT-Polygon'])
  expect(root.textContent).toContain('USDT-Base')
  expect(api.post).not.toHaveBeenCalled()
})
