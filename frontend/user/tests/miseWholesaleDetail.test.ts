import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'

// Use the actual product-detail composable and existing pricing utilities, without API or DOM effects.
function harness() {
  const root = fileURLToPath(new URL('../src/', import.meta.url))
  const scope = vue.effectScope()
  const route = vue.reactive({ name: 'synthetic-test', path: '/products/chatgpt-plus', fullPath: '/products/chatgpt-plus', params: { slug: 'chatgpt-plus' }, query: { sku: 'chatgpt-plus-ph-code' } })
  const auth = vue.reactive({ isAuthenticated: true, user: { id: 1, member_level_id: 0 } })
  const profile = vue.reactive({ memberLevels: [] as any[], myProductPrices: [] as any[], loadMyProductPrices: async () => {}, loadMemberLevels: async () => {} })
  const app = vue.reactive({ locale: 'zh-CN', config: { currency: 'CNY' } })
  const added: any[] = [], bought: any[] = []
  const cache = new Map<string, any>()
  const stubs: Record<string, any> = {
    'stores/app.ts': { useAppStore: () => app },
    'stores/userAuth.ts': { useUserAuthStore: () => auth },
    'stores/userProfile.ts': { useUserProfileStore: () => profile },
    'stores/cart.ts': { useCartStore: () => ({ items: [], addItem: (item: any, quantity: number) => added.push({ ...item, quantity }) }) },
    'stores/buyNow.ts': { useBuyNowStore: () => ({ setItem: (item: any) => bought.push(item) }) },
    'api.ts': { productAPI: { detail: () => { throw new Error('Unexpected product request') } } },
    'api/client.ts': { api: { get: () => { throw new Error('Unexpected public API request') } } },
    'api/directQuote.ts': { directQuoteAPI: { options: async () => ({ data: { data: { available: true, fields: [] } } }) } },
    'utils/image.ts': { getImageUrl: (value: unknown) => value || '' },
    'composables/useToast.ts': { toast: { success: () => {} } },
    'composables/useAffiliateProductLink.ts': { useAffiliateProductLink: () => ({ canShareAffiliateLink: vue.ref(false), copyAffiliateLink: () => {}, affiliateRateHint: vue.ref('') }) },
  }
  function load(file: string): any {
    const relative = file.slice(root.length).replaceAll('\\', '/')
    if (stubs[relative]) return stubs[relative]
    if (cache.has(file)) return cache.get(file)
    const exports: Record<string, any> = {}
    cache.set(file, exports)
    const code = ts.transpileModule(readFileSync(file, 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
    runInNewContext(code, { exports, require: (name: string) => {
      if (name === 'vue') return { ...vue, onMounted: () => {}, onUnmounted: () => {} }
      if (name === 'vue-router') return { useRoute: () => route, useRouter: () => ({ push: () => {} }) }
      if (name === 'vue-i18n') return { useI18n: () => ({ t: (key: string) => key }) }
      if (name === '@unhead/vue') return { useHead: () => {} }
      assert.ok(name.startsWith('.'), `Unexpected module ${name}`)
      return load(resolve(dirname(file), name.endsWith('.ts') ? name : name + '.ts'))
    } })
    return exports
  }
  const model = scope.run(() => load(resolve(root, 'composables/useProductDetail.ts')).useProductDetail())
  return { model, auth, profile, added, bought, scope }
}

const product = () => ({
  id: 18, slug: 'chatgpt-plus', title: {}, price_amount: '120.00', fulfillment_type: 'auto', purchase_type: 'member', stock_status: 'unlimited',
  skus: [
    { id: 37, sku_code: 'chatgpt-plus-ph-code', is_active: true, price_amount: '120.00', auto_stock_available: -1 },
    { id: 38, sku_code: 'chatgpt-plus-eg-code', is_active: true, price_amount: '150.00', auto_stock_available: -1 },
  ],
  wholesale_prices: [
    { sku_id: 37, min_quantity: 2, unit_price: '110.00' },
    { sku_id: 37, min_quantity: 3, unit_price: '100.00' },
    { sku_id: 38, min_quantity: 2, unit_price: '130.00' },
  ],
})

test('detail display follows current SKU tiers and quantity while cart and buy-now keep the retail base', async () => {
  const h = harness()
  try {
    h.model.product.value = product()
    h.model.selectedSkuId.value = 37
    await vue.nextTick()
    assert.equal(h.model.selectedSkuWholesaleRules.value.length, 2)
    for (const [quantity, amount] of [[1, 120], [2, 110], [3, 100], [1, 120]]) {
      h.model.quantity.value = quantity
      assert.equal(Number(h.model.detailPrice.value.final), amount)
    }
    h.model.quantity.value = 3
    h.model.addToCart()
    h.model.buyNow()
    assert.equal(h.added[0].priceAmount, '120.00')
    assert.equal(h.bought[0].priceAmount, '120.00')
    assert.equal(h.added[0].wholesalePrices.length, 3)
    assert.equal(h.bought[0].quantity, 3)
    h.model.selectedSkuId.value = 38
    await vue.nextTick()
    assert.equal(h.model.quantity.value, 1)
    assert.equal(h.model.selectedSkuWholesaleRules.value.length, 1)
    assert.equal(Number(h.model.detailPrice.value.final), 150)
    h.model.quantity.value = 2
    assert.equal(Number(h.model.detailPrice.value.final), 130)
  } finally { h.scope.stop() }
})

test('shared detail display preserves existing promotion and member priority', async () => {
  const h = harness()
  try {
    const data = product()
    Object.assign(data.skus[0]!, { promotion_price_amount: '105.00' })
    h.model.product.value = data
    h.model.selectedSkuId.value = 37
    await vue.nextTick()
    h.model.quantity.value = 2 // Wholesale 110 is worse than the promotion.
    assert.equal(Number(h.model.detailPrice.value.final), 105)
    assert.equal(h.model.detailPrice.value.kind, 'promotion')
    h.model.quantity.value = 3
    assert.equal(Number(h.model.detailPrice.value.final), 100)
    assert.equal(h.model.detailPrice.value.kind, 'wholesale')
    h.auth.user.member_level_id = 1
    h.profile.memberLevels = [{ id: 1, discount_rate: 90 }]
    assert.equal(Number(h.model.detailPrice.value.final), 90)
    assert.equal(h.model.detailPrice.value.kind, 'member')
    h.model.quantity.value = 2
    assert.equal(Number(h.model.detailPrice.value.final), 94.5)
  } finally { h.scope.stop() }
})
