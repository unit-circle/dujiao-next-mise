import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import SmsCardInventory from './SmsCardInventory.vue'
import { smsReceiveMessages } from '@/i18n/smsReceive'
import type { SmsCard } from '@/api/smsReceive'

const api = vi.hoisted(() => ({ revealCard: vi.fn(), voidCard: vi.fn() }))
const confirm = vi.hoisted(() => vi.fn())
const permissions = vi.hoisted(() => ({ reveal: true, void: true }))
vi.mock('@/api/smsReceive', () => ({ smsReceiveAdminAPI: api }))
vi.mock('@/utils/confirm', () => ({ confirmAction: confirm }))
vi.mock('@/stores/auth', () => ({ useAdminAuthStore: () => ({ hasPermission: (value: string) => value.endsWith('/reveal') ? permissions.reveal : permissions.void }) }))

const fixture = (changes: Partial<SmsCard> = {}): SmsCard => ({
  id: 8, name: 'Synthetic batch', code_masked: 'TEST…0008', uses: 5,
  total_uses: 5, available_uses: 3, charged_uses: 2, reserved_uses: 0,
  frozen_uses: 0, voided_uses: 0, refunded_uses: 0, can_void: true,
  status: 'redeemed', redeemed_user_id: 123, created_at: '2026-12-04T00:00:00Z', ...changes,
})
let app: App | undefined
let root: HTMLDivElement
const rows = ref<SmsCard[]>([])
const updated = vi.fn()
const writeText = vi.fn()
async function settle() { for (let i = 0; i < 6; i++) { await Promise.resolve(); await nextTick() } }
async function click(selector: string) { (root.querySelector(selector) as HTMLButtonElement).click(); await settle() }
function mount(cards = [fixture()]) {
  rows.value = cards
  root = document.createElement('div'); document.body.append(root)
  app = createApp(defineComponent({ setup: () => () => h(SmsCardInventory, { cards: rows.value, onUpdated: updated }) }))
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': { smsReceive: smsReceiveMessages['zh-CN'] } } }))
  app.component('RouterLink', defineComponent({ setup: (_, { slots }) => () => h('a', slots.default?.()) }))
  app.mount(root)
}
beforeEach(() => {
  vi.clearAllMocks()
  permissions.reveal = true; permissions.void = true
  api.revealCard.mockResolvedValue({ data: { data: { code: 'SYNTHETIC-CARD-DO-NOT-REDEEM' } } })
  api.voidCard.mockResolvedValue({ data: { data: fixture({ status: 'disabled', available_uses: 0, voided_uses: 3, can_void: false }) } })
  confirm.mockResolvedValue(true)
  writeText.mockResolvedValue(undefined)
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
})
afterEach(() => { app?.unmount(); root?.remove() })

describe('SMS card inventory interactions', () => {
  it('does not offer reveal or void to an administrator without those permissions', () => {
    permissions.reveal = false; permissions.void = false
    mount()
    expect(root.querySelector('[data-card-reveal]')).toBeNull()
    expect(root.querySelector('[data-card-copy]')).toBeNull()
    expect(root.querySelector('[data-card-void]')).toBeNull()
    expect(api.revealCard).not.toHaveBeenCalled()
    expect(api.voidCard).not.toHaveBeenCalled()
  })
  it('starts masked, reveals on demand, copies the full code and hides it again', async () => {
    mount()
    expect(api.revealCard).not.toHaveBeenCalled()
    expect(root.textContent).not.toContain('SYNTHETIC-CARD-DO-NOT-REDEEM')
    await click('[data-card-reveal="8"]')
    expect(api.revealCard).toHaveBeenCalledWith(8)
    expect(root.querySelector('[data-card-code="8"]')?.textContent).toBe('SYNTHETIC-CARD-DO-NOT-REDEEM')
    await click('[data-card-copy="8"]')
    expect(writeText).toHaveBeenCalledWith('SYNTHETIC-CARD-DO-NOT-REDEEM')
    await click('[data-card-reveal="8"]')
    expect(root.textContent).not.toContain('SYNTHETIC-CARD-DO-NOT-REDEEM')
  })
  it('copies a masked code through the authorized endpoint without exposing it in the list', async () => {
    mount(); await click('[data-card-copy="8"]')
    expect(api.revealCard).toHaveBeenCalledWith(8)
    expect(writeText).toHaveBeenCalledWith('SYNTHETIC-CARD-DO-NOT-REDEEM')
    expect(root.textContent).not.toContain('SYNTHETIC-CARD-DO-NOT-REDEEM')
  })
  it('refreshes back to masked and permits viewing the same code later', async () => {
    mount(); await click('[data-card-reveal="8"]')
    rows.value = [fixture()]; await settle()
    expect(root.textContent).not.toContain('SYNTHETIC-CARD-DO-NOT-REDEEM')
    await click('[data-card-reveal="8"]')
    expect(api.revealCard).toHaveBeenCalledTimes(2)
  })
  it('discards a reveal response if the list changed while it was loading', async () => {
    let finish!: (value: unknown) => void
    api.revealCard.mockImplementation(() => new Promise(resolve => { finish = resolve }))
    mount(); await click('[data-card-reveal="8"]')
    rows.value = [fixture()]; await settle()
    finish({ data: { data: { code: 'STALE-SYNTHETIC-CODE' } } }); await settle()
    expect(root.textContent).not.toContain('STALE-SYNTHETIC-CODE')
  })
  it('requires confirmation, then voids only unused redeemed credits and asks for fresh balances', async () => {
    mount(); await click('[data-card-void="8"]')
    expect(confirm).toHaveBeenCalledWith(expect.objectContaining({ description: expect.stringContaining('剩余 3 次') }))
    expect(api.voidCard).toHaveBeenCalledWith(8)
    expect(updated).toHaveBeenCalledOnce()
    expect(root.textContent).toContain('剩余次数已作废')
  })
  it('does not send a void request after the administrator cancels', async () => {
    confirm.mockResolvedValue(false)
    mount(); await click('[data-card-void="8"]')
    expect(api.voidCard).not.toHaveBeenCalled()
  })
  it('routes order cards to after-sales and shows why unsettled manual cards cannot be voided', async () => {
    mount([fixture({ order_id: 99, can_void: false }), fixture({ id: 9, can_void: false, reserved_uses: 1, void_reason: 'sms_pending' })])
    expect(root.querySelector('[data-card-void="8"]')).toBeNull()
    expect(root.textContent).toContain('前往售后申请')
    expect((root.querySelector('[data-card-void="9"]') as HTMLButtonElement).disabled).toBe(true)
    expect(root.textContent).toContain('等待结算后再操作')
    expect(api.voidCard).not.toHaveBeenCalled()
  })
  it('shows errors without claiming success or copying anything', async () => {
    api.revealCard.mockRejectedValue(new Error('权限不足'))
    mount(); await click('[data-card-copy="8"]')
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('权限不足')
    expect(writeText).not.toHaveBeenCalled()
    api.voidCard.mockRejectedValue(new Error('仍有未结算取号'))
    await click('[data-card-void="8"]')
    expect(root.textContent).not.toContain('剩余次数已作废')
    expect(updated).not.toHaveBeenCalled()
  })
})
