<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import MisePaymentPanel from './MisePaymentPanel.vue'
import { Button } from './ui/button'
import { smsPoolAPI, type NumberCountry, type NumberQuote, type NumberOrder, type NumberPaymentMethod } from '../api/smsPool'

const { t, locale } = useI18n()
const route = useRoute(), router = useRouter()
const countries = ref<NumberCountry[]>([]), country = ref('')
const quote = ref<NumberQuote | null>(null), orders = ref<NumberOrder[]>([]), selected = ref<NumberOrder | null>(null)
const balance = ref<string | null>(null), busy = ref(false), loading = ref(true), error = ref(''), catalogError = ref(''), copied = ref('')
const paymentMethod = ref<NumberPaymentMethod>('balance')
const methods: NumberPaymentMethod[] = ['balance', 'alipay', 'wechat']
const agreed = ref(false), cancelConfirm = ref(false), page = ref(1), total = ref(0), now = ref(Date.now())
let disposed = false, timer: ReturnType<typeof setInterval> | undefined, poll: ReturnType<typeof setInterval> | undefined
const terminal = (order: NumberOrder) => ['received', 'refunded', 'manual_review', 'cancelled'].includes(order.status)
const active = computed(() => orders.value.find(order => !['received', 'refunded', 'cancelled'].includes(order.status)))
const seconds = (date?: string) => date ? Math.max(0, Math.floor((Date.parse(date) - now.value) / 1000)) : 0
const quoteLeft = computed(() => seconds(quote.value?.expires_at))
const canBuy = computed(() => quote.value && quoteLeft.value > 0 && agreed.value && !busy.value && !loading.value && !active.value && (paymentMethod.value !== 'balance' || (balance.value !== null && Number(balance.value) >= Number(quote.value.price_cny))))
const countryName = (row: { name?: string; country_name?: string; code?: string; country_code?: string }) => {
  const code = row.code || row.country_code
  try { return code ? new Intl.DisplayNames([locale.value], { type: 'region' }).of(code) || row.name || row.country_name : row.name || row.country_name } catch { return row.name || row.country_name }
}
const status = (row: NumberOrder) => t(`smsPool.status.${['creating', 'waiting', 'received', 'refunded', 'reconciling', 'manual_review', 'code_pending', 'pending_payment', 'cancelled', 'refund_pending'].includes(row.status) ? row.status : 'reconciling'}`)
async function load() {
  const [list, wallet] = await Promise.all([smsPoolAPI.orders(page.value), smsPoolAPI.wallet()])
  if (disposed) return
  orders.value = list.data.data.items; total.value = list.data.data.total; balance.value = wallet.data.data.balance
  if (selected.value) selected.value = orders.value.find(row => row.id === selected.value?.id) || selected.value
  else selected.value = active.value || null
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await fn() } catch (e: any) { if (!disposed) error.value = e?.message || t('smsPool.failed') }
  finally { if (!disposed) busy.value = false }
}
async function getQuote() {
  const chosen = country.value
  quote.value = null; agreed.value = false
  await run(async () => {
    try { const { data } = await smsPoolAPI.quote(Number(chosen)); if (!disposed && country.value === chosen) quote.value = data.data }
    catch (e: any) { if (!chosen && e?.statusCode === 404) throw new Error(t('smsPool.autoUnavailable')); throw e }
  })
}
async function buy() {
  if (!canBuy.value || !quote.value) return
  const id = quote.value.id
  await run(async () => {
    try {
      const { data } = await smsPoolAPI.buy(id, paymentMethod.value)
      if (disposed) return
      selected.value = data.data; quote.value = null; agreed.value = false; page.value = 1
      await router.replace({ query: { ...route.query, number_id: data.data.id } })
    } finally { if (!disposed) await load() }
  })
}
async function refresh() {
  await run(async () => {
    const target = selected.value && !terminal(selected.value) ? selected.value : active.value
    if (target && !terminal(target)) { const { data } = await smsPoolAPI.refresh(target.id); if (!disposed && selected.value?.id === target.id) selected.value = data.data }
    await load()
  })
}
async function cancel() {
  const row = selected.value
  if (!row || !cancelConfirm.value) return
  await run(async () => {
    const { data } = await smsPoolAPI.cancel(row.id); if (disposed) return
    selected.value = data.data; cancelConfirm.value = false; await load()
  })
}
function paymentSummary(summary: { paid: boolean }) {
  if (summary.paid && selected.value?.status === 'pending_payment' && !busy.value) void refresh()
}
async function open(row: NumberOrder) { selected.value = row; cancelConfirm.value = false; await router.replace({ query: { ...route.query, number_id: row.id } }) }
async function changePage(delta: number) { if (busy.value) return; page.value += delta; await run(load) }
async function copy(value: string, name: string) { try { await navigator.clipboard.writeText(value); copied.value = name } catch { error.value = t('smsPool.copyFailed') } }
watch(country, () => { quote.value = null; agreed.value = false })
onMounted(async () => {
  try {
    await load()
    const id = route.query.number_id
    if (typeof id === 'string') { const { data } = await smsPoolAPI.order(id); if (!disposed) selected.value = data.data }
  } catch (e: any) { if (!disposed) error.value = e?.message || t('smsPool.failed') }
  try { const { data } = await smsPoolAPI.countries(); if (!disposed) countries.value = data.data }
  catch (e: any) { if (!disposed) catalogError.value = e?.message || t('smsPool.failed') }
  if (disposed) return
  loading.value = false
  if (!active.value && !error.value && !catalogError.value) await getQuote()
  timer = setInterval(() => { now.value = Date.now() }, 1000)
  poll = setInterval(() => { if (!document.hidden && !busy.value && (active.value || (selected.value && !terminal(selected.value)))) void refresh() }, 10000)
})
onUnmounted(() => { disposed = true; clearInterval(timer); clearInterval(poll) })
</script>

<template>
  <section class="pool space-y-6 mb-8">
    <header class="flex flex-wrap items-start justify-between gap-4">
      <div><p class="text-sm text-primary font-medium">{{ t('smsPool.eyebrow') }}</p><h1 class="text-3xl font-bold mt-2">{{ t('smsPool.title') }}</h1><p class="text-muted-foreground mt-2">{{ t('smsPool.subtitle') }}</p></div>
      <div class="rounded-xl border bg-card px-5 py-3"><p class="text-xs text-muted-foreground">{{ t('smsPool.balance') }}</p><strong class="block text-2xl my-1">{{ balance === null ? '—' : `¥${balance}` }}</strong><RouterLink to="/me/wallet" class="text-sm text-primary underline">{{ t('smsPool.recharge') }}</RouterLink></div>
    </header>
    <p v-if="error" role="alert" class="rounded-lg border border-destructive/40 p-3 text-destructive text-sm">{{ error }}</p>
    <div class="grid gap-5 lg:grid-cols-2">
      <section class="rounded-2xl border bg-card p-5 sm:p-6 space-y-4" :class="selected ? 'order-2 lg:order-1' : ''">
        <h2 class="text-lg font-semibold">{{ t('smsPool.choose') }}</h2>
        <p v-if="catalogError" role="status" class="text-sm text-muted-foreground">{{ catalogError }}</p>
        <label class="grid gap-2 text-sm">{{ t('smsPool.country') }}<select v-model="country" :disabled="busy || loading || !!active" class="w-full rounded-lg border bg-background px-3 py-3"><option value="">{{ t('smsPool.autoSelect') }}</option><option v-for="row in countries" :key="row.id" :value="String(row.id)">{{ countryName(row) }} ({{ row.code }})</option></select></label>
        <Button variant="outline" :disabled="busy || loading || !!active" @click="getQuote">{{ t('smsPool.getQuote') }}</Button>
        <p class="text-xs text-muted-foreground">{{ t('smsPool.autoHint') }}</p>
        <div v-if="quote" class="rounded-xl bg-primary/5 border p-4 space-y-2"><p class="text-sm font-medium">{{ countryName(quote) }} · {{ quote.country_code }}</p><div class="flex justify-between items-center gap-3"><span>{{ t('smsPool.finalPrice') }}</span><strong class="text-3xl">¥{{ quote.price_cny }}</strong></div><p class="text-sm text-muted-foreground">{{ quoteLeft > 0 ? t('smsPool.quoteTTL', { seconds: quoteLeft }) : t('smsPool.quoteExpired') }}</p></div>
        <p class="text-xs leading-relaxed text-muted-foreground">{{ t('smsPool.quoteHint') }}</p>
        <fieldset class="space-y-2"><legend class="text-sm font-medium">{{ t('smsPool.paymentMethod') }}</legend><div class="grid grid-cols-3 gap-2"><label v-for="method in methods" :key="method" class="rounded-lg border p-3 text-center cursor-pointer text-sm" :class="paymentMethod === method ? 'border-primary bg-primary/5' : ''"><input v-model="paymentMethod" type="radio" name="sms-payment-method" :value="method" :disabled="busy || !!active" class="sr-only" /><span>{{ t(`smsPool.methods.${method}`) }}</span></label></div></fieldset>
        <label class="flex items-start gap-2 text-sm leading-relaxed"><input v-model="agreed" type="checkbox" class="mt-1" :disabled="busy || !quote" />{{ t('smsPool.agree') }}</label>
        <Button class="w-full" :disabled="!canBuy" @click="buy">{{ busy ? t('smsPool.working') : t(paymentMethod === 'balance' ? 'smsPool.buy' : 'smsPool.checkout') }}</Button>
        <p v-if="active" class="text-sm text-muted-foreground">{{ t('smsPool.activeHint') }}</p>
        <p v-else-if="paymentMethod === 'balance' && quote && balance !== null && Number(balance) < Number(quote.price_cny)" class="text-sm text-destructive">{{ t('smsPool.insufficient') }}</p>
      </section>
      <section class="rounded-2xl border bg-card p-5 sm:p-6 space-y-4" aria-live="polite" :class="selected ? 'order-1 lg:order-2' : ''">
        <div class="flex justify-between items-center gap-3"><h2 class="text-lg font-semibold">{{ t('smsPool.delivery') }}</h2><Button size="sm" variant="outline" :disabled="busy || loading" @click="refresh">{{ t('smsPool.refresh') }}</Button></div>
        <template v-if="selected">
          <div class="flex flex-wrap gap-2 text-sm"><span class="rounded-full bg-primary/10 px-3 py-1">{{ status(selected) }}</span><span class="px-1 py-1">{{ countryName(selected) }} · ¥{{ selected.price_cny }}</span></div>
          <p class="break-all text-xs text-muted-foreground">{{ t('smsPool.order') }} {{ selected.id }}</p>
          <div v-if="selected.status === 'pending_payment'" class="space-y-3"><p class="text-sm text-muted-foreground">{{ t('smsPool.paymentHint') }}</p><MisePaymentPanel v-if="selected.commerce_order_no" :key="selected.id" :order-no="selected.commerce_order_no" :preferred-channel-type="selected.payment_method" @summary="paymentSummary" /></div>
          <p v-if="selected.status === 'cancelled'" class="text-sm">{{ t('smsPool.cancelled') }}</p>
          <p v-if="selected.status === 'refund_pending'" class="text-sm">{{ t('smsPool.refundPending') }}</p>
          <RouterLink v-if="selected.commerce_order_no" :to="`/orders/${encodeURIComponent(selected.commerce_order_no)}`" class="text-sm text-primary underline">{{ t('smsPool.paymentRecord') }}</RouterLink>
          <div class="rounded-xl bg-muted/40 p-4"><p class="text-xs text-muted-foreground mb-2">{{ t('smsPool.phone') }}</p><div class="flex flex-wrap items-center justify-between gap-2"><strong class="text-2xl font-mono break-all">{{ selected.phone || '—' }}</strong><Button size="sm" variant="outline" :disabled="!selected.phone" @click="copy(selected.phone, 'phone')">{{ t(copied === 'phone' ? 'smsPool.copied' : 'smsPool.copy') }}</Button></div></div>
          <div class="rounded-xl border border-primary/30 p-4"><p class="text-xs text-muted-foreground mb-2">{{ t('smsPool.code') }}</p><div class="flex flex-wrap items-center justify-between gap-2"><strong class="text-2xl font-mono break-all">{{ selected.sms_code || '—' }}</strong><Button size="sm" variant="outline" :disabled="!selected.sms_code" @click="copy(selected.sms_code, 'code')">{{ t(copied === 'code' ? 'smsPool.copied' : 'smsPool.copy') }}</Button></div><p v-if="selected.full_sms" class="mt-3 text-sm break-words whitespace-pre-wrap">{{ selected.full_sms }}</p></div>
          <p v-if="!terminal(selected) && selected.status !== 'pending_payment' && selected.status !== 'refund_pending'" class="text-sm text-muted-foreground">{{ selected.expires_at && seconds(selected.expires_at) > 0 ? t('smsPool.waiting', { seconds: seconds(selected.expires_at) }) : t('smsPool.confirming') }}</p>
          <p v-if="selected.cancel_requested && !terminal(selected) && selected.status !== 'pending_payment'" role="status" class="rounded-lg border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">{{ t('smsPool.cancelPending') }}</p>
          <p v-if="selected.status === 'refunded'" class="text-sm">{{ t('smsPool.refunded', { amount: selected.price_cny }) }}</p>
          <p v-if="selected.status === 'manual_review' || selected.status === 'code_pending'" class="text-sm">{{ t('smsPool.review') }}</p>
          <template v-if="!terminal(selected) && selected.status !== 'code_pending' && selected.status !== 'refund_pending' && !selected.cancel_requested">
            <p class="text-xs text-muted-foreground">{{ t('smsPool.cancelAvailability') }}</p><Button v-if="!cancelConfirm" variant="outline" class="w-full" :disabled="busy" @click="cancelConfirm = true">{{ t(selected.status === 'pending_payment' ? 'smsPool.cancelPayment' : 'smsPool.cancel') }}</Button>
            <div v-else class="rounded-lg border p-3 text-sm space-y-3"><p>{{ t(selected.status === 'pending_payment' ? 'smsPool.cancelPaymentHint' : 'smsPool.cancelHint') }}</p><div class="flex flex-wrap gap-2"><Button :disabled="busy" @click="cancel">{{ t('smsPool.confirmCancel') }}</Button><Button variant="outline" :disabled="busy" @click="cancelConfirm = false">{{ t('smsPool.keep') }}</Button></div></div>
          </template>
        </template>
        <p v-else class="py-14 text-center text-muted-foreground">{{ t('smsPool.emptyDelivery') }}</p>
      </section>
    </div>
    <aside class="rounded-xl border bg-muted/30 p-5 text-sm leading-relaxed"><h2 class="font-semibold mb-3">{{ t('smsPool.rulesTitle') }}</h2><ul class="list-disc pl-5 space-y-2"><li>{{ t('smsPool.rules.failure') }}</li><li>{{ t('smsPool.rules.refund') }}</li><li>{{ t('smsPool.rules.delivered') }}</li><li>{{ t('smsPool.rules.temporary') }}</li></ul></aside>
    <section class="rounded-2xl border bg-card p-5 space-y-3"><h2 class="text-lg font-semibold">{{ t('smsPool.history') }}</h2><p v-if="!orders.length" class="text-sm text-muted-foreground">{{ t('smsPool.empty') }}</p><button v-for="row in orders" :key="row.id" class="w-full flex flex-wrap gap-3 justify-between text-left border-t py-3 hover:text-primary" @click="open(row)"><span><strong class="block font-medium">{{ row.phone || countryName(row) }}</strong><span class="text-xs text-muted-foreground">{{ new Date(row.created_at).toLocaleString() }}</span></span><span class="text-sm">{{ status(row) }} · ¥{{ row.price_cny }}</span></button><div v-if="total > 20" class="flex gap-3 items-center"><Button variant="outline" :disabled="page <= 1 || busy" @click="changePage(-1)">{{ t('smsPool.previous') }}</Button><span>{{ page }}</span><Button variant="outline" :disabled="page * 20 >= total || busy" @click="changePage(1)">{{ t('smsPool.next') }}</Button></div></section>
  </section>
</template>
