import { describe, expect, it } from 'vitest'
import { afterSaleState, canFreezeAfterSale, canReviewAfterSale, canSettleAfterSale } from './afterSales'

describe('after-sales financial action guards', () => {
  it('never presents pending supplier refunds as local success or permits cash settlement', () => {
    for (const status of ['preparing', 'pending', 'approved', 'upstream_pending', 'settling', 'releasing', 'manual_review', 'unknown']) {
      expect(canFreezeAfterSale({ status, cash_status: 'none' })).toBe(false)
      expect(canSettleAfterSale({ status, cash_status: 'frozen' }, 'receipt', true)).toBe(false)
    }
    expect(afterSaleState('provider_success')).toBe('unknown')
  })
  it('freezes only completed wallet refunds and prevents duplicate frozen or paid actions', () => {
    expect(canFreezeAfterSale({ status: 'refunded', cash_status: 'none' })).toBe(true)
    expect(canFreezeAfterSale({ status: 'refunded', cash_status: 'canceled' })).toBe(true)
    expect(canFreezeAfterSale({ status: 'refunded', cash_status: 'frozen' })).toBe(false)
    expect(canFreezeAfterSale({ status: 'refunded', cash_status: 'paid' })).toBe(false)
    expect(canFreezeAfterSale(null)).toBe(false)
  })
  it('requires a frozen amount, actual payment acknowledgement and nonblank reference', () => {
    const row = { status: 'refunded', cash_status: 'frozen' }
    expect(canSettleAfterSale(row, 'receipt-1', true)).toBe(true)
    expect(canSettleAfterSale(row, '  ', true)).toBe(false)
    expect(canSettleAfterSale(row, 'receipt-1', false)).toBe(false)
    expect(canSettleAfterSale({ ...row, cash_status: 'paid' }, 'receipt-1', true)).toBe(false)
  })
  it('offers review only for reviewable states', () => {
    expect(canReviewAfterSale({ status: 'pending' })).toBe(true)
    expect(canReviewAfterSale({ status: 'manual_review' })).toBe(true)
    expect(canReviewAfterSale({ status: 'refunded' })).toBe(false)
    expect(canReviewAfterSale({ status: 'releasing' })).toBe(false)
  })
})
