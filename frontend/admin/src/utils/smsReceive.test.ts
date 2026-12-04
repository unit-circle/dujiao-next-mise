import { describe, expect, it } from 'vitest'
import { canVoidSmsCard, smsCardVoidReason, smsChargeLabel, smsSettingsPayload, validSmsProduct } from './smsReceive'

describe('SMS dedicated product settings', () => {
  const product = { title: 'SMS quota', price_amount: '2.50', uses: 1, category_id: 2, mode: 'direct' }
  it('requires an explicit valid price and integral quota without inventing a default', () => {
    expect(validSmsProduct(product)).toBe(true)
    for (const price_amount of ['', '0', '-1', '0.001', '1e2', 'Infinity', '999999999']) expect(validSmsProduct({ ...product, price_amount })).toBe(false)
    for (const uses of [0, -1, 0.5, NaN, 1000001]) expect(validSmsProduct({ ...product, uses })).toBe(false)
    expect(validSmsProduct({ ...product, mode: 'card', uses: 1000000 })).toBe(true)
    expect(validSmsProduct({ ...product, mode: 'unknown' })).toBe(false)
    expect(validSmsProduct({ ...product, category_id: 0 })).toBe(false)
    expect(validSmsProduct({ ...product, title: '  ' })).toBe(false)
  })
  it('omits an unchanged API key so an ordinary settings save cannot erase it', () => {
    expect(smsSettingsPayload({ enabled: false, cost_per_use: '1.00', api_key: '  ' })).toEqual({ enabled: false, cost_per_use: '1.00' })
    expect(smsSettingsPayload({ enabled: true, cost_per_use: '1.00', api_key: ' example-test-key ' })).toEqual({ enabled: true, cost_per_use: '1.00', api_key: 'example-test-key' })
  })
  it('never labels an unknown charge result as uncharged', () => {
    expect(smsChargeLabel(true)).toBe('charged')
    expect(smsChargeLabel(false)).toBe('notCharged')
    for (const value of [undefined, null, '', 0, 'false']) expect(smsChargeLabel(value)).toBe('chargePending')
  })
})

describe('SMS card cancellation eligibility', () => {
  const card = { can_void: true, status: 'redeemed', available_uses: 3, reserved_uses: 0, frozen_uses: 0 }
  it('allows unused credits from a redeemed manual card only with server approval', () => {
    expect(canVoidSmsCard(card)).toBe(true)
    for (const change of [{ can_void: false }, { order_id: 42 }, { status: 'disabled' }, { available_uses: 0 }, { reserved_uses: 1 }, { frozen_uses: 1 }, { can_void: undefined }, { reserved_uses: undefined }]) expect(canVoidSmsCard({ ...card, ...change })).toBe(false)
  })
  it('does not label an unknown server state as safe to void', () => {
    expect(smsCardVoidReason({ order_id: 42 })).toBe('order_requires_aftersales')
    expect(smsCardVoidReason({ void_reason: 'sms_pending' })).toBe('sms_pending')
    expect(smsCardVoidReason({ void_reason: 'future_reason' })).toBe('inconsistent')
  })
})
