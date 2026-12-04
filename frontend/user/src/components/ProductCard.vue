<template>
  <!-- row：列表模式的表格行。列宽与 ProductCatalog 里的表头保持一致（见 rowColsClass） -->
  <article
    v-if="row"
    class="prow group relative cursor-pointer items-center gap-x-4 rounded-2xl bg-secondary/60 p-2 md:pr-3 focus-visible:outline-2 focus-visible:outline-primary max-md:flex max-md:gap-3 md:px-3"
    :class="[rowColsClass, soldOut && 'opacity-55']"
    :style="{ '--h': hue }"
    role="link"
    tabindex="0"
    @click="$emit('click', product.slug)"
    @keydown.enter="$emit('click', product.slug)"
  >
    <div class="flex min-w-0 items-center gap-3 max-md:flex-1">
      <div
        class="relative grid h-14 w-14 shrink-0 place-items-center overflow-hidden rounded-xl md:h-16 md:w-16"
        :class="[hasImage ? 'bg-muted' : 'bg-[hsl(var(--h)_62%_94%)] dark:bg-[hsl(var(--h)_32%_17%)]', soldOut && 'grayscale']"
      >
        <template v-if="hasImage">
          <img :src="displayImageSrc" alt="" aria-hidden="true" loading="lazy" decoding="async" class="absolute inset-0 h-full w-full scale-150 object-cover opacity-60 blur-lg saturate-150" />
          <img :src="displayImageSrc" :alt="title" loading="lazy" decoding="async" class="pcard-tile relative h-9 w-9 rounded-lg object-cover md:h-10 md:w-10" @error="handleImageError" />
        </template>
        <span v-else aria-hidden="true" class="text-xl font-extrabold text-[hsl(var(--h)_55%_38%)] dark:text-[hsl(var(--h)_55%_76%)]">{{ monogram }}</span>
      </div>
      <div class="min-w-0">
        <h3 class="flex items-center gap-2 text-sm font-semibold leading-snug md:text-[15px]">
          <span class="line-clamp-2 md:line-clamp-1">{{ title }}</span>
          <span v-if="flag" class="pcard-flag shrink-0 max-md:hidden" :class="flag.class">{{ flag.label }}</span>
        </h3>
        <!-- 小屏没有独立的列，交付方式和库存并到标题下面 -->
        <SmsCapacityLabel :product="product" />
        <p v-if="description" class="mt-0.5 truncate text-[13px] text-muted-foreground max-md:hidden">{{ description }}</p>
        <p class="mt-1 flex items-center gap-1.5 truncate text-xs text-muted-foreground empty:hidden">
          <span class="inline-flex min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap md:hidden">
            <Zap v-if="displayFulfillmentType(product) === 'auto'" class="h-3 w-3 shrink-0 fill-current text-info" aria-hidden="true" />
            <Clock v-else class="h-3 w-3 shrink-0 text-amber-600 dark:text-amber-300" aria-hidden="true" />
            {{ getFulfillmentTypeLabel(displayFulfillmentType(product)) }}
          </span>
          <span class="shrink-0 md:hidden" :class="stock.text">{{ getStockStatusLabel(product) }}</span>
          <span v-for="(tag, tagIndex) in (product.tags ?? []).slice(0, maxTags)" :key="tagIndex" class="truncate rounded bg-card px-1.5 leading-5 max-md:hidden">
            {{ tag }}
          </span>
        </p>
      </div>
    </div>

    <span class="max-md:hidden">
      <span
        class="inline-flex h-6 items-center gap-1 rounded-full bg-card px-2.5 text-xs font-medium text-foreground"
      >
        <Zap v-if="displayFulfillmentType(product) === 'auto'" class="h-3 w-3 shrink-0 fill-current text-info" aria-hidden="true" />
        <Clock v-else class="h-3 w-3 shrink-0 text-amber-600 dark:text-amber-300" aria-hidden="true" />
        {{ getFulfillmentTypeLabel(displayFulfillmentType(product)) }}
      </span>
    </span>

    <span class="flex min-w-0 items-center gap-1.5 text-[13px] max-md:hidden" :class="stock.text">
      <span class="h-1.5 w-1.5 shrink-0 rounded-full" :class="stock.dot" aria-hidden="true"></span>
      <span class="truncate">{{ getStockStatusLabel(product) }}</span>
    </span>

    <div class="flex shrink-0 flex-col items-end tabular-nums">
      <span v-if="!upgrade && price.discounted" class="theme-price-original text-[11px] leading-tight"
        :aria-label="t('products.originalPriceAria', { price: formatPrice(product.price_amount, siteCurrency) })">
        {{ formatPrice(product.price_amount, siteCurrency) }}
      </span>
      <strong v-if="upgrade" class="text-sm font-semibold">{{ t('storefront.priceOnRequest') }}</strong>
      <span v-else class="flex items-baseline gap-1 whitespace-nowrap" :class="price.class" :aria-label="price.aria">
        <b class="text-[19px] font-bold leading-tight tracking-tight">{{ formatPrice(price.amount, '') }}</b>
        <span v-if="siteCurrency" class="text-[11px] font-semibold text-muted-foreground">{{ siteCurrency }}</span>
      </span>
    </div>

    <button
      type="button"
      class="prow-buy inline-flex h-9 shrink-0 items-center justify-center gap-1.5 rounded-full bg-foreground text-[13px] font-semibold text-background disabled:pointer-events-none disabled:bg-secondary disabled:text-muted-foreground max-md:w-9"
      :aria-label="mise ? t('mise.details') : t('products.quickBuyAria')"
      :disabled="soldOut && !mise"
      @click.stop="mise ? $emit('click', product.slug) : isSmsProduct(product) ? smsRouter.push(`/products/${encodeURIComponent(product.slug)}`) : $emit('quickBuy', product)"
      @keydown.enter.stop
    >
      <ArrowRight v-if="mise" class="size-4" aria-hidden="true" />
      <ShoppingCart v-else-if="!soldOut" class="h-4 w-4 md:h-3.5 md:w-3.5" />
      <span class="max-md:hidden">{{ mise ? t('mise.details') : soldOut ? t('quickBuy.soldOut') : t('products.quickBuy') }}</span>
    </button>
  </article>

  <article v-else class="group relative flex h-full min-w-0 flex-col rounded-xl border bg-card transition-colors hover:border-sky-600/60">
    <router-link
      :to="{ name: 'product-detail', params: { slug: product.slug } }"
      class="flex flex-1 flex-col overflow-hidden rounded-xl focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-600"
    >
      <div
        class="relative grid aspect-[16/9] place-items-center overflow-hidden bg-secondary"
        :class="soldOut && 'grayscale'"
        :style="{ '--h': hue }"
      >
        <img
          v-if="hasImage"
          :src="displayImageSrc"
          alt=""
          loading="lazy"
          decoding="async"
          class="size-full object-cover"
          @error="handleImageError"
        />
        <span v-else aria-hidden="true" class="text-5xl font-extrabold text-[hsl(var(--h)_55%_38%)] dark:text-[hsl(var(--h)_55%_76%)]">
          {{ monogram }}
        </span>
        <div class="absolute bottom-2.5 left-2.5 flex flex-wrap items-center gap-1.5">
          <span
            class="rounded-md px-2 py-0.5 text-xs font-semibold"
            :class="mise ? 'bg-emerald-100 text-emerald-900 dark:bg-emerald-900 dark:text-emerald-100' : 'bg-card text-foreground'"
          >
            {{ mise ? t('mise.supplier') : getFulfillmentTypeLabel(displayFulfillmentType(product)) }}
          </span>
          <span v-if="flag" class="pcard-flag" :class="flag.class">{{ flag.label }}</span>
        </div>
      </div>

      <div class="flex flex-1 flex-col px-4 pt-4 sm:px-5 sm:pt-5">
        <div class="flex min-w-0 items-start justify-between gap-2.5">
          <h3 class="line-clamp-2 text-lg font-bold leading-snug group-hover:text-sky-700 dark:group-hover:text-sky-300">
            {{ title }}
          </h3>
          <ArrowRight class="mt-0.5 size-5 shrink-0 text-sky-700 dark:text-sky-300" aria-hidden="true" />
        </div>
        <p v-if="specification" class="mt-1 text-sm font-medium">{{ specification }}</p>
        <p v-if="description" class="mt-2 line-clamp-2 text-base text-muted-foreground">{{ description }}</p>
      </div>

      <div class="mx-4 mb-4 mt-4 flex min-h-10 items-end gap-2 border-t pt-3 sm:mx-5 sm:mb-5" :class="!mise && 'pr-10'">
        <strong v-if="upgrade" class="text-lg font-bold">{{ t('storefront.priceOnRequest') }}</strong>
        <div v-else class="flex min-w-0 flex-col tabular-nums">
          <span
            v-if="price.discounted"
            class="theme-price-original text-xs"
            :aria-label="t('products.originalPriceAria', { price: formatPrice(product.price_amount, siteCurrency) })"
          >
            {{ formatPrice(product.price_amount, siteCurrency) }}
          </span>
          <strong class="text-lg font-bold" :class="price.class" :aria-label="price.aria">
            {{ formatPrice(price.amount, siteCurrency) }}
          </strong>
        </div>
      </div>
    </router-link>
    <button
      v-if="!mise && !isSmsProduct(product)"
      type="button"
      class="absolute bottom-3 right-3 grid size-9 place-items-center rounded-lg bg-secondary text-foreground transition-colors hover:bg-sky-100 hover:text-sky-800 disabled:opacity-40 dark:hover:bg-sky-900 dark:hover:text-sky-100 sm:bottom-4 sm:right-4"
      :aria-label="t('products.quickBuyAria')"
      :disabled="soldOut"
      @click="isSmsProduct(product) ? smsRouter.push(`/products/${encodeURIComponent(product.slug)}`) : $emit('quickBuy', product)"
    >
      <ShoppingCart class="size-4" aria-hidden="true" />
    </button>
  </article>
</template>

<script lang="ts">
import { displayFulfillmentType } from '@/utils/smsReceive'

/** 列表模式的列：商品 | 交付方式 | 库存 | 价格 | 购买。表头和每一行共用，才能对齐 */
export const rowColsClass = 'md:grid md:grid-cols-[minmax(0,1fr)_6.5rem_8.5rem_8rem_5.25rem]'
</script>

<script setup lang="ts">
import { useRouter } from 'vue-router'
import { isSmsProduct, smsImageFallback } from '@/utils/smsCapacity'
import SmsCapacityLabel from '@/components/SmsCapacityLabel.vue'

import { useI18n } from 'vue-i18n'
import { computed, ref, watch } from 'vue'
import { ArrowRight, Clock, ShoppingCart, Zap } from 'lucide-vue-next'
import { isMiseCatalogSku, isMiseProduct, isMiseUpgrade } from '../utils/miseSelection'
import { formatSkuSpecValues } from '../utils/sku'
import { getFirstImageUrl, getImageUrl, placeholderHue } from '../utils/image'
import { useLocalized, useProductLabels } from '../composables/useProduct'

const smsRouter = useRouter()
const props = withDefaults(defineProps<{
  product: any
  maxTags?: number
  /** 列表模式的表格行，需放在使用 rowColsClass 表头的容器里 */
  row?: boolean
}>(), {
  maxTags: 2,
  row: false,
})

defineEmits<{
  click: [slug: string]
  quickBuy: [product: any]
}>()

const { locale, t } = useI18n()
const { getLocalizedText, siteCurrency, formatPrice } = useLocalized()
const { getFulfillmentTypeLabel, getStockStatusLabel, isSoldOut, hasPromotionPrice, getPromotionPriceAmount, hasPromotionRules, hasWholesalePrices, getCardExclusivePrice } = useProductLabels()
const exclusivePrice = computed(() => getCardExclusivePrice(props.product))

const mise = computed(() => isMiseProduct(props.product))
const upgrade = computed(() => isMiseUpgrade(props.product))
const title = computed(() => upgrade.value ? t('storefront.upgradeTitle') : getLocalizedText(props.product.title))
const soldOut = computed(() => isSoldOut(props.product))
const description = computed(() => getLocalizedText(props.product.description))
const specification = computed(() => {
  if (upgrade.value) return t('storefront.upgradeToPlus')
  if (!mise.value || !Array.isArray(props.product.skus)) return ''

  const codeSkus = props.product.skus.filter((sku: {
    sku_code?: string; is_active?: boolean; spec_values?: unknown; price_amount?: string
  }) => sku.is_active !== false && sku.sku_code?.endsWith('-code') && isMiseCatalogSku(sku.sku_code))
  const defaultSku = codeSkus.find((sku: { price_amount?: string }) => (
    Number(sku.price_amount) === Number(props.product.price_amount)
  )) ?? codeSkus[0]
  return formatSkuSpecValues(defaultSku?.spec_values, locale.value)
})

const price = computed(() => {
  const p = props.product
  if (exclusivePrice.value !== null) {
    return { amount: exclusivePrice.value, discounted: true, class: 'text-amber-600 dark:text-amber-300', aria: undefined }
  }
  if (hasPromotionPrice(p)) {
    const amount = getPromotionPriceAmount(p)
    return { amount, discounted: true, class: 'theme-price-promotion', aria: t('products.promotionPriceAria', { price: formatPrice(amount, siteCurrency.value) }) }
  }
  return { amount: p.price_amount, discounted: false, class: soldOut.value ? 'text-muted-foreground' : '', aria: t('products.priceAria', { price: formatPrice(p.price_amount, siteCurrency.value) }) }
})

// 封面左上角只放一个最重要的优惠标记
const deal = computed(() => {
  const p = props.product
  if (exclusivePrice.value !== null) return { label: t('products.memberPriceTag'), class: 'bg-amber-400 text-black' }
  if (hasPromotionPrice(p)) return { label: t('products.promotionTag'), class: 'bg-danger text-white' }
  if (hasWholesalePrices(p)) return { label: t('products.wholesaleTag'), class: 'bg-success text-white dark:bg-emerald-950 dark:text-emerald-200' }
  if (hasPromotionRules(p)) return { label: t('products.promotionBadge'), class: 'bg-warm text-white dark:bg-amber-900 dark:text-amber-200' }
  return null
})

const flag = computed(() => soldOut.value
  ? { label: t('products.stockStatus.outOfStock'), class: 'bg-foreground text-background' }
  : deal.value)

const stock = computed(() => ({
  low_stock: { text: 'font-medium text-warning', dot: 'bg-warning' },
  out_of_stock: { text: 'text-muted-foreground', dot: 'bg-muted-foreground/50' },
} as Record<string, { text: string; dot: string }>)[props.product?.stock_status] ?? { text: 'text-muted-foreground', dot: 'bg-success' })

// 无图时用标题首字，托盘和字的色相由商品 id 派生
const monogram = computed(() => Array.from(title.value.trim())[0] ?? '')
const hue = computed(() => placeholderHue(props.product?.id))

const imageErrored = ref(false)
const attemptIdx = ref(0)

const imageCandidates = computed<string[]>(() => {
  const arr: string[] = []
  const primary = getFirstImageUrl(props.product?.images) || smsImageFallback(props.product)
  if (primary) arr.push(primary)
  const categoryIcon = props.product?.category?.icon
  if (categoryIcon) {
    const resolved = getImageUrl(categoryIcon)
    if (resolved && resolved !== primary) arr.push(resolved)
  }
  return arr
})

const displayImageSrc = computed(() => imageCandidates.value[attemptIdx.value] ?? '')
const hasImage = computed(() => Boolean(displayImageSrc.value) && !imageErrored.value)

watch(imageCandidates, () => {
  attemptIdx.value = 0
  imageErrored.value = false
}, { deep: true })

const handleImageError = () => {
  if (attemptIdx.value < imageCandidates.value.length - 1) {
    attemptIdx.value++
  } else {
    imageErrored.value = true
  }
}
</script>

<style scoped>
.pcard-tile {
  box-shadow: 0 10px 20px -10px rgba(0, 0, 0, 0.4);
  transition: transform 350ms var(--ui-ease-out);
}

.prow {
  transition: background-color 200ms, box-shadow 200ms, transform 200ms var(--ui-ease-out);
}
@media (hover: hover) {
  .prow:hover {
    background: var(--color-card);
    transform: translateY(-1px);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.05), 0 14px 28px -16px rgba(0, 0, 0, 0.22);
  }
  .dark .prow:hover {
    background: var(--color-secondary);
    box-shadow: 0 0 0 1px rgba(255, 255, 255, 0.12);
  }
}
.prow-buy {
  transition: transform 200ms var(--ui-ease-out);
}
@media (hover: hover) {
  .prow:hover .prow-buy:not(:disabled) {
    transform: scale(1.06);
  }
  .prow:hover .pcard-tile {
    transform: scale(1.1) rotate(-3deg);
  }
}

.pcard-flag {
  border-radius: 999px;
  padding: 0 0.5rem;
  font-size: 11px;
  font-weight: 700;
  line-height: 22px;
}

@media (prefers-reduced-motion: reduce) {
  .pcard-tile {
    transition: none;
  }
}
</style>
