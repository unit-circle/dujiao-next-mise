<script setup lang="ts">
import { orderDisplayStatus } from '@/utils/status'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown } from 'lucide-vue-next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { orderLeaves } from '../utils/afterSales'
import { useOrderDisplayHelpers } from '../composables/useOrderDisplayHelpers'
defineProps<{ orders: any[] }>()
const emit = defineEmits<{ view: [orderNo: string] }>()
const expanded = ref<Set<string>>(new Set())
const { t } = useI18n()
const { getLocalizedText, formatDate, formatMoney, statusLabel, statusVariant, orderItemSkuText } = useOrderDisplayHelpers(computed(() => null))
function toggle(no: string) { const next = new Set(expanded.value); if (next.has(no)) next.delete(no); else next.add(no); expanded.value = next }
</script>

<template>
  <div class="order-accordion-list">
    <article v-for="order in orders" :key="order.order_no" class="order-accordion">
      <button type="button" class="order-accordion-heading" :aria-expanded="expanded.has(order.order_no)" :aria-controls="`items-${order.order_no}`" @click="toggle(order.order_no)"><ChevronDown :size="18" class="order-chevron" :class="{ expanded: expanded.has(order.order_no) }" /><div class="order-accordion-summary"><strong>{{ t('orders.orderNo') }} #{{ order.order_no }}</strong><div><span>{{ formatDate(order.created_at) }}</span><Badge :variant="statusVariant(orderDisplayStatus(order))" size="sm">{{ statusLabel(orderDisplayStatus(order)) }}</Badge></div></div><strong class="order-accordion-total">{{ formatMoney(order.total_amount, order.currency) }}</strong></button>
      <div v-if="expanded.has(order.order_no)" :id="`items-${order.order_no}`" class="order-accordion-items">
        <div v-for="leaf in orderLeaves(order)" :key="leaf.order_no" class="order-accordion-item"><div class="order-accordion-item-main"><div class="min-w-0"><button type="button" class="order-item-name" @click="emit('view', leaf.order_no)">{{ (leaf.items || []).map((item: any) => getLocalizedText(item.title)).join(' · ') || leaf.order_no }}</button><p v-for="(item, index) in leaf.items || []" :key="index" class="mt-1 text-xs text-muted-foreground">{{ orderItemSkuText(item) }} · {{ t('afterSales.itemQuantity', { count: item.quantity }) }}</p></div><strong>{{ formatMoney(leaf.total_amount, leaf.currency || order.currency) }}</strong></div><div class="mt-4 flex flex-wrap items-center justify-between gap-3"><Badge :variant="statusVariant(orderDisplayStatus(leaf))" size="sm">{{ statusLabel(orderDisplayStatus(leaf)) }}</Badge><div class="flex gap-2"><Button v-if="order.status === 'pending_payment'" as-child size="sm"><RouterLink :to="`/pay?order_no=${encodeURIComponent(order.order_no)}`">{{ t('orders.payNow') }}</RouterLink></Button><Button variant="outline" size="sm" @click="emit('view', leaf.order_no)">{{ t('afterSales.view') }}</Button></div></div></div>
      </div>
    </article>
  </div>
</template>

<style scoped>
.order-accordion-list{display:grid;gap:14px}.order-accordion{border:1px solid var(--ui-border,#dbe1e8);border-radius:12px;overflow:hidden;background:var(--ui-bg-elevated,#fff)}.order-accordion-heading{display:flex;align-items:center;gap:16px;width:100%;padding:20px;text-align:left;background:var(--ui-bg-muted,#f8fafc)}.order-accordion-heading:focus-visible,.order-item-name:focus-visible{outline:2px solid var(--ui-accent,#1971c2);outline-offset:-3px}.order-chevron{flex-shrink:0;transform:rotate(-90deg);color:var(--ui-text-muted);transition:transform .15s}.order-chevron.expanded{transform:none}.order-accordion-summary{flex:1;min-width:0}.order-accordion-summary>strong{display:block;font-size:14px;overflow-wrap:anywhere}.order-accordion-summary>div{display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin-top:9px;font-size:12px;color:var(--ui-text-muted)}.order-accordion-total{font-size:14px;white-space:nowrap}.order-accordion-item{padding:20px;border-top:1px solid var(--ui-border,#dbe1e8)}.order-accordion-item-main{display:flex;justify-content:space-between;gap:18px;font-size:14px}.order-accordion-item-main>strong{white-space:nowrap}.order-item-name{text-align:left;color:var(--ui-accent,#1971c2);font-size:15px;font-weight:600}.order-item-name:hover{text-decoration:underline}@media(max-width:560px){.order-accordion-heading{gap:10px;padding:16px;flex-wrap:wrap}.order-accordion-summary{flex-basis:calc(100% - 30px)}.order-accordion-total{margin-left:28px}.order-accordion-item{padding:16px}.order-accordion-item-main{flex-wrap:wrap}}
</style>
