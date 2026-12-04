import assert from 'node:assert/strict'
import test from 'node:test'
import { afterSaleStatus, canRequestRefund, orderLeaves, productRefundKind } from '../src/utils/afterSales.ts'
import { isSmsProduct, smsCapacityQuantity, smsImageFallback } from '../src/utils/smsCapacity.ts'

test('refund selection always targets leaf orders, never the parent total', () => {
  const a = { order_no: 'child-a', total_amount: '12.00' }
  const b = { order_no: 'child-b', total_amount: '9.00' }
  const parent = { order_no: 'parent', total_amount: '21.00', children: [a, { order_no: 'nested', children: [b] }] }
  assert.deepEqual(orderLeaves(parent), [a, b])
  assert.deepEqual(orderLeaves(a), [a])
  assert.deepEqual(orderLeaves(null), [])
})
test('refund actions require matching server eligibility, ignore unknown states and block in-flight actions', () => {
  const eligible = { order_no: 'child', eligible: true }
  assert.equal(canRequestRefund(eligible, 'child'), true)
  for (const value of [null, { ...eligible, eligible: false }, { ...eligible, request: { status: 'pending' } }, { ...eligible, request: { status: 'releasing' } }, { ...eligible, request: { status: 'unrecognized' } }]) assert.equal(canRequestRefund(value, 'child'), false)
  assert.equal(canRequestRefund(eligible, 'other'), false)
  assert.equal(canRequestRefund({ ...eligible, kind: 'unsupported' }, 'child'), false)
  assert.equal(canRequestRefund({ ...eligible, request: { status: 'refunded' } }, 'child'), true)
  assert.equal(canRequestRefund({ ...eligible, eligible: false, request: { status: 'refunded' } }, 'child'), false)
  assert.equal(canRequestRefund(eligible, 'child', true), false)
  assert.equal(afterSaleStatus('network_timeout'), 'unknown')
  assert.equal(afterSaleStatus('upstream_pending'), 'upstream_pending')
})
test('only dedicated SMS markers affect product image, policy and capacity; no commerce fields mutate', () => {
  const ordinary = { id: 1, price_amount: '120.00', manual_stock_total: 15, wholesale_prices: [{ quantity: 3, price: '117.00' }], skus: [{ spec_values: { region: 'US' } }] }
  const before = JSON.stringify(ordinary)
  assert.equal(isSmsProduct(ordinary), false)
  assert.equal(smsImageFallback(ordinary), '')
  assert.equal(productRefundKind(ordinary), 'unsupported')
  assert.equal(productRefundKind({ ...ordinary, is_mapped: true }), 'supplier')
  assert.equal(JSON.stringify(ordinary), before)
  const sms = { ...ordinary, skus: [{ spec_values: { sms_receive_uses: 10, sms_receive_mode: 'card' } }] }
  assert.equal(productRefundKind(sms), 'sms')
  assert.equal(smsImageFallback(sms), '/images/gpt-sms.png')
  assert.equal(isSmsProduct({ skus: [{ spec_values: { sms_receive_uses: 0, sms_receive_mode: 'card' } }] }), false)
})
test('unconfirmed capacity never becomes zero sold-out or unlimited; zero requires explicit confirmation', () => {
  const base = { id: 1, available_uses: 10, available_quantity: 2, capacity_ready: true }
  assert.equal(smsCapacityQuantity(base), 2)
  assert.equal(smsCapacityQuantity({ ...base, available_quantity: 0 }), 0)
  for (const value of [null, { ...base, capacity_ready: false }, { ...base, available_quantity: -1 }, { ...base, available_quantity: NaN }, { ...base, available_quantity: 1.5 }]) assert.equal(smsCapacityQuantity(value), null)
})
