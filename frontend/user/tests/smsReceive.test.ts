import assert from 'node:assert/strict'
import test from 'node:test'
import { displayFulfillmentType, smsCanAct, smsChargeKey, smsNeedsRefresh, smsOrderId, smsOrderMode, smsRemainingSeconds, smsStatusKey } from '../src/utils/smsReceive.ts'
import { buildSkuDisplayText, buildSkuDisplayTextFromSnapshot } from '../src/utils/sku.ts'

test('uncertain provider states keep polling and never imply a free or successful settlement', () => {
  for (const status of [undefined, '', 'network_timeout', 'pending', 'creating', 'waiting']) {
    assert.equal(smsNeedsRefresh({ status }), true)
  }
  assert.equal(smsStatusKey('network_timeout'), 'unknown')
  assert.equal(smsChargeKey(null), 'chargePending')
  assert.equal(smsChargeKey(undefined), 'chargePending')
  assert.equal(smsChargeKey(false), 'notCharged')
  assert.equal(smsChargeKey(true), 'chargedOnce')
})

test('pending actions override terminal labels and lock both control buttons', () => {
  for (const pending_action of ['create', 'change', 'release', 'refresh']) {
    const lease = { status: 'received', pending_action, can_change: true, can_release: true }
    assert.equal(smsNeedsRefresh(lease), true)
    assert.equal(smsCanAct(lease, 'change', false), false)
    assert.equal(smsCanAct(lease, 'release', false), false)
  }
  assert.equal(smsCanAct({ can_change: true }, 'change', true), false)
  assert.equal(smsCanAct({ can_change: true }, 'change', false), true)
  assert.equal(smsCanAct({ can_change: true }, 'release', false), false)
  assert.equal(smsCanAct({ can_release: true }, 'release', false), true)
})

test('received messages remain terminal while an elapsed clock does not settle a lease', () => {
  assert.equal(smsNeedsRefresh({ status: 'received', sms_code: '123456' }), false)
  assert.equal(smsRemainingSeconds('2026-12-01T00:00:00Z', Date.parse('2026-12-02T00:00:00Z')), 0)
  assert.equal(smsNeedsRefresh({ status: 'waiting' }), true)
  assert.equal(smsRemainingSeconds('invalid'), null)
  assert.equal(smsRemainingSeconds(null), null)
  assert.equal(smsRemainingSeconds('2026-12-01T00:00:05Z', Date.parse('2026-12-01T00:00:00Z')), 5)
})

test('order entry requires dedicated SMS SKU metadata rather than product names', () => {
  const order = (uses: unknown, mode: unknown) => ({ items: [{ sku_snapshot: { spec_values: { sms_receive_uses: uses, sms_receive_mode: mode } } }] })
  assert.equal(smsOrderMode({ items: [{ product_title: 'SMS receive', sku_snapshot: {} }] }), null)
  for (const uses of [0, -1, 0.5, null, '', Number.MAX_SAFE_INTEGER + 1]) assert.equal(smsOrderMode(order(uses, 'direct')), null)
  assert.equal(smsOrderMode(order(2, 'unknown')), null)
  assert.equal(smsOrderMode(order(2, 'direct')), 'direct')
  assert.equal(smsOrderMode({ children: [order(5, 'card')] }), 'card')
  assert.equal(smsOrderMode(undefined), null)
})

test('order claim query rejects ambiguous, unsafe and malformed IDs', () => {
  for (const id of [undefined, null, [], ['1'], 1, '0', '-1', '1.5', '1e2', '001', '1/claim', '9007199254740992']) assert.equal(smsOrderId(id), null)
  assert.equal(smsOrderId('42'), 42)
})

test('SMS SKU metadata becomes a localized purchase label in product and order snapshots', () => {
  const specValues = { sms_receive_uses: 10, sms_receive_mode: 'direct' }
  assert.equal(buildSkuDisplayText({ specValues, locale: 'zh-CN' }), '10 次 · 直接到账')
  assert.equal(buildSkuDisplayText({ specValues, locale: 'zh-TW' }), '10 次 · 直接到帳')
  assert.equal(buildSkuDisplayTextFromSnapshot({ spec_values: { ...specValues, sms_receive_mode: 'card' } }, { locale: 'en-US' }), '10 uses · Redemption card')
  assert.equal(buildSkuDisplayText({ specValues: { region: 'Philippines' }, locale: 'zh-CN' }), 'region:Philippines')
  assert.equal(buildSkuDisplayText({ specValues: { 'zh-CN': '菲律宾', 'en-US': 'Philippines' }, locale: 'en-US' }), 'Philippines')
})

test('SMS delivery badges are automatic without changing inventory fulfillment rules', () => {
  const spec = { sms_receive_uses: 10, sms_receive_mode: 'card' }
  const product = { fulfillment_type: 'manual', skus: [{ spec_values: spec }] }
  assert.equal(displayFulfillmentType(product), 'auto')
  assert.equal(product.fulfillment_type, 'manual')
  assert.equal(displayFulfillmentType({ fulfillmentType: 'manual', skuSpecValues: spec }), 'auto')
  assert.equal(displayFulfillmentType({ sku_snapshot: { spec_values: spec } }, 'manual'), 'auto')
  assert.equal(displayFulfillmentType({ fulfillment_type: 'manual', skus: [{ spec_values: { region: 'PH' } }] }), 'manual')
  assert.equal(displayFulfillmentType({}, 'manual'), 'manual')
})
