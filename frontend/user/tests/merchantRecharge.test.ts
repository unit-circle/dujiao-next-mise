import test from 'node:test'
import assert from 'node:assert/strict'
import { isMiseCatalogSku, isMiseProduct, isMerchantRechargeSku, miseDeliveryMode, miseDeliverySku } from '../src/utils/miseSelection.ts'

test('configured merchant SKUs use direct recharge without altering existing products', () => {
  for (const sku of ['merchant-plus-jp-code', 'merchant-grok-super-year-us-code']) {
    assert.equal(isMerchantRechargeSku(sku), true)
    assert.equal(isMiseCatalogSku(sku), true)
    assert.equal(isMiseProduct({ skus: [{ sku_code: sku }] }), true)
    assert.equal(miseDeliveryMode(sku), 'direct')
    assert.equal(miseDeliveryMode(miseDeliverySku(sku, 'direct')), 'direct')
  }
  assert.equal(isMerchantRechargeSku('merchant-INVALID-code'), false)
  assert.equal(isMerchantRechargeSku('merchant-plus-us-code?session=secret'), false)
  assert.equal(miseDeliveryMode('codex-credits-250-code'), 'code')
  assert.equal(miseDeliveryMode('chatgpt-plus-us-code'), 'code')
})
