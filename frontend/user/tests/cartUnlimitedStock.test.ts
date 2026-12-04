import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'

// Exercise the real store and API refresh together, including serialized carts from older releases.
function harness(initial: unknown[] = []) {
  const root = fileURLToPath(new URL('../src/', import.meta.url))
  const storage = new Map([['cart_items', JSON.stringify(initial)]])
  let stock = -1
  let fail = false
  const cache = new Map<string, any>()
  const product = () => ({
    id: 18, slug: 'test-product', fulfillment_type: 'auto', stock_display_mode: 'exact',
    skus: [{ id: 37, is_active: true, sku_code: 'TEST', auto_stock_available: stock, upstream_stock: stock,
      stock_status: stock === -1 ? 'unlimited' : stock === 0 ? 'out_of_stock' : 'in_stock', price_amount: '120.00' }],
  })
  function load(file: string): any {
    if (cache.has(file)) return cache.get(file)
    const exports: Record<string, any> = {}
    cache.set(file, exports)
    const code = ts.transpileModule(readFileSync(file, 'utf8'), {
      compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
    }).outputText
    runInNewContext(code, { exports, localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
    }, require: (name: string) => {
      if (name === 'vue') return vue
      if (name === 'pinia') return { defineStore: (_name: string, factory: () => unknown) => factory }
      if (name === '../api') return { productAPI: { detail: async () => {
        if (fail) throw new Error('Synthetic offline')
        return { data: { data: product() } }
      } } }
      assert.ok(name.startsWith('.'), `Unexpected module ${name}`)
      return load(resolve(dirname(file), name.endsWith('.ts') ? name : name + '.ts'))
    } })
    return exports
  }
  const createStore = () => vue.reactive(load(resolve(root, 'stores/cart.ts')).useCartStore())
  const refresh = load(resolve(root, 'utils/cartStock.ts')).refreshCartStockSnapshots
  const available = load(resolve(root, 'utils/publicStock.ts')).availableStockFromQuantity
  return { createStore, refresh, storage, available, setStock: (value: number) => { stock = value }, setFail: (value: boolean) => { fail = value } }
}

const item = { productId: 18, skuId: 37, skuCode: 'TEST', slug: 'test-product', title: {}, quantity: 1,
  priceAmount: '120.00', fulfillmentType: 'auto', skuAutoStockAvailable: -1, skuUpstreamStock: -1,
  skuStockStatus: 'unlimited', skuStockSnapshotAt: '2026-12-03T00:00:00Z' }

test('cart add, serialization, reload and patch all retain unlimited auto inventory', () => {
  const h = harness()
  const cart = h.createStore()
  cart.addItem(item, 2)
  assert.equal(cart.items[0].skuAutoStockAvailable, -1)
  assert.equal(JSON.parse(h.storage.get('cart_items')!)[0].skuAutoStockAvailable, -1)
  const restored = h.createStore()
  assert.equal(restored.items[0].skuAutoStockAvailable, -1)
  restored.patchItem(18, 37, { skuAutoStockAvailable: -1 })
  assert.equal(h.available(restored.items[0].skuAutoStockAvailable), null)
  assert.equal(restored.items[0].priceAmount, '120.00')
  assert.equal(restored.items[0].quantity, 2)
})

test('API refresh repairs legacy zero snapshots and retains real zero or finite inventory', async () => {
  const h = harness([{ ...item, skuAutoStockAvailable: 0 }])
  const cart = h.createStore()
  assert.equal(cart.items[0].skuAutoStockAvailable, 0)
  await h.refresh(cart)
  assert.equal(cart.items[0].skuAutoStockAvailable, -1)
  assert.equal(h.available(cart.items[0].skuAutoStockAvailable), null)
  assert.equal(h.createStore().items[0].skuAutoStockAvailable, -1)
  for (const stock of [0, 3]) {
    h.setStock(stock)
    await h.refresh(cart)
    assert.equal(cart.items[0].skuAutoStockAvailable, stock)
    assert.equal(h.available(cart.items[0].skuAutoStockAvailable), stock)
    assert.equal(cart.items[0].priceAmount, '120.00')
    assert.equal(cart.items[0].quantity, 1)
  }
})

test('failed inventory refresh does not invent unlimited stock from a cached zero', async () => {
  const h = harness([{ ...item, skuAutoStockAvailable: 0 }])
  h.setFail(true)
  const cart = h.createStore()
  await h.refresh(cart)
  assert.equal(cart.items[0].skuAutoStockAvailable, 0)
  assert.equal(h.available(cart.items[0].skuAutoStockAvailable), 0)
})
