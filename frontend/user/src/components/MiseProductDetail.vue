<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ProductRefundPolicy from './ProductRefundPolicy.vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import { ArrowRight, Package, Truck } from 'lucide-vue-next'
import { useLocalized } from '../composables/useProduct'
import { processHtmlForDisplay } from '../utils/content'
import { isMerchantRechargeSku, isMiseUpgrade, isMiseCodexProduct, MISE_CODEX_CUSTOM_SKU, miseDeliveryMode, miseDeliverySku, miseUpgradeSku, miseUpgradeTier, MISE_UPGRADE_TIERS, querySku, type MiseDeliveryMode, type MiseUpgradeTier } from '../utils/miseSelection'

const props = defineProps<{
  product: any
  skus: any[]
  selectedSku: any
  selectedSkuId: number
  quantity: number
  codePrice: unknown
  wholesaleRules: any[]
  wholesaleTierLabel: (tier: any) => string
  images: string[]
  skuLabel: (sku: any) => string
  canPurchase: boolean
  warning?: string
  directAvailable: boolean
  directLoading: boolean
  directError: boolean
}>()
const emit = defineEmits<{
  (e: 'update:selectedSkuId', value: number): void
  (e: 'update:quantity', value: number): void
  (e: 'buy'): void
  (e: 'cart'): void
}>()
const { t } = useI18n()
const { getLocalizedText, formatPrice, siteCurrency } = useLocalized()
const route = useRoute()
const router = useRouter()
const upgrade = computed(() => isMiseUpgrade(props.product))
const codexProduct = computed(() => isMiseCodexProduct(props.product))
const customCredits = computed(() => codexProduct.value && querySku(route.query.sku) === MISE_CODEX_CUSTOM_SKU)
const merchantRecharge = computed(() => isMerchantRechargeSku(String(props.selectedSku?.sku_code || '')))
const mode = computed(() => upgrade.value || merchantRecharge.value ? 'direct' : miseDeliveryMode(querySku(route.query.sku)))
const tier = computed(() => miseUpgradeTier(querySku(route.query.sku)) || 'plus')
const selectedCode = computed(() => String(props.selectedSku?.sku_code || ''))
const currentImage = ref(0)
const price = computed(() => formatPrice(
  mode.value === 'code' && !upgrade.value && !customCredits.value
    ? props.codePrice
    : props.selectedSku?.price_amount || props.product.price_amount,
  siteCurrency.value,
))
watch(() => props.product.id, () => { currentImage.value = 0 })

function navigateSku(sku: string) {
  if (sku && sku !== querySku(route.query.sku)) void router.push({ path: route.path, query: { ...route.query, sku } })
}
function selectSku(sku: any) {
  navigateSku(miseDeliverySku(String(sku.sku_code || ''), mode.value))
}
function selectMode(value: MiseDeliveryMode) {
  if (customCredits.value || merchantRecharge.value) return
  navigateSku(miseDeliverySku(selectedCode.value, value))
}
function selectTier(value: MiseUpgradeTier) { navigateSku(miseUpgradeSku(value)) }
function buy() {
  if (mode.value === 'code' && !upgrade.value) { emit('buy'); return }
  const sku = customCredits.value ? MISE_CODEX_CUSTOM_SKU : upgrade.value ? miseUpgradeSku(tier.value) : miseDeliverySku(selectedCode.value, 'direct')
  void router.push({ name: 'direct-checkout', params: { slug: props.product.slug }, query: { sku } })
}
</script>

<template>
  <main class="mise-detail">
    <nav class="mise-breadcrumb" :aria-label="t('mise.breadcrumb')">
      <RouterLink to="/products">{{ t('nav.products') }}</RouterLink><span>/</span>
      <span v-if="product.category?.name">{{ getLocalizedText(product.category.name) }}</span>
      <span v-if="product.category?.name">/</span>
      <span>{{ getLocalizedText(product.title) }}</span>
    </nav>
    <div class="mise-grid">
      <section class="mise-gallery">
        <img v-if="images.length" :src="images[currentImage] || images[0]" :alt="getLocalizedText(product.title)" />
        <div v-else class="mise-image-placeholder"><Package :size="90" /></div>
        <div v-if="images.length > 1" class="mise-options">
          <button v-for="(image, index) in images" :key="image" type="button" :aria-label="t('mise.image', { number: index + 1 })" @click="currentImage = index"><img class="mise-thumbnail" :src="image" alt="" /></button>
        </div>
      </section>
      <section class="mise-purchase">
        <span class="mise-supplier">● {{ t('mise.supplier') }}</span>
        <h1>{{ getLocalizedText(product.title) }}</h1>
        <p class="mise-description">{{ getLocalizedText(product.description) }}</p>
        <div v-if="upgrade">
          <h2>{{ t('mise.targetPlan') }}</h2>
          <div class="mise-options" role="group" :aria-label="t('mise.targetPlan')"><button v-for="value in MISE_UPGRADE_TIERS" :key="value" type="button" :class="{ active: tier === value }" :aria-pressed="tier === value" @click="selectTier(value)">{{ value === 'plus' ? t('mise.plusTier') : t('mise.upgradeProTier', { tier: value }) }}</button></div>
        </div>
        <div v-else-if="skus.length > 1 || codexProduct">
          <h2>{{ t('mise.specification') }}</h2>
          <div class="mise-options" role="group" :aria-label="t('mise.specification')"><button v-for="sku in skus" :key="sku.id" type="button" :class="{ active: !customCredits && Number(sku.id) === selectedSkuId }" :aria-pressed="!customCredits && Number(sku.id) === selectedSkuId" @click="selectSku(sku)">{{ skuLabel(sku) }}</button><button v-if="codexProduct" type="button" :class="{ active: customCredits }" :aria-pressed="customCredits" @click="navigateSku(MISE_CODEX_CUSTOM_SKU)">{{ t('mise.codexCustomAmount') }}</button></div>
          <p v-if="customCredits" class="mise-option-status mt-3">{{ t('mise.codexCreditsRange') }}</p>
        </div>
        <div v-if="!upgrade">
          <h2>{{ t('mise.deliveryMethod') }}</h2>
          <div class="mise-options" role="group" :aria-label="t('mise.deliveryMethod')">
            <button type="button" :disabled="customCredits || merchantRecharge" :class="{ active: mode === 'code' }" :aria-pressed="mode === 'code'" @click="selectMode('code')">{{ t('mise.code') }}</button>
            <button type="button" :class="{ active: mode === 'direct' }" :aria-pressed="mode === 'direct'" @click="selectMode('direct')">{{ t('mise.direct') }}</button>
          </div>
        </div>
        <div class="mise-buy-panel">
          <strong class="mise-price">{{ upgrade || customCredits ? t('mise.accountQuote') : price }}</strong>
          <div v-if="mode === 'code' && !upgrade && !customCredits && wholesaleRules.length" class="mise-wholesale-rules">
            <h2>{{ t('products.wholesaleRulesTitle') }}</h2>
            <ul>
              <li v-for="rule in wholesaleRules" :key="`${rule.sku_id || rule.sku_code || 'all'}-${rule.min_quantity}`">{{ wholesaleTierLabel(rule) }}</li>
            </ul>
          </div>
          <p class="mise-delivery-note"><Truck :size="18" />{{ t('mise.deliveryAfterPayment') }}</p>
          <RouterLink v-if="mode === 'direct'" class="text-sm text-primary underline underline-offset-4" to="/blog/direct-delivery-guide">{{ t('mise.usageGuide') }}</RouterLink>
          <template v-if="mode === 'code' && !upgrade">
            <label class="mise-quantity">{{ t('mise.quantity') }}<input type="number" :value="quantity" :min="product.min_purchase_quantity || 1" :max="product.max_purchase_quantity || undefined" @input="emit('update:quantity', Math.max(1, Number(($event.target as HTMLInputElement).value) || 1))" /></label>
            <div class="mise-buy-actions">
              <button type="button" class="mise-secondary" :disabled="!canPurchase" @click="emit('cart')">{{ t('productDetail.addToCart') }}</button>
              <button type="button" class="mise-primary" :disabled="!canPurchase" @click="buy">{{ t('productDetail.buyNow') }}<ArrowRight :size="18" /></button>
            </div>
          </template>
          <template v-else>
            <p v-if="directLoading && !upgrade" class="mise-option-status" role="status">{{ t('mise.loadingOptions') }}</p>
            <p v-else-if="directError && !upgrade" class="mise-error" role="alert">{{ t('mise.unavailable') }}</p>
            <button type="button" class="mise-primary" :disabled="!upgrade && (!directAvailable || directLoading)" @click="buy">{{ t('productDetail.buyNow') }}<ArrowRight :size="18" /></button>
          </template>
          <p v-if="warning" class="mise-error" role="alert">{{ warning }}</p>
        </div>
      </section>
    </div>
    <section v-if="getLocalizedText(product.content)" class="mise-description-card">
      <h2>{{ t('mise.details') }}</h2>
      <div class="prose dark:prose-invert max-w-none" v-html="processHtmlForDisplay(getLocalizedText(product.content))"></div>
    </section>
    <ProductRefundPolicy :product="{ ...product, is_mapped: true }" />
  </main>
</template>

<style scoped>
.mise-detail{width:100%;margin:0 auto;padding:89px max(16px,calc((100% - 1108px)/2)) 56px;background:var(--ui-bg-elevated);color:var(--ui-text-primary);font-size:16px}
.mise-breadcrumb{display:flex;flex-wrap:wrap;gap:14px;margin-bottom:26px;color:var(--ui-text-muted)}
.mise-breadcrumb a{color:#1971c2}.mise-grid{display:grid;grid-template-columns:5fr 7fr;gap:36px;align-items:start}.mise-grid>*{min-width:0}
.mise-gallery>img,.mise-image-placeholder{width:100%;aspect-ratio:16/9;object-fit:cover;border:1px solid #d5dbe2;border-radius:8px}.mise-image-placeholder{display:grid;place-items:center;background:#e8edf3;color:#567}
.mise-purchase{display:flex;flex-direction:column;gap:26px}.mise-supplier{align-self:flex-start;background:#c3fae8;color:#087f5b;font-weight:600;border-radius:20px;font-size:12px;padding:3px 10px}
h1{font-size:36px;font-weight:750;line-height:1.2;letter-spacing:-.025em;margin:-10px 0 4px}h2{font-size:16px;font-weight:600;margin-bottom:9px}
.mise-description{color:var(--ui-text-muted);line-height:1.7;white-space:pre-line}.mise-options{display:flex;flex-wrap:wrap;gap:10px}.mise-options button{padding:10px 20px;border:1px solid #ced4da;border-radius:9px;background:var(--ui-bg-elevated);font-weight:600;min-height:42px}.mise-options button.active{border-color:#d0ebff;background:#d0ebff;color:#1864ab}
button{cursor:pointer}button:disabled{opacity:.5;cursor:not-allowed}.mise-buy-panel{padding:24px;border:1px solid #dee2e6;background:color-mix(in srgb,var(--ui-bg-page) 93%,#8795a8);border-radius:10px;display:flex;flex-direction:column;gap:16px}
.mise-wholesale-rules{padding:14px;border:1px solid #b8d9f5;border-radius:8px;background:color-mix(in srgb,var(--ui-bg-elevated) 92%,#1971c2)}.mise-wholesale-rules h2{font-size:14px;margin:0 0 8px}.mise-wholesale-rules ul{display:flex;flex-wrap:wrap;gap:8px;list-style:none;margin:0;padding:0}.mise-wholesale-rules li{padding:5px 9px;border-radius:6px;background:var(--ui-bg-elevated);font-size:13px;line-height:1.5}
.mise-price{font-size:24px;font-weight:700}.mise-delivery-note{display:flex;align-items:center;gap:10px}.mise-quantity{display:flex;flex-direction:column;align-items:flex-start;gap:5px;font-weight:600}.mise-quantity input{width:126px;padding:10px 14px;background:var(--ui-bg-elevated);border:1px solid #ced4da;border-radius:8px}
.mise-buy-actions{display:flex;gap:18px}.mise-buy-actions>*{flex:1}.mise-primary,.mise-secondary{min-height:42px;border-radius:9px;padding:10px 20px;font-weight:600;display:flex;align-items:center;justify-content:center;gap:14px}.mise-primary{background:#1971c2;color:#fff;border:1px solid #1971c2;width:100%}.mise-primary:hover:not(:disabled){background:#1864ab}.mise-secondary{border:1px solid #ced4da;background:var(--ui-bg-elevated)}
.mise-description-card{margin-top:28px;padding:34px;border:1px solid #dee2e6;border-radius:10px}.mise-description-card>h2{font-size:24px;margin-bottom:24px}.mise-error{color:#c92a2a;font-size:14px}.mise-option-status{color:var(--ui-text-muted);font-size:14px}.mise-thumbnail{width:60px;height:42px;object-fit:cover}
@media(max-width:700px){.mise-detail{padding:89px 16px 40px}.mise-grid{grid-template-columns:1fr;gap:24px}.mise-purchase{gap:20px}h1{font-size:28px}.mise-description-card{padding:22px}.mise-buy-panel{padding:20px}.mise-options button{padding:9px 15px}}
</style>
