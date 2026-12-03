import test from 'node:test'
import assert from 'node:assert/strict'
import { isMiseProduct, isMiseCatalogSku, isMiseCodexProduct, miseCodexQuantity, miseCodexFixedSku, miseCodeSku, miseDeliveryMode, miseDeliverySku, miseUpgradeSku, miseUpgradeTier, MISE_UPGRADE_TIERS, querySku } from '../src/utils/miseSelection.ts'

test('Mise product identity uses the persisted mapped catalog, including unavailable offers', () => {
  assert.equal(isMiseProduct({ skus: [{ sku_code: 'chatgpt-plus-eg-code' }] }), true)
  assert.equal(isMiseProduct({ slug: 'chatgpt-plan-upgrade', skus: [{ sku_code: 'DEFAULT' }] }), true)
  assert.equal(isMiseProduct({ skus: [{ sku_code: 'chatgpt-unrelated-code' }] }), false)
  assert.equal(isMiseProduct({ skus: [{ sku_code: 'ordinary-code' }] }), false)
  assert.equal(isMiseProduct(null), false)
  assert.equal(isMiseCatalogSku('codex-credits-250-direct'), true)
  assert.equal(isMiseCatalogSku('codex-credits-999-code'), false)
})

test('delivery selection survives URL normalization without losing the region', () => {
  assert.equal(miseDeliverySku('chatgpt-plus-eg-code', 'direct'), 'chatgpt-plus-eg-direct')
  assert.equal(miseDeliverySku('chatgpt-plus-eg-direct', 'code'), 'chatgpt-plus-eg-code')
  assert.equal(miseCodeSku('chatgpt-plus-eg-direct'), 'chatgpt-plus-eg-code')
  assert.equal(miseDeliveryMode('chatgpt-plus-eg-direct'), 'direct')
  assert.equal(miseDeliveryMode('chatgpt-plus-eg-code'), 'code')
  assert.equal(miseDeliveryMode(''), 'code')
})

test('all four upgrade targets round trip through the public SKU URL', () => {
  assert.deepEqual(MISE_UPGRADE_TIERS, ['plus', '100', '200', '500'])
  for (const tier of MISE_UPGRADE_TIERS) assert.equal(miseUpgradeTier(miseUpgradeSku(tier)), tier)
  assert.equal(miseUpgradeSku('plus'), 'chatgpt-upgrade-plus-direct')
  assert.equal(miseUpgradeTier('chatgpt-upgrade-pro-999-direct'), null)
  assert.equal(miseUpgradeTier('chatgpt-plus-ph-direct'), null)
})

test('query SKU accepts router query values without coercing unexpected input', () => {
  assert.equal(querySku('chatgpt-plus-ph-direct'), 'chatgpt-plus-ph-direct')
  assert.equal(querySku(['chatgpt-plus-eg-direct', 'ignored']), 'chatgpt-plus-eg-direct')
  assert.equal(querySku(null), '')
  assert.equal(querySku({ sku: 'unsafe' }), '')
})

test('custom Codex credits require the exact active anchor and preserve fixed tiers', () => {
  assert.equal(isMiseCodexProduct({ skus: [{ sku_code: 'codex-credits-250-code', is_active: true }] }), true)
  assert.equal(isMiseCodexProduct({ skus: [{ sku_code: 'codex-credits-250-code', is_active: false }] }), false)
  assert.equal(isMiseCodexProduct({ skus: [{ sku_code: 'codex-credits-500-code', is_active: true }] }), false)
  for (const quantity of [250, 500, 1000, 2000, 2500]) assert.equal(miseCodexFixedSku(quantity), `codex-credits-${quantity}-code`)
  for (const quantity of [750, 1500, 250000]) { assert.equal(miseCodexQuantity(String(quantity)), quantity); assert.equal(miseCodexFixedSku(quantity), null) }
})

test('custom Codex credit bounds reject coercion, fractions and invalid increments', () => {
  for (const value of [null, undefined, '', ' ', 0, 249, 251, 250001, -250, 250.5, '1e3', '250.0', true, [], {}]) assert.equal(miseCodexQuantity(value), null)
})
