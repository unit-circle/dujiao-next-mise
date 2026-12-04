import test from 'node:test'
import assert from 'node:assert/strict'
import {
  normalizeStockTotal,
  availableStockFromQuantity,
  resolveSkuAvailableStock,
  resolveSkuStockDisplay,
} from '../src/utils/publicStock.ts'

test('unlimited public auto stock preserves -1 while zero and invalid stock remain unavailable', () => {
  for (const fulfillment_type of ['auto', 'upstream', 'manual']) {
    const product = { fulfillment_type, stock_display_mode: 'exact' }
    for (const quantity of [-1, 0, 3]) {
      const sku = { auto_stock_available: quantity, upstream_stock: quantity, manual_stock_total: quantity }
      assert.equal(resolveSkuAvailableStock(product, sku), quantity === -1 ? null : quantity)
    }
  }
  assert.equal(normalizeStockTotal('-1'), -1)
  assert.equal(availableStockFromQuantity('-1'), null)
  for (const invalid of [undefined, null, '', 'invalid', -2, -0.5, NaN, Infinity]) {
    assert.equal(normalizeStockTotal(invalid), 0)
    assert.equal(availableStockFromQuantity(invalid), 0)
  }
})

test('hidden auto stock still honors an explicit sold-out status', () => {
  const product = { fulfillment_type: 'auto', stock_display_mode: 'status' }
  assert.equal(resolveSkuAvailableStock(product, { auto_stock_available: 0, stock_status: 'in_stock' }), null)
  assert.equal(resolveSkuAvailableStock(product, { auto_stock_available: -1, stock_status: 'out_of_stock' }), 0)
})

test('hidden public stock does not expose exact sku purchase limit or count', () => {
  const product = { fulfillment_type: 'manual', stock_display_mode: 'status' }
  const sku = {
    manual_stock_total: 37,
    stock_status: 'in_stock',
    stock_display: 'in_stock',
    stock_quantity_hidden: true,
  }

  assert.equal(resolveSkuAvailableStock(product, sku), null)
  assert.deepEqual(resolveSkuStockDisplay(product, sku), { kind: 'in_stock' })
})

test('exact public stock keeps current sku quantity behavior', () => {
  const product = { fulfillment_type: 'manual', stock_display_mode: 'exact' }
  const sku = {
    manual_stock_total: 37,
    stock_status: 'in_stock',
    stock_display: 'exact',
    stock_quantity_hidden: false,
  }

  assert.equal(resolveSkuAvailableStock(product, sku), 37)
  assert.deepEqual(resolveSkuStockDisplay(product, sku), { kind: 'remaining', count: 37 })
})

test('range public stock returns bucket without exact count', () => {
  const product = { fulfillment_type: 'manual', stock_display_mode: 'range' }
  const sku = {
    manual_stock_total: 1,
    stock_status: 'in_stock',
    stock_display: 'range_21_50',
    stock_range_min: 21,
    stock_range_max: 50,
    stock_quantity_hidden: true,
  }

  assert.equal(resolveSkuAvailableStock(product, sku), null)
  assert.deepEqual(resolveSkuStockDisplay(product, sku), { kind: 'range', min: 21, max: 50 })
})
