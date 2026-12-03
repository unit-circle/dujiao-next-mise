import { describe, expect, it } from 'vitest'
import { procurementRefundInLocal } from './procurementProfit'

describe('procurement refunds', () => {
  it('uses the saved CNY amount rather than treating USD as CNY', () => {
    expect(procurementRefundInLocal({ upstream_refunded_amount: '15.77', upstream_refunded_local_amount: '105.34' })).toBe(105.34)
  })
  it('does not invent a historical rate', () => {
    expect(procurementRefundInLocal({ upstream_refunded_amount: '15.77', upstream_refunded_local_amount: null })).toBeNull()
    expect(procurementRefundInLocal({ upstream_refunded_amount: '15.77' })).toBeNull()
  })
  it('needs no exchange rate when no refund occurred', () => {
    expect(procurementRefundInLocal({})).toBe(0)
    expect(procurementRefundInLocal({ upstream_refunded_amount: '0.00' })).toBe(0)
  })
})
