import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import WalletCustomers from './WalletCustomers.vue'
import { walletCustomerMessages } from '@/i18n/walletCustomers'
const api = vi.hoisted(() => ({ getWalletCustomers: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: api }))
let app: App, root: HTMLDivElement
async function settle() { for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() } }
beforeEach(async () => {
  vi.clearAllMocks()
  api.getWalletCustomers.mockResolvedValue({ data: { data: { count: 21, balance: '100.30', currency: 'CNY', items: [{ user_id: 7, email: 'fixture@example.org', display_name: 'Fixture', balance: '0.30', frozen_balance: '5.00' }] } } })
  root = document.createElement('div'); document.body.append(root)
  app = createApp(WalletCustomers)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { walletCustomers: walletCustomerMessages['zh-CN'] } } }))
  app.use(createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: { template: '<div />' } }, { path: '/users/:id', component: { template: '<div />' } }] }))
  app.mount(root); await settle()
})
afterEach(() => { app.unmount(); root.remove() })
it('uses the server-wide balance total and paginates without replacing it with the page subtotal', async () => {
  expect(root.textContent).toContain('100.30 CNY')
  expect(root.textContent).toContain('0.30 CNY')
  expect(root.querySelector('a')?.getAttribute('href')).toBe('/users/7')
  const next = Array.from(root.querySelectorAll('button')).find(b => b.textContent === '下一页')!
  next.click(); await settle()
  expect(api.getWalletCustomers).toHaveBeenLastCalledWith({ page: 2, page_size: 20 })
  expect(next.disabled).toBe(true)
  api.getWalletCustomers.mockRejectedValueOnce(new Error('Synthetic unavailable'))
  Array.from(root.querySelectorAll('button')).find(b => b.textContent === '刷新')!.click(); await settle()
  expect(root.querySelector('[role=alert]')?.textContent).toContain('Synthetic unavailable')
  expect(root.textContent).toContain('100.30 CNY')
})
