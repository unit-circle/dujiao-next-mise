<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { smsReceiveAdminAPI } from '@/api/smsReceive'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
interface Row { id: string; user_id: number; provider_id: string; commerce_order_no?: string; pool_id: number; country_name: string; phone: string; price_cny: string; quoted_cost_usd: string; actual_cost_usd: string; status: string; provider_status: string; provider_checked_at?: string; provider_error: string; check_state: string; cost_difference: boolean; cancel_requested: boolean; payment_method: string }
const { t } = useI18n()
const rows = ref<Row[]>([]), page = ref(1), total = ref(0), busy = ref(false), error = ref('')
const search = ref(''), status = ref(''), counts = ref<Record<string, number>>({})
const states = ['pending_payment', 'creating', 'waiting', 'received', 'refunded', 'refund_pending', 'cancelled', 'reconciling', 'manual_review', 'code_pending']
let filters = { search: '', status: '' }, disposed = false, timer: ReturnType<typeof setInterval> | undefined
const pending = computed(() => ['pending_payment','creating','waiting','reconciling','code_pending','refund_pending'].reduce((sum, key) => sum + (counts.value[key] || 0), 0))
const date = (value?: string) => value ? new Date(value).toLocaleString() : '—'
const label = (state: string) => states.includes(state) ? t(`smsReceive.pool.status.${state}`) : t('smsReceive.pool.notChecked')
async function load(delta = 0, apply = false) {
  if (busy.value) return
  busy.value = true; error.value = ''
  const next = apply ? 1 : page.value + delta
  const nextFilters = apply ? { search: search.value.trim(), status: status.value } : filters
  try {
    const { data } = await smsReceiveAdminAPI.poolOrders({ page: next, page_size: 20, ...nextFilters })
    if (disposed) return
    rows.value = data.data.items; total.value = data.data.total; counts.value = data.data.status_counts; page.value = next; filters = nextFilters
  } catch (e: any) { if (!disposed) error.value = e?.message || t('smsReceive.failed') }
  finally { if (!disposed) busy.value = false }
}
async function check(row: Row) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { const { data } = await smsReceiveAdminAPI.poolCheck(row.id); if (!disposed) rows.value = rows.value.map(item => item.id === row.id ? data.data : item) }
  catch (e: any) { if (!disposed) error.value = e?.message || t('smsReceive.failed') }
  finally { if (!disposed) busy.value = false }
}
onMounted(() => { void load(); timer = setInterval(() => { if (!document.hidden) void load() }, 30000) })
onUnmounted(() => { disposed = true; clearInterval(timer) })
</script>
<template>
  <section class="rounded-xl border bg-card p-5 space-y-4">
    <div class="flex flex-wrap justify-between gap-3"><h2 class="font-semibold">{{ t('smsReceive.pool.orders') }}</h2><Button variant="outline" :disabled="busy" @click="load()">{{ t('smsReceive.refresh') }}</Button></div>
    <p class="text-xs leading-relaxed text-muted-foreground">{{ t('smsReceive.pool.monitorHint') }}</p>
    <form class="flex flex-wrap gap-3" @submit.prevent="load(0, true)"><Input v-model="search" class="min-w-48 flex-1" :placeholder="t('smsReceive.pool.orderSearch')" :aria-label="t('smsReceive.pool.orderSearch')" maxlength="128" /><select v-model="status" class="rounded-md border bg-background p-2" :aria-label="t('smsReceive.pool.statusLabel')"><option value="">{{ t('smsReceive.pool.allStatuses') }}</option><option v-for="state in states" :key="state" :value="state">{{ label(state) }}</option></select><Button :disabled="busy">{{ t('smsReceive.pool.filter') }}</Button></form>
    <div class="grid grid-cols-2 gap-3 sm:grid-cols-4"><div class="rounded-lg bg-muted/40 p-3 text-sm">{{ t('smsReceive.pool.totalOrders') }}<strong class="block text-2xl">{{ total }}</strong></div><div class="rounded-lg bg-muted/40 p-3 text-sm">{{ t('smsReceive.pool.pendingOrders') }}<strong class="block text-2xl">{{ pending }}</strong></div><div class="rounded-lg bg-muted/40 p-3 text-sm">{{ label('refunded') }}<strong class="block text-2xl">{{ counts.refunded || 0 }}</strong></div><div class="rounded-lg bg-muted/40 p-3 text-sm">{{ label('manual_review') }}<strong class="block text-2xl">{{ counts.manual_review || 0 }}</strong></div></div>
    <p v-if="error" role="alert" class="text-destructive text-sm">{{ error }}</p>
    <div class="overflow-x-auto"><table class="w-full min-w-[1050px] text-left text-sm"><thead><tr><th class="p-2">{{ t('smsReceive.pool.order') }}</th><th class="p-2">{{ t('smsReceive.pool.providerOrder') }}</th><th class="p-2">{{ t('smsReceive.pool.customer') }}</th><th class="p-2">{{ t('smsReceive.pool.phone') }}</th><th class="p-2">{{ t('smsReceive.pool.amounts') }}</th><th class="p-2">{{ t('smsReceive.pool.reconciliation') }}</th></tr></thead>
      <tbody><tr v-for="row in rows" :key="row.id" class="border-t align-top">
        <td class="p-2 max-w-52 break-all font-mono text-xs">{{ row.id }}<p v-if="row.commerce_order_no" class="mt-2">{{ t('smsReceive.pool.paymentOrder') }}: {{ row.commerce_order_no }}</p></td>
        <td class="p-2 max-w-44 break-all"><span class="font-mono text-xs">{{ row.provider_id || '—' }}</span><p class="mt-2 text-xs">{{ row.country_name }} · {{ t('smsReceive.pool.pool') }} #{{ row.pool_id }}</p></td>
        <td class="p-2">#{{ row.user_id }}</td><td class="p-2 whitespace-nowrap">{{ row.phone || '—' }}</td>
        <td class="p-2 whitespace-nowrap text-xs space-y-1"><p>{{ t('smsReceive.pool.price') }}: ¥{{ row.price_cny }}</p><p>{{ t('smsReceive.pool.quotedCost') }}: ${{ row.quoted_cost_usd }}</p><p>{{ t('smsReceive.pool.actualCost') }}: {{ row.actual_cost_usd ? `$${row.actual_cost_usd}` : '—' }}</p><p v-if="row.cost_difference" class="text-amber-700">{{ t('smsReceive.pool.costDifference') }}</p><p v-if="row.status === 'refunded'">{{ t('smsReceive.pool.refundAmount') }}: ¥{{ row.price_cny }}</p></td>
        <td class="p-2 min-w-56 text-xs space-y-2"><p>{{ t('smsReceive.pool.localStatus') }}: {{ label(row.status) }}</p><p>{{ t('smsReceive.pool.upstreamStatus') }}: {{ label(row.provider_status) }}</p><p :class="['mismatch', 'unconfirmed'].includes(row.check_state) ? 'text-amber-700' : 'text-muted-foreground'">{{ t(`smsReceive.pool.checkStates.${row.check_state}`) }}</p><p v-if="row.cancel_requested && !['received', 'refunded', 'cancelled'].includes(row.status)" class="text-amber-700">{{ t('smsReceive.pool.cancelling') }}</p><p>{{ t('smsReceive.pool.checkedAt') }}: {{ date(row.provider_checked_at) }}</p><Button size="sm" variant="outline" :disabled="busy || !row.provider_id" @click="check(row)">{{ t('smsReceive.pool.checkUpstream') }}</Button></td>
      </tr><tr v-if="!rows.length"><td colspan="6" class="p-4 text-center">{{ t('smsReceive.empty') }}</td></tr></tbody>
    </table></div>
    <div v-if="total > 20" class="flex items-center gap-3"><Button variant="outline" :disabled="page <= 1 || busy" @click="load(-1)">{{ t('walletCustomers.previous') }}</Button><span>{{ page }}</span><Button variant="outline" :disabled="page * 20 >= total || busy" @click="load(1)">{{ t('walletCustomers.next') }}</Button></div>
  </section>
</template>
