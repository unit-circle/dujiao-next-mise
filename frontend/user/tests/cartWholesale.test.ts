import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'

// Run the real cart store/composable and shared wholesale resolver without API calls.
function harness(initial: unknown[]) {
  const root = fileURLToPath(new URL('../src/', import.meta.url))
  const storage = new Map([['cart_items', JSON.stringify(initial)]])
  const app = vue.reactive({ locale: 'zh-CN', config: { currency: 'CNY' }, isResellerTenant: false })
  const cache = new Map<string, any>()
  let cart: any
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
      if (name === 'vue') return { ...vue, onMounted: () => {} }
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === 'pinia') return { defineStore: (_name: string, factory: () => unknown) => factory }
      if (name === '../stores/app') return { useAppStore: () => app }
      if (name === '../stores/cart' && cart) return { useCartStore: () => cart }
      if (name === '../stores/userAuth') return { useUserAuthStore: () => ({ isAuthenticated: false }) }
      if (name === '../stores/userProfile') return { useUserProfileStore: () => ({}) }
      if (name === '../utils/image') return { getImageUrl: (value: string) => value }
      if (name === './useToast') return { toast: { info: () => {} } }
      if (name === '../api') return { productAPI: { detail: () => { throw new Error('Unexpected API request') } } }
      assert.ok(name.startsWith('.'), `Unexpected module ${name}`)
      return load(resolve(dirname(file), name.endsWith('.ts') ? name : name + '.ts'))
    } })
    return exports
  }
  cart = vue.reactive(load(resolve(root, 'stores/cart.ts')).useCartStore())
  const display = load(resolve(root, 'composables/useCart.ts')).useCart()
  return { cart, display, app, storage }
}

const tiers = [
  { sku_id: 37, sku_code: 'chatgpt-plus-ph-code', min_quantity: 3, unit_price: '117.00' },
  { sku_id: 37, sku_code: 'chatgpt-plus-ph-code', min_quantity: 5, unit_price: '115.00' },
  { sku_id: 37, sku_code: 'chatgpt-plus-ph-code', min_quantity: 10, unit_price: '111.00' },
  { sku_id: 38, sku_code: 'chatgpt-plus-us-code', min_quantity: 3, unit_price: '147.00' },
  { sku_id: 38, sku_code: 'chatgpt-plus-us-code', min_quantity: 5, unit_price: '145.00' },
]
const item = { productId: 18, skuId: 37, skuCode: 'chatgpt-plus-ph-code', slug: 'test-product', title: {},
  priceAmount: '120.00', wholesalePrices: tiers, quantity: 1, fulfillmentType: 'auto', skuAutoStockAvailable: -1 }

test('cart uses current SKU wholesale unit price, subtotal and total at each threshold and after reducing quantity', () => {
  const h = harness([item])
  const line = h.cart.items[0]
  for (const [quantity, unit, subtotal] of [
    [1, '120.00', '120.00'], [2, '120.00', '240.00'], [3, '117.00', '351.00'],
    [4, '117.00', '468.00'], [5, '115.00', '575.00'], [9, '115.00', '1035.00'],
    [10, '111.00', '1110.00'], [2, '120.00', '240.00'],
  ] as const) {
    h.display.updateQty(line, quantity)
    assert.equal(h.display.itemUnitPrice(line), `${unit} CNY`)
    assert.equal(h.display.itemSubtotal(line), `${subtotal} CNY`)
    assert.equal(h.display.totalAmount.value, subtotal)
    assert.equal(line.priceAmount, '120.00')
    assert.equal(JSON.parse(h.storage.get('cart_items')!)[0].priceAmount, '120.00')
  }
})

test('SKU-specific thresholds use each line quantity, do not mix PH and US quantities or discount Egypt', () => {
  const h = harness([
    { ...item, quantity: 2 },
    { ...item, skuId: 38, skuCode: 'chatgpt-plus-us-code', priceAmount: '150.00', quantity: 3 },
    { ...item, skuId: 54, skuCode: 'chatgpt-plus-eg-code', priceAmount: '126.00', quantity: 10 },
  ])
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '120.00 CNY')
  assert.equal(h.display.itemUnitPrice(h.cart.items[1]), '147.00 CNY')
  assert.equal(h.display.itemUnitPrice(h.cart.items[2]), '126.00 CNY')
  assert.equal(h.display.totalAmount.value, '1941.00')
  h.display.updateQty(h.cart.items[1], 5)
  assert.equal(h.display.itemUnitPrice(h.cart.items[1]), '145.00 CNY')
  assert.equal(h.display.totalAmount.value, '2225.00')
})

test('universal tiers combine quantities only within the same product and recover after removing a line', () => {
  const wholesalePrices = [{ min_quantity: 5, unit_price: '90.00' }]
  const h = harness([
    { ...item, wholesalePrices, quantity: 2 },
    { ...item, skuId: 38, skuCode: 'OTHER', priceAmount: '150.00', wholesalePrices, quantity: 3 },
    { ...item, productId: 19, wholesalePrices, quantity: 2 },
  ])
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '90.00 CNY')
  assert.equal(h.display.itemUnitPrice(h.cart.items[1]), '90.00 CNY')
  assert.equal(h.display.itemUnitPrice(h.cart.items[2]), '120.00 CNY')
  assert.equal(h.display.totalAmount.value, '690.00')
  h.display.removeWithUndo(h.cart.items[1])
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '120.00 CNY')
  assert.equal(h.display.totalAmount.value, '480.00')
})

test('specific tiers override universal tiers even before their own threshold and choose the lowest eligible price', () => {
  const wholesalePrices = [
    { min_quantity: 3, unit_price: '80.00' },
    { sku_id: 37, min_quantity: 5, unit_price: '110.00' },
    { sku_id: 37, min_quantity: 10, unit_price: '115.00' },
  ]
  const h = harness([{ ...item, quantity: 3, wholesalePrices }])
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '120.00 CNY')
  h.display.updateQty(h.cart.items[0], 10)
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '110.00 CNY')
  assert.equal(h.display.totalAmount.value, '1100.00')
})

test('reseller tenants ignore cached main-store wholesale discounts for unit price and totals', () => {
  const h = harness([{ ...item, quantity: 5 }])
  assert.equal(h.display.totalAmount.value, '575.00')
  h.app.isResellerTenant = true
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '120.00 CNY')
  assert.equal(h.display.itemSubtotal(h.cart.items[0]), '600.00 CNY')
  assert.equal(h.display.totalAmount.value, '600.00')
  h.app.isResellerTenant = false
  assert.equal(h.display.totalAmount.value, '575.00')
})

test('removed or non-discounting tiers restore base price without mutating snapshots or double applying a discount', () => {
  const h = harness([{ ...item, quantity: 5 }])
  const originalStorage = h.storage.get('cart_items')
  for (let i = 0; i < 3; i++) assert.equal(h.display.totalAmount.value, '575.00')
  assert.equal(h.storage.get('cart_items'), originalStorage)
  h.cart.patchItem(18, 37, { wholesalePrices: undefined })
  assert.equal(h.display.totalAmount.value, '600.00')
  h.cart.patchItem(18, 37, { wholesalePrices: [
    { sku_id: 37, min_quantity: 3, unit_price: '120.00' },
    { sku_id: 37, min_quantity: 5, unit_price: '125.00' },
  ] })
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '120.00 CNY')
  assert.equal(h.display.totalAmount.value, '600.00')
})

test('cart estimates keep cent precision and reject invalid monetary or quantity values', () => {
  const h = harness([{ ...item, priceAmount: '10.05', quantity: 3,
    wholesalePrices: [{ min_quantity: 3, unit_price: '9.99' }] }])
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '9.99 CNY')
  assert.equal(h.display.totalAmount.value, '29.97')
  h.cart.items[0].priceAmount = 'invalid'
  assert.equal(h.display.itemUnitPrice(h.cart.items[0]), '- CNY')
  assert.equal(h.display.itemSubtotal(h.cart.items[0]), '- CNY')
  assert.equal(h.display.totalAmount.value, '0.00')
  h.cart.items[0].priceAmount = '10.05'
  h.cart.items[0].quantity = NaN
  assert.equal(h.display.itemSubtotal(h.cart.items[0]), '- CNY')
  assert.equal(h.display.totalAmount.value, '0.00')
})
