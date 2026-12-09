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

it('refreshes both balances on entry and on timer, preserves last good reading and never submits money on refresh', async () => {
  vi.useFakeTimers()
  let stale = false
  const stamp = new Date().toISOString()
  api.get.mockImplementation(async (path: string) => path.endsWith('/balances')
    ? wrap({ supplier: { value: '15.00', at: stamp }, okx: stale ? { value: '', at: null } : { value: '85.05', at: stamp } })
    : wrap({ configured: true, orders: [], settings: { enabled: false, revision: 1 } }))
  const root = document.createElement('div')
  document.body.append(root)
  app = createApp(UpstreamFunding, { connectionId: 7 })
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { funding: fundingMessages['zh-CN'] } } }))
  app.mount(root)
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
