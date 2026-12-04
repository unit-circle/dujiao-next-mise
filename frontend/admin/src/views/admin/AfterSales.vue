<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription } from '@/components/ui/dialog'
import { afterSalesAdminAPI, type AfterSaleCase } from '@/api/afterSales'
import { afterSaleStates, afterSaleState, canReviewAfterSale, canFreezeAfterSale, canSettleAfterSale } from '@/utils/afterSales'
import { confirmAction } from '@/utils/confirm'

const { t, locale } = useI18n()
const rows = ref<AfterSaleCase[]>([])
const page = ref(1)
const total = ref(0)
const keyword = ref('')
const filter = ref('')
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const detailError = ref('')
const selected = ref<AfterSaleCase | null>(null)
const note = ref('')
const channel = ref('wechat')
const recipient = ref('')
const payoutReference = ref('')
const confirmed = ref(false)
const date = (value: string) => value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString(locale.value) : '—'
const money = (amount: string, currency: string) => `${amount || '0.00'} ${currency || ''}`
const state = (value: string) => t(`afterSales.status.${afterSaleState(value)}`)
const cashState = (value: string) => t(`afterSales.cash.${['none', 'frozen', 'paid', 'canceled'].includes(value) ? value : 'unknown'}`)
async function load(reset = false) {
  if (reset) page.value = 1
  loading.value = true; error.value = ''
  try { const { data } = await afterSalesAdminAPI.list({ page: page.value, page_size: 20, order_no: keyword.value.trim() || undefined, status: filter.value || undefined }); rows.value = Array.isArray(data.data) ? data.data : data.data?.items || []; total.value = data.pagination?.total ?? rows.value.length }
  catch (e: any) { error.value = e.message || t('afterSales.failed') }
  finally { loading.value = false }
}
async function open(row: AfterSaleCase) {
  if (busy.value) return
  busy.value = true; error.value = ''; detailError.value = ''
  try { const { data } = await afterSalesAdminAPI.detail(row.id); selected.value = data.data; note.value = ''; channel.value = data.data.cash_channel || 'wechat'; recipient.value = data.data.cash_recipient || ''; payoutReference.value = data.data.payout_reference || ''; confirmed.value = false }
  catch (e: any) { error.value = e.message || t('afterSales.failed') }
  finally { busy.value = false }
}
async function action(value: 'approve' | 'reject' | 'refresh_upstream' | 'freeze' | 'paid' | 'cancel') {
  if (!selected.value || busy.value) return
  if (['approve', 'reject'].includes(value) && !canReviewAfterSale(selected.value)) return
  if (value === 'freeze' && (!canFreezeAfterSale(selected.value) || !recipient.value.trim())) return
  if (value === 'paid' && !canSettleAfterSale(selected.value, payoutReference.value, confirmed.value)) return
  if (value !== 'refresh_upstream' && !await confirmAction({ title: t(`afterSales.actions.${value}`), description: t(`afterSales.confirm.${value}`), confirmText: t(`afterSales.actions.${value}`), cancelText: t('afterSales.close') })) return
  busy.value = true; detailError.value = ''
  const id = selected.value.id
  try {
    if (value === 'freeze' || value === 'paid' || value === 'cancel') await afterSalesAdminAPI.cash(id, { action: value, channel: channel.value, recipient: recipient.value.trim(), payout_reference: payoutReference.value.trim(), note: note.value.trim() })
    else await afterSalesAdminAPI.review(id, value, note.value.trim())
    const { data } = await afterSalesAdminAPI.detail(id); selected.value = data.data; confirmed.value = false
    await load()
  } catch (e: any) {
    detailError.value = e.message || t('afterSales.failed')
    // An uncertain network result is not a successful refund or payment.
    try { const { data } = await afterSalesAdminAPI.detail(id); selected.value = data.data } catch { /* Keep the visible error. */ }
  } finally { busy.value = false }
}
onMounted(() => load())
</script>

<template>
  <main class="space-y-5 p-4 sm:p-6">
    <div class="flex flex-wrap items-center justify-between gap-4"><div><h1 class="text-2xl font-bold">{{ t('afterSales.title') }}</h1><p class="mt-2 max-w-3xl text-sm leading-6 text-muted-foreground">{{ t('afterSales.description') }}</p></div><Button variant="outline" :disabled="loading || busy" @click="load()">{{ t('afterSales.refresh') }}</Button></div>
    <form class="flex flex-wrap items-end gap-3 rounded-xl border p-4" @submit.prevent="load(true)"><label class="grid flex-1 gap-2 text-sm min-w-52">{{ t('afterSales.orderNo') }}<Input v-model="keyword" :placeholder="t('afterSales.searchHint')" /></label><label class="grid gap-2 text-sm">{{ t('afterSales.state') }}<select v-model="filter" class="h-10 rounded-md border bg-background px-3"><option value="">{{ t('afterSales.all') }}</option><option v-for="value in afterSaleStates" :key="value" :value="value">{{ state(value) }}</option></select></label><Button type="submit" :disabled="loading || busy">{{ t('afterSales.search') }}</Button></form>
    <p v-if="error" role="alert" class="rounded-lg border border-destructive/30 p-3 text-sm text-destructive">{{ error }}</p>
    <div class="overflow-auto rounded-xl border"><table class="w-full text-left text-sm"><thead class="bg-muted/50 text-xs text-muted-foreground"><tr><th class="p-4">{{ t('afterSales.orderNo') }}</th><th class="p-4">{{ t('afterSales.kind') }}</th><th class="p-4">{{ t('afterSales.amount') }}</th><th class="p-4">{{ t('afterSales.state') }}</th><th class="p-4">{{ t('afterSales.cashTitle') }}</th><th class="p-4">{{ t('afterSales.updated') }}</th><th class="p-4">{{ t('afterSales.operations') }}</th></tr></thead><tbody><tr v-for="row in rows" :key="row.id" class="border-t"><td class="break-all p-4 font-medium">{{ row.order_no }}</td><td class="whitespace-nowrap p-4">{{ t(`afterSales.kinds.${['sms', 'supplier'].includes(row.kind) ? row.kind : 'other'}`) }}</td><td class="whitespace-nowrap p-4">{{ money(row.requested_amount, row.currency) }}</td><td class="whitespace-nowrap p-4">{{ state(row.status) }}</td><td class="p-4">{{ cashState(row.cash_status || 'none') }}</td><td class="whitespace-nowrap p-4">{{ date(row.updated_at) }}</td><td class="p-4"><Button size="sm" variant="outline" :disabled="busy" @click="open(row)">{{ t('afterSales.review') }}</Button></td></tr></tbody></table><p v-if="loading || !rows.length" class="p-8 text-center text-sm text-muted-foreground">{{ t(loading ? 'afterSales.loading' : 'afterSales.empty') }}</p></div>
    <div class="flex justify-between gap-3"><Button variant="outline" :disabled="loading || page === 1" @click="page--; load()">{{ t('afterSales.previous') }}</Button><span class="text-sm">{{ page }}</span><Button variant="outline" :disabled="loading || page * 20 >= total" @click="page++; load()">{{ t('afterSales.next') }}</Button></div>
    <Dialog :open="!!selected" @update:open="(value) => { if (!value && !busy) selected = null }"><DialogContent class="max-h-[90dvh] overflow-y-auto sm:max-w-2xl" @escape-key-down="(event) => { if (busy) event.preventDefault() }" @interact-outside="(event) => { if (busy) event.preventDefault() }"><DialogHeader><DialogTitle>{{ t('afterSales.review') }} #{{ selected?.id }}</DialogTitle><DialogDescription>{{ t('afterSales.reviewHint') }}</DialogDescription></DialogHeader>
      <template v-if="selected"><p v-if="detailError" role="alert" class="text-sm text-destructive">{{ detailError }}</p><div class="flex flex-wrap justify-between gap-3"><strong>{{ state(selected.status) }}</strong><RouterLink :to="{ path: '/orders', query: { order_id: selected.order_id } }" class="text-sm font-medium text-primary">{{ t('afterSales.relatedOrder') }} ↗</RouterLink></div>
        <dl class="grid grid-cols-2 gap-4 rounded-xl bg-muted/50 p-4 text-sm"><div class="col-span-2"><dt class="text-xs text-muted-foreground">{{ t('afterSales.orderNo') }}</dt><dd class="mt-1 break-all">{{ selected.order_no }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('afterSales.amount') }}</dt><dd class="mt-1">{{ money(selected.requested_amount, selected.currency) }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('afterSales.approved') }}</dt><dd class="mt-1">{{ money(selected.approved_amount, selected.currency) }}</dd></div><div v-if="selected.wallet_user_id"><dt class="text-xs text-muted-foreground">{{ t('afterSales.walletOwner') }}</dt><dd class="mt-1">#{{ selected.wallet_user_id }}</dd></div><div v-if="selected.kind === 'sms'"><dt class="text-xs text-muted-foreground">{{ t('afterSales.uses') }}</dt><dd class="mt-1">{{ selected.uses }} / {{ selected.total_uses }}</dd></div><div v-if="selected.provider_order_id" class="col-span-2"><dt class="text-xs text-muted-foreground">{{ t('afterSales.upstreamOrder') }}</dt><dd class="mt-1 break-all">{{ selected.provider_order_id }}</dd></div><div v-if="selected.upstream_status" class="col-span-2"><dt class="text-xs text-muted-foreground">{{ t('afterSales.upstreamState') }}</dt><dd class="mt-1 break-all">{{ selected.upstream_status }}</dd></div></dl>
        <div class="text-sm"><h3 class="font-semibold">{{ t('afterSales.reason') }}</h3><p class="mt-2 whitespace-pre-wrap">{{ selected.reason }}</p><p v-if="selected.admin_note" class="mt-3 whitespace-pre-wrap text-muted-foreground">{{ selected.admin_note }}</p></div>
        <label class="grid gap-2 text-sm">{{ t('afterSales.note') }}<textarea v-model="note" maxlength="500" rows="2" class="rounded-lg border bg-background p-3" :disabled="busy" /></label>
        <div class="flex flex-wrap gap-2"><Button v-if="canReviewAfterSale(selected)" :disabled="busy" @click="action('approve')">{{ t('afterSales.actions.approve') }}</Button><Button v-if="canReviewAfterSale(selected)" variant="destructive" :disabled="busy || !note.trim()" @click="action('reject')">{{ t('afterSales.actions.reject') }}</Button><Button v-if="selected.kind === 'supplier' && ['approved', 'upstream_pending', 'manual_review', 'settling'].includes(selected.status)" variant="outline" :disabled="busy" @click="action('refresh_upstream')">{{ t('afterSales.actions.refresh_upstream') }}</Button></div>
        <section v-if="selected.status === 'refunded'" class="space-y-4 rounded-xl border p-4"><div><h3 class="font-semibold">{{ t('afterSales.cashTitle') }}</h3><p class="mt-2 text-sm leading-6 text-muted-foreground">{{ t('afterSales.cashHint') }}</p><p class="mt-2 text-sm font-medium">{{ cashState(selected.cash_status || 'none') }} · {{ money(['frozen', 'paid'].includes(selected.cash_status) ? selected.cash_amount : selected.approved_amount, selected.currency) }}</p></div>
          <template v-if="canFreezeAfterSale(selected)"><label class="grid gap-2 text-sm">{{ t('afterSales.channel') }}<select v-model="channel" class="h-10 rounded-lg border bg-background px-3" :disabled="busy"><option value="wechat">{{ t('afterSales.wechat') }}</option><option value="alipay">{{ t('afterSales.alipay') }}</option></select></label><label class="grid gap-2 text-sm">{{ t('afterSales.recipient') }}<Input v-model="recipient" maxlength="200" :disabled="busy" /></label><Button :disabled="busy || !recipient.trim()" @click="action('freeze')">{{ t('afterSales.actions.freeze') }}</Button></template>
          <template v-if="selected.cash_status === 'frozen'"><p class="break-all text-sm">{{ selected.cash_recipient }}</p><label class="grid gap-2 text-sm">{{ t('afterSales.reference') }}<Input v-model="payoutReference" maxlength="200" :disabled="busy" /></label><label class="flex items-start gap-2 text-sm leading-6"><input v-model="confirmed" type="checkbox" class="mt-1" :disabled="busy" />{{ t('afterSales.paidCheck') }}</label><div class="flex flex-wrap gap-2"><Button :disabled="busy || !canSettleAfterSale(selected, payoutReference, confirmed)" @click="action('paid')">{{ t('afterSales.actions.paid') }}</Button><Button variant="outline" :disabled="busy" @click="action('cancel')">{{ t('afterSales.actions.cancel') }}</Button></div></template>
          <p v-if="selected.cash_status === 'paid'" class="break-all text-sm">{{ t('afterSales.reference') }}: {{ selected.payout_reference }}</p>
        </section>
      </template>
    </DialogContent></Dialog>
  </main>
</template>
