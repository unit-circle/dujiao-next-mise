import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useCartStore, type CartItem } from '../stores/cart'
import { useAppStore } from '../stores/app'
import { amountToCents, centsToAmount, parseInteger } from '../utils/money'
import { buildSkuDisplayText, normalizeSkuId } from '../utils/sku'
import {
  refreshCartStockSnapshots,
  cartItemPurchaseLimit as itemPurchaseLimit,
  cartItemPurchaseMin as itemPurchaseMin,
} from '../utils/cartStock'
import { getImageUrl } from '../utils/image'
import { normalizeStockTotal, availableStockFromQuantity } from '../utils/publicStock'
import { useLocalized, useProductLabels } from './useProduct'
import { toast } from './useToast'

/**
 * 购物车页面共享逻辑（classic + vault 双模板共用）。
 * 完整保留原 views/Cart.vue 的行为，仅抽离为 composable。
 */
export function useCart() {
  const cartStore = useCartStore()
  const appStore = useAppStore()
  const { t } = useI18n()

  const { getLocalizedText, siteCurrency, formatPrice } = useLocalized()
  const { resolveWholesalePriceAmount } = useProductLabels()
  const totalCurrency = computed(() => siteCurrency.value || 'CNY')

  const cartItems = computed(() => cartStore.items)
  const totalItems = computed(() => cartStore.totalItems)
  const quantityWarnings = ref<Record<string, string>>({})

  const cartProductQuantities = computed(() => {
    const quantities = new Map<number, number>()
    for (const item of cartItems.value) {
      const productId = Number(item.productId || 0)
      const qty = parseInteger(item.quantity)
      if (!Number.isFinite(productId) || productId <= 0 || qty === null || qty <= 0) continue
      quantities.set(productId, (quantities.get(productId) || 0) + qty)
    }
    return quantities
  })

  // 只估算基础价/批发价，不回写购物车原价；活动、会员和优惠券以结算预览为准。
  const itemUnitPriceCents = (item: CartItem) => {
    const baseCents = amountToCents(item.priceAmount)
    const qty = parseInteger(item.quantity)
    if (baseCents === null || appStore.isResellerTenant || qty === null || qty <= 0) return baseCents
    const productQuantity = cartProductQuantities.value.get(Number(item.productId || 0)) || qty
    const wholesaleCents = amountToCents(resolveWholesalePriceAmount(
      item, item.priceAmount, productQuantity, item.skuId, item.skuCode, qty,
    ))
    return wholesaleCents ?? baseCents
  }

  const itemSubtotalCents = (item: CartItem) => {
    const unitCents = itemUnitPriceCents(item)
    const qty = parseInteger(item.quantity)
    if (unitCents === null || qty === null) return null
    const subtotal = unitCents * qty
    return Number.isSafeInteger(subtotal) ? subtotal : null
  }

  const totalAmount = computed(() => centsToAmount(cartItems.value.reduce(
    (sum, item) => sum + (itemSubtotalCents(item) ?? 0), 0,
  )))

  const removeWithUndo = (item: CartItem) => {
    const removedItem = { ...item }
    cartStore.removeItem(item.productId, item.skuId)
    toast.info(t('cart.removed'), {
      duration: 5000,
      action: {
        label: t('cart.undo'),
        onClick: () => {
          cartStore.addItem(removedItem, removedItem.quantity)
        },
      },
    })
  }

  const itemUnitPrice = (item: CartItem) => {
    const cents = itemUnitPriceCents(item)
    return formatPrice(cents === null ? '-' : centsToAmount(cents), totalCurrency.value)
  }

  const itemSubtotal = (item: CartItem) => {
    const cents = itemSubtotalCents(item)
    return formatPrice(cents === null ? '-' : centsToAmount(cents), totalCurrency.value)
  }

  const updateQty = (item: CartItem, qty: number) => {
    const key = cartItemKey(item)
    quantityWarnings.value[key] = ''
    const max = itemMaxQuantity(item)
    const available = itemAvailableStock(item)
    const purchaseLimit = itemPurchaseLimit(item)
    const purchaseMin = itemPurchaseMin(item)
    if (qty < purchaseMin) {
      if (purchaseMin > 1) {
        quantityWarnings.value[key] = t('cart.minPurchaseNotMet', { count: purchaseMin })
      }
      return
    }
    if (qty > max) {
      if (max <= 0) {
        quantityWarnings.value[key] = t('cart.stockOut')
      } else if (purchaseLimit !== null && max === purchaseLimit && (available === null || purchaseLimit < available)) {
        quantityWarnings.value[key] = t('cart.maxPurchaseExceeded', { count: purchaseLimit })
      } else {
        quantityWarnings.value[key] = t('cart.stockExceeded', { count: max })
      }
      return
    }
    cartStore.updateQuantity(item.productId, qty, item.skuId)
  }

  const handleQtyChange = (item: CartItem, event: Event) => {
    const target = event.target as HTMLInputElement
    const value = parseInt(target.value, 10)
    const purchaseMin = itemPurchaseMin(item)
    if (!Number.isFinite(value) || value < purchaseMin) {
      target.value = String(item.quantity)
      return
    }
    updateQty(item, value)
    target.value = String(item.quantity)
  }

  const cartItemKey = (item: CartItem) => `${item.productId}:${normalizeSkuId(item.skuId)}`

  const itemSkuDisplay = (item: CartItem) => buildSkuDisplayText({
    skuCode: item.skuCode,
    specValues: item.skuSpecValues,
    fallback: t('productDetail.skuFallback'),
    locale: appStore.locale,
  })

  const cartItemImage = (item: CartItem) => {
    const rawImage = String(item.image || '').trim()
    if (!rawImage) return ''
    return getImageUrl(rawImage)
  }

  const hasItemStockSnapshot = (item: CartItem) => Boolean(String(item.skuStockSnapshotAt || '').trim())

  const shouldEnforceItemStock = (item: CartItem) => {
    if (item.skuStockQuantityHidden === true) return false
    if (item.fulfillmentType === 'auto') return true
    if (item.fulfillmentType === 'upstream') return true
    if (item.fulfillmentType !== 'manual') return false
    if (!hasItemStockSnapshot(item)) return false
    const total = normalizeStockTotal(item.skuManualStockTotal)
    if (total === -1) return false
    if (item.skuStockEnforced === true) return true
    if (item.skuStockEnforced === false) return false
    return true
  }

  const itemAvailableStock = (item: CartItem) => {
    if (item.skuStockQuantityHidden === true) {
      return item.skuStockStatus === 'out_of_stock' ? 0 : null
    }
    if (!shouldEnforceItemStock(item)) return null
    if (item.fulfillmentType === 'upstream') {
      return availableStockFromQuantity(item.skuUpstreamStock)
    }
    if (item.fulfillmentType === 'auto') {
      return availableStockFromQuantity(item.skuAutoStockAvailable)
    }
    const total = normalizeStockTotal(item.skuManualStockTotal)
    if (total === -1) return null
    return total
  }

  const itemMaxQuantity = (item: CartItem) => {
    const available = itemAvailableStock(item)
    const purchaseLimit = itemPurchaseLimit(item)
    if (available === null && purchaseLimit === null) return Number.MAX_SAFE_INTEGER
    if (available === null) return purchaseLimit || 0
    if (purchaseLimit === null) return Math.max(available, 0)
    return Math.max(Math.min(available, purchaseLimit), 0)
  }

  const itemStockHint = (item: CartItem) => {
    const available = itemAvailableStock(item)
    const purchaseLimit = itemPurchaseLimit(item)
    const maxQuantity = itemMaxQuantity(item)
    if (available === null) return ''
    if (available <= 0) return t('cart.stockOut')
    if (purchaseLimit !== null && maxQuantity === purchaseLimit && purchaseLimit < available) {
      return t('cart.maxPurchaseExceeded', { count: purchaseLimit })
    }
    return t('cart.stockRemaining', { count: available })
  }

  const quantityWarning = (item: CartItem) => quantityWarnings.value[cartItemKey(item)] || ''

  onMounted(() => {
    void refreshCartStockSnapshots(cartStore)
  })

  return {
    // helpers / formatters
    getLocalizedText,
    formatPrice,
    totalCurrency,
    // state
    cartItems,
    totalItems,
    totalAmount,
    // item display
    cartItemKey,
    cartItemImage,
    itemSkuDisplay,
    itemUnitPrice,
    itemSubtotal,
    itemStockHint,
    quantityWarning,
    // purchase limits
    itemPurchaseMin,
    itemMaxQuantity,
    // actions
    removeWithUndo,
    updateQty,
    handleQtyChange,
  }
}
