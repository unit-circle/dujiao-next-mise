<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminProduct } from '@/api/types'

type StockProduct = Pick<AdminProduct, 'is_mapped' | 'fulfillment_type' | 'auto_stock_available' | 'auto_stock_total' | 'auto_stock_locked' | 'auto_stock_sold' | 'manual_stock_total'>
const props = defineProps<{ product: StockProduct }>()
const { t } = useI18n()
const count = (value: unknown) => {
  const number = Number(value)
  return Number.isFinite(number) ? Math.max(Math.floor(number), 0) : 0
}
const rawAvailable = computed(() => props.product.is_mapped && props.product.fulfillment_type === 'manual'
  ? props.product.manual_stock_total
  : props.product.auto_stock_available)
const unlimited = computed(() => Number(rawAvailable.value) === -1)
const available = computed(() => count(rawAvailable.value))
const summary = computed(() => {
  if (unlimited.value) return t(props.product.is_mapped ? 'admin.products.stock.upstreamUnlimited' : 'admin.products.stock.unlimited')
  // An upstream availability count is not a local card inventory or an order-sales count.
  if (props.product.is_mapped) return t(available.value === 0 ? 'admin.products.stock.upstreamSoldOut' : 'admin.products.stock.upstreamAvailable', { available: available.value })
  return t('admin.products.stock.summary', {
    available: available.value,
    total: count(props.product.auto_stock_total),
    locked: count(props.product.auto_stock_locked),
    sold: count(props.product.auto_stock_sold),
  })
})
</script>

<template>
  <span
    data-product-stock
    class="rounded-full border px-2 py-0.5 text-[11px]"
    :class="unlimited || available > 0 ? 'border-emerald-200 bg-emerald-50 text-emerald-700' : 'border-rose-200 bg-rose-50 text-rose-700'"
  >{{ summary }}</span>
</template>
