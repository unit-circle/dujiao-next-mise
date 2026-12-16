<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import MisePaymentPanel from './MisePaymentPanel.vue'
import { ArrowDownWideNarrow, ArrowUpWideNarrow, ChevronDown, Eye, EyeOff, Star, ClipboardList, Inbox, ListFilter, MessageSquareText, Package, RefreshCw, Search, Sparkles, TrendingUp, Wallet, X } from 'lucide-vue-next'
import { Button } from './ui/button'
import { smsPoolAPI, type SMSService, type ServiceCatalog, type PricingMode, type NumberCountry, type NumberQuote, type NumberOrder, type NumberPaymentMethod } from '../api/smsPool'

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
// History pagination must not unlock checkout or stop tracking a pending order.
const active = ref<NumberOrder | null>(null)
const filter = ref(''), search = ref('')
const serviceID = ref(671)
const services = ref<SMSService[]>([])
const mode = ref<PricingMode>('success')
const serviceQuery = ref('')
const serviceMenu = ref<HTMLDetailsElement>()
const checkout = ref<HTMLElement>()
const service = computed(() => services.value.find(s => s.id === serviceID.value))
const favorite = ref<number>()
const serviceChoices = computed(() => services.value
  .filter(s => normalized(s.name).includes(normalized(serviceQuery.value)))
  .sort((a,b) => Number(b.id === favorite.value) - Number(a.id === favorite.value)))
const sort = ref<'default'|'asc'|'desc'>('default')
const showEmpty = ref(false)
const collapsed = ref(false)
const pageSize = ref(10)
const onlyActive = ref(false)
const bulk = ref(false)
const checked = ref<string[]>([])
const hidden = ref(new Set<string>())
function toggleBulk() {
  checked.value = []
  bulk.value = !bulk.value
}
function hideChecked() {
  for (const row of visibleOrders.value) {
    if (!isPending(row) && checked.value.includes(row.id)) {
      hidden.value.add(row.id)
      if (selected.value?.id === row.id) expanded.value = false
    }
  }
  toggleBulk()
}
watch([filter, onlyActive, page, pageSize], () => { checked.value = [] })
const catalogBusy = ref(false)
const recommendation = ref<NumberCountry>()
// Lazy-load visible rates, without making hundreds of calls on service change.
const rates = ref<Record<number, number>>({})
const requestedRates = new Set<number>()
let rateObserver: IntersectionObserver | undefined
let rateTimer: ReturnType<typeof setTimeout> | undefined
const visibleRates = new Set<Element>()
function queueRates() {
  clearTimeout(rateTimer)
  rateTimer = setTimeout(async () => {
    const seq = request
    const ids = [...visibleRates].map(el => Number(el.getAttribute('data-country')))
      .filter(id => id > 0 && !requestedRates.has(id)).slice(0, 2)
    if (disposed || !ids.length || document.hidden) return
    await Promise.all(ids.map(async id => {
      requestedRates.add(id)
      try {
        const { data } = await smsPoolAPI.rate(serviceID.value, id)
        const rate = data.data.success_rate
        if (!disposed && seq === request && Number.isFinite(rate)) rates.value[id] = rate
      } catch { /* A missing rate is never presented as zero. */ }
    }))
    if (seq === request && !disposed) queueRates()
  }, 350)
}
const vRate = {
  mounted(el: HTMLElement) {
    if (typeof IntersectionObserver === 'undefined') return
    rateObserver ??= new IntersectionObserver(entries => {
      for (const entry of entries) {
        if (entry.isIntersecting) visibleRates.add(entry.target)
        else visibleRates.delete(entry.target)
      }
      queueRates()
    })
    rateObserver.observe(el)
  },
  unmounted(el: HTMLElement) {
    rateObserver?.unobserve(el)
    visibleRates.delete(el)
  },
}
let request = 0
let refreshedAt = 0
function flag(code: string) {
  // Windows emoji fonts render the two regional indicators as a second ISO label.
  if (/Windows/.test(navigator.userAgent)) return ''
  const iso = code.split('_')[0] || ''
  return /^[A-Z]{2}$/.test(iso) ? Array.from(iso, c => String.fromCodePoint(127397 + c.charCodeAt(0))).join('') : ''
}
async function updateCatalog(clear = true) {
  if (disposed) return
  const seq = ++request
  if (clear) {
    error.value = ''
    countries.value = []
    recommendation.value = undefined
    resetQuote()
    search.value = ''
    country.value = ''
  }
  catalogBusy.value = true
  catalogError.value = ''
  try {
    if (!services.value.length) {
      const list = await smsPoolAPI.services()
      if (disposed || seq !== request) return
      services.value = list.data.data
      if (!service.value) serviceID.value = services.value[0]?.id ?? 0
    }
    if (!service.value) throw new Error(t('smsPool.noMatches'))
    const { data } = await smsPoolAPI.catalog(serviceID.value, mode.value)
    if (disposed || seq !== request) return
    const result: ServiceCatalog = data.data
    rates.value = {}
    requestedRates.clear()
    countries.value = result.countries
    queueRates()
    recommendation.value = result.recommendation
  } catch (e: any) {
    if (disposed || seq !== request) return
    catalogError.value = e?.message || t('smsPool.failed')
    recommendation.value = undefined
    countries.value = []
  } finally {
    if (seq === request && !disposed) {
      catalogBusy.value = false
      refreshedAt = Date.now()
    }
  }
}
function setService(id: number) {
  if (busy.value) return
  if (serviceMenu.value) serviceMenu.value.open = false
  serviceQuery.value = ''
  if (id === serviceID.value) return
  serviceID.value = id
  void updateCatalog()
}
function toggleFavorite() {
  favorite.value = favorite.value === serviceID.value ? undefined : serviceID.value
  try { localStorage.setItem('sms-favorite-service', String(favorite.value || 0)) } catch { /* optional */ }
}
function refreshPreview() {
  if (document.hidden || disposed || loading.value || busy.value || catalogBusy.value || active.value || quote.value) return
  if (Date.now() - refreshedAt >= 60000 && !catalogError.value) void updateCatalog(false)
}
async function resizePage(event: Event) {
  const size = Number((event.target as HTMLSelectElement).value)
  const before = pageSize.value
  await run(async () => {
    pageSize.value = size
    try { await load(1) } catch (e) { pageSize.value = before; throw e }
  })
}

const expanded = ref(false)
const normalized = (text: string) => text.trim().toLowerCase()
const isPending = (row: NumberOrder) => !['received', 'refunded', 'cancelled'].includes(row.status)

const seconds = (date?: string) => date ? Math.max(0, Math.floor((Date.parse(date) - now.value) / 1000)) : 0
const quoteLeft = computed(() => seconds(quote.value?.expires_at))
const canBuy = computed(() => quote.value && quoteLeft.value > 0 && agreed.value && !busy.value && !loading.value && !active.value && (paymentMethod.value !== 'balance' || (balance.value !== null && Number(balance.value) >= Number(quote.value.price_cny))))
const regionNames = computed(() => new Intl.DisplayNames([locale.value], { type: 'region' }))
const countryName = (row: { name?: string; country_name?: string; code?: string; country_code?: string }) => {
  const code = row.code || row.country_code
  try { return code ? regionNames.value.of(code) || row.name || row.country_name : row.name || row.country_name } catch { return row.name || row.country_name }
}
const status = (row: NumberOrder) => t(`smsPool.status.${['creating', 'waiting', 'received', 'refunded', 'reconciling', 'manual_review', 'code_pending', 'pending_payment', 'cancelled', 'refund_pending'].includes(row.status) ? row.status : 'reconciling'}`)
const matches = computed(() => {
  const query = normalized(search.value)
  const list = countries.value.filter(row => (showEmpty.value || row.stock !== 0) &&
    normalized([countryName(row), row.name, row.code].join(' ')).includes(query))
  if (sort.value === 'default') return list
  return list.sort((a,b) => {
    if (!a.price_cny || !b.price_cny) return Number(!a.price_cny) - Number(!b.price_cny)
    return (sort.value === 'asc' ? 1 : -1) * (Number(a.price_cny) - Number(b.price_cny))
  })
})
const visibleOrders = computed(() => orders.value.filter(row =>
  (isPending(row) || (!onlyActive.value && !hidden.value.has(row.id))) && normalized([row.id, row.phone, row.service_name || t('smsPool.serviceName'), row.country_code, countryName(row), status(row)].join(' ')).includes(normalized(filter.value))))
const quoteReady = computed(() => quote.value && quoteLeft.value > 0)
function resetQuote() {
  agreed.value = false
  quote.value = null
}
async function choose(id: string) {
  if (busy.value || loading.value || active.value) return
  country.value = id
  await getQuote()
}
async function load(next = page.value) {
  const [list, wallet, first] = await Promise.all([
    smsPoolAPI.orders(next, pageSize.value), smsPoolAPI.wallet(), next === 1 ? null : smsPoolAPI.orders(1),
  ])
  if (disposed) return
  const newest: NumberOrder[] = (first ?? list).data.data.items
  const pending = newest.find(isPending) ?? null
  if (pending && pending.id !== active.value?.id) {
    resetQuote()
    selected.value = pending
    expanded.value = true
    cancelConfirm.value = false
  }
  active.value = pending
  if (page.value !== next) filter.value = ''
  page.value = next
  orders.value = list.data.data.items
  total.value = list.data.data.total
  balance.value = wallet.data.data.balance
  const current = selected.value
  if (current) selected.value = newest.find(row => row.id === current.id) ?? orders.value.find(row => row.id === current.id) ?? current
}
async function run(fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await fn() } catch (e: any) { if (!disposed) error.value = e?.message || t('smsPool.failed') }
  finally { if (!disposed) busy.value = false }
}
const resendDialog = ref<HTMLDialogElement>()
const resendSource = ref<NumberOrder>()
const resendQuote = ref<{ id: string; resend_of: string; price_cny: string; expires_at: string }>()
const resendNotice = ref('')
const resendLeft = computed(() => seconds(resendQuote.value?.expires_at))
const resendFunds = computed(() => resendQuote.value && (resendQuote.value.price_cny === '0.00' ||
  (balance.value !== null && Number(balance.value) >= Number(resendQuote.value.price_cny))))
async function requestResend(row: NumberOrder) {
  if (busy.value || active.value || row.status !== 'received' || row.resend_id) return
  resendSource.value = row
  resendQuote.value = undefined
  resendNotice.value = ''
  if (!resendDialog.value?.open) resendDialog.value?.showModal()
  await run(async () => {
    try {
      const { data } = await smsPoolAPI.quoteResend(row.id)
      if (disposed) return
      if (data.data.available === false) { resendNotice.value = t('smsPool.resendUnavailable'); return }
      if (data.data.resend_of !== row.id || !data.data.id || !/^\d+\.\d{2}$/.test(data.data.price_cny)) throw new Error()
      now.value = Date.now()
      resendQuote.value = data.data
    } catch { resendNotice.value = t('smsPool.resendLookupError') }
  })
}
async function submitResend() {
  const q = resendQuote.value
  now.value = Date.now()
  if (!q || busy.value || active.value || !resendFunds.value || !resendLeft.value || q.resend_of !== resendSource.value?.id) return
  await run(async () => {
    resendQuote.value = undefined
    try {
      const { data } = await smsPoolAPI.confirmResend(q.resend_of, q.id)
      if (disposed) return
      resendDialog.value?.close()
      resetQuote()
      filter.value = ''
      onlyActive.value = false
      await open(data.data)
    } catch (e: any) {
      resendNotice.value = e?.message || t('smsPool.resendUnconfirmed')
    } finally {
      if (!disposed) await load(1)
    }
  })
}
async function getQuote() {
  if (busy.value || loading.value || active.value) return
  const chosen = country.value
  const suggested = recommendation.value
  resetQuote()
  await run(async () => {
    const { data } = await smsPoolAPI.quote(serviceID.value, mode.value, Number(chosen))
    if (disposed || country.value !== chosen) return
    const result: NumberQuote = data.data
    if (result.service_id !== serviceID.value || result.pricing_mode !== mode.value ||
      (chosen && result.country_id !== Number(chosen))) throw new Error(t('smsPool.failed'))
    if (!chosen && suggested && result.country_id !== suggested.id) {
      await updateCatalog(false)
      throw new Error(t('smsPool.changed'))
    }
    now.value = Date.now()
    quote.value = result
    await nextTick()
    checkout.value?.scrollIntoView({ block: 'nearest' })
  })
}
async function buy() {
  now.value = Date.now()
  if (!canBuy.value || !quote.value) return
  const id = quote.value.id
  await run(async () => {
    try {
      const { data } = await smsPoolAPI.buy(id, paymentMethod.value)
      if (disposed) return
      selected.value = data.data; expanded.value = true; resetQuote(); page.value = 1; filter.value = ''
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
async function open(row: NumberOrder) { expanded.value = true; copied.value = ''; selected.value = row; cancelConfirm.value = false; await router.replace({ query: { ...route.query, number_id: row.id } }) }
async function changePage(delta: number) { if (busy.value || loading.value) return; await run(() => load(page.value + delta)) }
async function copy(value: string, name: string) { try { await navigator.clipboard.writeText(value); copied.value = name } catch { error.value = t('smsPool.copyFailed') } }
watch(quoteLeft, value => {
  if (!value && quote.value && !busy.value) {
    resetQuote()
    void updateCatalog(false)
  }
})
watch(busy, value => {
  if (!value && quote.value && !quoteReady.value) resetQuote()
})
function onResume() {
  now.value = Date.now()
  refreshPreview()
  if (!document.hidden) queueRates()
  if (!document.hidden && active.value && !loading.value && !busy.value) void refresh()
}

onMounted(async () => {
  try {
    await load()
    const id = route.query.number_id
    if (typeof id === 'string') { const { data } = await smsPoolAPI.order(id); if (!disposed) { selected.value = data.data; expanded.value = true } }
  } catch (e: any) { if (!disposed) error.value = e?.message || t('smsPool.failed') }
  if (disposed) return
  try { favorite.value = Number(localStorage.getItem('sms-favorite-service')) || undefined } catch { /* optional */ }
  loading.value = false
  void updateCatalog()
  document.addEventListener('visibilitychange', onResume)
  timer = setInterval(() => { now.value = Date.now() }, 1000)
  poll = setInterval(() => { refreshPreview(); if (!document.hidden && !busy.value && (active.value || (selected.value && !terminal(selected.value)))) void refresh() }, 10000)
})
onUnmounted(() => { rateObserver?.disconnect(); clearTimeout(rateTimer); disposed = true; document.removeEventListener('visibilitychange', onResume); clearInterval(timer); clearInterval(poll) })
</script>

<template>
  <section class="pool">
    <header class="pool-heading">
      <h1>{{ t('smsPool.title') }}</h1>
      <div class="credit"><Wallet :size="17" />{{ t('smsPool.balance') }} <strong>{{ balance === null ? '—' : '¥' + balance }}</strong><RouterLink to="/me/wallet">{{ t('smsPool.recharge') }}</RouterLink></div>
    </header>
    <p v-if="error" role="alert" class="warning">{{ error }}</p>
    <dialog ref="resendDialog" class="resend-dialog" aria-labelledby="resend-title" @cancel="busy && $event.preventDefault()">
      <template v-if="resendSource">
        <h2 id="resend-title">{{ t('smsPool.resend') }}</h2>
        <p>{{ resendSource.service_name || t('smsPool.serviceName') }} · <bdi>{{ resendSource.phone }}</bdi></p>
        <p v-if="resendNotice" role="alert">{{ resendNotice }}</p>
        <template v-else-if="resendQuote">
          <div class="resend-fee"><span>{{ t('smsPool.resendFee') }}</span><strong>{{ resendQuote.price_cny === '0.00' ? t('smsPool.free') : '¥' + resendQuote.price_cny }}</strong></div>
          <p>{{ t('smsPool.resendHint') }}</p>
          <p v-if="resendQuote.price_cny !== '0.00'">{{ t('smsPool.resendDebit') }} · {{ t('smsPool.balance') }} ¥{{ balance ?? '—' }}</p>
          <p v-if="!resendFunds" class="expired">{{ t('smsPool.resendInsufficient') }}</p>
          <p class="text-muted-foreground">{{ resendLeft ? t('smsPool.quoteTTL', { seconds: resendLeft }) : t('smsPool.quoteExpired') }}</p>
        </template>
        <p v-else role="status">{{ t('smsPool.working') }}</p>
        <div class="resend-actions">
          <button class="minor" :disabled="busy" @click="resendDialog?.close()">{{ t('smsPool.resendClose') }}</button>
          <button v-if="resendQuote && !resendLeft" class="inspect" :disabled="busy" @click="requestResend(resendSource)">{{ t('smsPool.getQuote') }}</button>
          <button v-else-if="resendQuote && resendFunds" class="inspect" :disabled="busy || !!active" @click="submitResend">
            {{ resendQuote.price_cny === '0.00' ? t('smsPool.resendFree') : t('smsPool.resendPay', { amount: resendQuote.price_cny }) }}
          </button>
          <RouterLink v-else-if="resendQuote" to="/me/wallet" class="inspect" @click="resendDialog?.close()">{{ t('smsPool.recharge') }}</RouterLink>
        </div>
      </template>
    </dialog>
    <div class="workspace">
      <section class="pane setup">
        <h2><ClipboardList :size="20" />{{ t('smsPool.choose') }}
          <button class="minor" :aria-expanded="!collapsed" @click="collapsed = !collapsed">
            {{ t('smsPool.configure') }} <ChevronDown :size="15" :class="{ 'rotate-180': !collapsed }" />
          </button>
        </h2>
        <div class="inner" v-show="!collapsed">
          <p class="muted">{{ t('smsPool.autoHint') }}</p>
          <div>
            <div class="label flex items-center justify-between">
              {{ t('smsPool.service') }}
              <button :aria-label="t('smsPool.favorite')" :aria-pressed="favorite === serviceID" :disabled="!service" @click="toggleFavorite">
                <Star :size="18" :fill="favorite === serviceID ? 'currentColor' : 'none'" />
              </button>
            </div>
            <details ref="serviceMenu" class="service-menu" @keydown.esc="serviceMenu && (serviceMenu.open = false)">
              <summary class="service picker">
                <MessageSquareText :size="16" />
                <span class="min-w-0 flex-1 truncate">{{ service?.name || t('smsPool.searchService') }}</span><ChevronDown :size="16" />
              </summary>
              <div class="chooser">
                <label class="search"><Search :size="16" /><input v-model="serviceQuery" :placeholder="t('smsPool.searchService')" :aria-label="t('smsPool.searchService')" /></label>
                <div class="service-choices">
                  <button v-for="s in serviceChoices" :key="s.id" :disabled="busy" class="choice" :aria-pressed="serviceID === s.id" @click="setService(s.id)">
                    {{ s.name }}<Star v-if="s.id === favorite" :size="14" />
                  </button>
                  <p v-if="!serviceChoices.length" class="muted">{{ t('smsPool.noMatches') }}</p>
                </div>
              </div>
            </details>
          </div>
          <label>
            <span class="label block">{{ t('smsPool.strategy') }}</span>
            <select v-model="mode" :disabled="busy || loading" class="service" @change="updateCatalog()">
              <option value="success">{{ t('smsPool.best') }}</option>
              <option value="cheapest">{{ t('smsPool.cheapest') }}</option>
            </select>
          </label>
          <div class="chooser">
            <strong>{{ t('smsPool.results') }}</strong>
            <label class="search"><Search :size="17" /><input v-model="search" :placeholder="t('smsPool.search')" :aria-label="t('smsPool.search')" /></label>
            <div class="actions">
              <button class="minor" @click="sort = sort === 'asc' ? 'desc' : 'asc'">
                <component :is="sort === 'asc' ? ArrowUpWideNarrow : ArrowDownWideNarrow" :size="15" />
                {{ t(sort === 'asc' ? 'smsPool.byHigh' : 'smsPool.byPrice') }}
              </button>
              <button class="minor" :aria-pressed="showEmpty" @click="showEmpty = !showEmpty">
                <component :is="showEmpty ? EyeOff : Eye" :size="15" />{{ t(showEmpty ? 'smsPool.hideEmpty' : 'smsPool.showEmpty') }}
              </button>
              <button class="minor" data-sms-refresh :aria-label="t('smsPool.getQuote')" :title="t('smsPool.getQuote')" :disabled="busy || loading || catalogBusy" @click="updateCatalog()">
                <RefreshCw :size="15" :class="{'animate-spin': catalogBusy}" />
              </button>
            </div>
          </div>
          <p v-if="catalogError" class="warning" role="alert">{{ catalogError }}</p>
          <p v-else-if="!countries.length && (catalogBusy || loading)" role="status" class="muted">{{ t('smsPool.working') }}</p>
          <template v-else>
            <p v-if="!recommendation && !catalogBusy" class="muted">{{ t('smsPool.autoUnavailable') }}</p>
            <div v-for="group in ['pick','list']" :key="group" :class="group === 'list' ? 'choices' : 'suggestion'">
              <article v-rate :data-country="group === 'list' && row.stock !== 0 ? row.id : undefined" v-for="row in (group === 'pick' ? (recommendation ? [recommendation] : []) : matches)" :key="row.id"
                class="offer" :class="{pick: group === 'pick'}">
                <div v-if="group === 'pick'" class="pick-title"><Sparkles :size="16" />{{ t('smsPool.autoSelect') }}</div>
                <div class="country-name"><span v-if="flag(row.code)" aria-hidden="true">{{ flag(row.code) }}</span><b class="iso">{{ row.code }}</b> {{ countryName(row) }}</div>
                <div class="stats">
                  <span v-if="row.success_rate != null || rates[row.id] != null"><TrendingUp :size="15" />{{ t(row.rate_measured === false ? 'smsPool.estimate' : 'smsPool.rate') }} {{ row.success_rate ?? rates[row.id] }}%</span>
                  <span v-if="row.stock != null"><Package :size="15" />{{ t('smsPool.stock') }} {{ row.stock.toLocaleString(locale) }}</span>
                </div>
                <strong v-if="row.price_cny">¥{{ row.price_cny }}</strong>
                <button class="submit-quote" :disabled="!!active || busy || loading || catalogBusy || !row.price_cny || row.stock === 0"
                  @click="choose(group === 'pick' ? '' : String(row.id))">
                  {{ t(row.stock === 0 ? 'smsPool.soldOut' : group === 'pick' ? 'smsPool.pickBuy' : 'smsPool.pickCountry') }}
                </button>
              </article>
              <p v-if="group === 'list' && !matches.length" class="muted">{{ t('smsPool.noMatches') }}</p>
            </div>
          </template>
          <p v-if="active" class="muted">{{ t('smsPool.activeHint') }}</p>
          <div v-if="quote && quoteReady && !active" ref="checkout" class="pick checkout">
            <div class="quote-main">
              <strong>{{ quote.service_name }} · {{ countryName(quote) }}</strong>
              <strong>¥{{ quote.price_cny }}</strong>
            </div>
            <p class="muted">{{ t('smsPool.quoteTTL',{seconds:quoteLeft}) }}</p>
            <fieldset>
              <legend class="label">{{ t('smsPool.paymentMethod') }}</legend>
              <div class="methods">
                <label v-for="method in methods" :key="method" :class="{ chosen: paymentMethod === method }">
                  <input v-model="paymentMethod" type="radio" name="sms-payment-method" :value="method" :disabled="busy" class="sr-only" />
                  {{ t('smsPool.methods.' + method) }}
                </label>
              </div>
            </fieldset>
            <p class="muted">{{ t('smsPool.quoteHint') }}</p>
            <label class="agree"><input v-model="agreed" type="checkbox" :disabled="busy || !quoteReady" />{{ t('smsPool.agree') }}</label>
            <button class="submit-quote" :disabled="!canBuy" @click="buy">{{ busy ? t('smsPool.working') : t(paymentMethod === 'balance' ? 'smsPool.buy' : 'smsPool.checkout') }}</button>
            <p v-if="paymentMethod === 'balance' && quote && balance !== null && Number(balance) < Number(quote.price_cny)" class="muted">{{ t('smsPool.insufficient') }}</p>
          </div>
        </div>
      </section>
      <section class="pane inbox" :class="{ urgent: active }">
        <h2><Inbox :size="20" />{{ t('smsPool.delivery') }}
          <button class="minor" :disabled="busy || loading" @click="refresh"><RefreshCw :size="15" />{{ t('smsPool.refresh') }}</button>
        </h2>
        <div v-if="active && (!expanded || selected?.id !== active.id)" class="toolbar">
          <button class="minor chosen" @click="open(active)">{{ t('smsPool.pending') }}</button>
        </div>
        <div class="toolbar">
          <div class="search"><ListFilter :size="18" /><input v-model="filter" :aria-label="t('smsPool.filter')" :placeholder="t('smsPool.filter')" />
            <button v-if="filter" :aria-label="t('smsPool.clear')" @click="filter = ''"><X :size="16" /></button>
          </div>
          <button class="minor" :aria-pressed="onlyActive" @click="onlyActive = !onlyActive">{{ t(onlyActive ? 'smsPool.all' : 'smsPool.activeOnly') }}</button>
          <button class="minor" :aria-pressed="bulk" @click="toggleBulk">{{ t(bulk ? 'smsPool.close' : 'smsPool.batch') }}</button>
          <span>{{ t('smsPool.count',{count:total}) }}</span>
        </div>
        <div v-if="bulk || hidden.size" class="toolbar batch">
          <template v-if="bulk">
            <button class="minor" @click="checked = visibleOrders.filter(row => !isPending(row)).map(row => row.id)">{{ t('smsPool.selectDone') }}</button>
            <button class="minor" :disabled="!checked.length" @click="hideChecked">{{ t('smsPool.hideDone', { n: checked.length }) }}</button>
          </template>
          <button v-if="hidden.size" class="minor" @click="hidden.clear()">{{ t('smsPool.restore', { n: hidden.size }) }}</button>
        </div>
        <div class="scroll">
          <table>
            <thead><tr><th>#</th><th v-for="key in ['number','pin','service','country','state','cost','action']" :key="key">{{ t('smsPool.' + key) }}</th></tr></thead>
            <tbody>
              <tr v-for="row in visibleOrders" :key="row.id" :class="{opened:expanded && selected?.id === row.id}">
                <td>{{ (page - 1) * pageSize + orders.indexOf(row) + 1 }}</td>
                <td>
                  <input v-if="bulk" v-model="checked" type="checkbox" :value="row.id" :disabled="isPending(row)"
                    :aria-label="t('smsPool.selectRow',{ n: orders.indexOf(row) + 1 })" class="mr-2" />
                  {{ row.phone || '—' }}
                </td>
                <td :data-caption="t('smsPool.pin')">{{ row.sms_code || '—' }}</td>
                <td><span v-if="row.resend_of" class="chip">{{ t('smsPool.resendTag') }}</span> {{ row.service_name || t('smsPool.serviceName') }}</td>
                <td :title="countryName(row)">{{ row.country_code || countryName(row) }}</td>
                <td><span class="chip" :class="{complete:row.status === 'received', pending:isPending(row)}">{{ status(row) }}</span></td>
                <td>¥{{ row.price_cny }}</td>
                <td><div class="resend-actions">
                  <button v-if="row.status === 'received' && !row.resend_id" class="inspect" :disabled="busy || !!active || loading" @click="requestResend(row)">{{ t('smsPool.resend') }}</button>
                  <button :class="row.status === 'received' && !row.resend_id ? 'minor' : 'inspect'" :disabled="busy" @click="expanded && selected?.id === row.id ? expanded = false : open(row)">
                  {{ t(expanded && selected?.id === row.id ? 'smsPool.close' : 'smsPool.view') }}
                </button></div></td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-if="!visibleOrders.length" class="blank">{{ t(loading ? 'smsPool.working' : (filter || onlyActive || hidden.size) ? 'smsPool.noMatches' : 'smsPool.emptyDelivery') }}</p>
        <div class="pager">
          <span>{{ t('smsPool.history') }}</span>
          <select class="minor" :aria-label="t('smsPool.pageSize')" :value="pageSize" :disabled="busy || loading" @change="resizePage">
            <option v-for="n in [10,25,50,100]" :key="n" :value="n">{{ n }}</option>
          </select>
          <button class="minor" :disabled="page <= 1 || busy" @click="changePage(-1)">{{ t('smsPool.previous') }}</button>
          <b>{{ page }}</b>
          <button class="minor" :disabled="page * pageSize >= total || busy" @click="changePage(1)">{{ t('smsPool.next') }}</button>
        </div>
        <div v-if="selected && expanded" class="details space-y-3">
          <div class="flex flex-wrap gap-2 text-sm"><span class="rounded-full bg-primary/10 px-3 py-1">{{ status(selected) }}</span><span class="px-1 py-1">{{ selected.service_name || t('smsPool.serviceName') }} · {{ countryName(selected) }} · ¥{{ selected.price_cny }}</span></div>
          <p class="break-all text-xs text-muted-foreground">{{ t('smsPool.order') }} {{ selected.id }}</p>
          <div v-if="selected.status === 'pending_payment'" class="space-y-3"><p class="text-sm text-muted-foreground">{{ t('smsPool.paymentHint') }}</p><MisePaymentPanel v-if="selected.commerce_order_no" :key="selected.id" :order-no="selected.commerce_order_no" :preferred-channel-type="selected.payment_method" @summary="paymentSummary" /></div>
          <p v-if="selected.status === 'cancelled'" class="text-sm">{{ t(selected.resend_of ? 'smsPool.resendUnavailable' : 'smsPool.cancelled') }}</p>
          <p v-if="selected.status === 'refund_pending'" class="text-sm">{{ t('smsPool.refundPending') }}</p>
          <RouterLink v-if="selected.commerce_order_no" :to="`/orders/${encodeURIComponent(selected.commerce_order_no)}`" class="text-sm text-primary underline">{{ t('smsPool.paymentRecord') }}</RouterLink>
          <div class="rounded-xl bg-muted/40 p-4"><p class="text-xs text-muted-foreground mb-2">{{ t('smsPool.phone') }}</p><div class="flex flex-wrap items-center justify-between gap-2"><strong class="text-2xl font-mono break-all">{{ selected.phone || '—' }}</strong><Button size="sm" variant="outline" :disabled="!selected.phone" @click="copy(selected.phone, 'phone')">{{ t(copied === 'phone' ? 'smsPool.copied' : 'smsPool.copy') }}</Button></div></div>
          <div class="rounded-xl border border-primary/30 p-4"><p class="text-xs text-muted-foreground mb-2">{{ t('smsPool.code') }}</p><div class="flex flex-wrap items-center justify-between gap-2"><strong class="text-2xl font-mono break-all">{{ selected.sms_code || '—' }}</strong><Button size="sm" variant="outline" :disabled="!selected.sms_code" @click="copy(selected.sms_code, 'code')">{{ t(copied === 'code' ? 'smsPool.copied' : 'smsPool.copy') }}</Button></div><p v-if="selected.full_sms" class="mt-3 text-sm break-words whitespace-pre-wrap">{{ selected.full_sms }}</p></div>
          <p v-if="selected.resend_of && selected.status === 'waiting'" role="status" class="text-sm text-muted-foreground">{{ t('smsPool.resendWaiting') }}</p>
          <p v-else-if="!terminal(selected) && selected.status !== 'pending_payment' && selected.status !== 'refund_pending'" class="text-sm text-muted-foreground">{{ selected.expires_at && seconds(selected.expires_at) > 0 ? t('smsPool.waiting', { seconds: seconds(selected.expires_at) }) : t('smsPool.confirming') }}</p>
          <p v-if="selected.cancel_requested && !terminal(selected) && selected.status !== 'pending_payment'" role="status" class="rounded-lg border border-amber-300 bg-amber-50 p-3 text-sm text-amber-900">{{ t('smsPool.cancelPending') }}</p>
          <p v-if="selected.status === 'refunded'" class="text-sm">{{ t('smsPool.refunded', { amount: selected.price_cny }) }}</p>
          <p v-if="selected.status === 'manual_review' || selected.status === 'code_pending'" class="text-sm">{{ t('smsPool.review') }}</p>
          <template v-if="!selected.resend_of && !terminal(selected) && selected.status !== 'code_pending' && selected.status !== 'refund_pending' && !selected.cancel_requested">
            <p class="text-xs text-muted-foreground">{{ t('smsPool.cancelAvailability') }}</p><Button v-if="!cancelConfirm" variant="outline" class="w-full" :disabled="busy" @click="cancelConfirm = true">{{ t(selected.status === 'pending_payment' ? 'smsPool.cancelPayment' : 'smsPool.cancel') }}</Button>
            <div v-else class="rounded-lg border p-3 text-sm space-y-3"><p>{{ t(selected.status === 'pending_payment' ? 'smsPool.cancelPaymentHint' : 'smsPool.cancelHint') }}</p><div class="flex flex-wrap gap-2"><Button :disabled="busy" @click="cancel">{{ t('smsPool.confirmCancel') }}</Button><Button variant="outline" :disabled="busy" @click="cancelConfirm = false">{{ t('smsPool.keep') }}</Button></div></div>
          </template>
        </div>
      </section>
    </div>
    <aside class="rounded-xl border bg-muted/30 p-5 text-sm leading-relaxed"><h2 class="font-semibold mb-3">{{ t('smsPool.rulesTitle') }}</h2><ul class="list-disc pl-5 space-y-2"><li>{{ t('smsPool.rules.failure') }}</li><li>{{ t('smsPool.rules.refund') }}</li><li>{{ t('smsPool.rules.delivered') }}</li><li>{{ t('smsPool.rules.temporary') }}</li></ul></aside>
  </section>
</template>

<style scoped>
.pool {
  --base:var(--ui-bg-page);
  --panel:var(--ui-bg-elevated);
  --field:var(--ui-bg-soft);
  --line:var(--ui-border);
  --ink:var(--ui-text-primary);
  --soft:var(--ui-text-secondary);
  --blue:var(--ui-accent);
  color:var(--ink);
  background:var(--base);
  padding:20px 0 28px;
  margin-bottom:20px;
  font-size:14px;
  line-height:1.55;

}
.pool-heading,.credit,.pane h2,.toolbar,.pager,.methods,.search,.service,.minor,.choice,.stats,.stats span,.quote-main,.pick-title,.agree {
  display:flex;align-items:center;gap:10px;
}
.pool-heading,.toolbar,.quote-main {justify-content:space-between}
.pool-heading{margin-bottom:24px;flex-wrap:wrap}
.pool-heading h1{font-size:24px;font-weight:700}
.credit,.muted,.toolbar,.pager,.agree{color:var(--soft);font-size:13px}
.credit a,.auto,.pick-title{color:var(--blue)}
.credit strong{color:var(--ink);font-size:15px}
.workspace{display:grid;grid-template-columns:minmax(345px,28%) minmax(0,1fr);align-items:start;gap:20px}
.pane{min-width:0;border-radius:16px;overflow:hidden;border:1px solid var(--line);background:var(--panel)}
.pane h2{font-weight:650;font-size:18px;border-bottom:1px solid var(--line);min-height:66px;padding:14px 22px}
.pane h2 button,.pager span{margin-left:auto}
.inner,.details{padding:20px 22px}
.inner{display:flex;flex-direction:column;gap:15px}
.label{margin-bottom:7px;font-weight:600}
.service,.search,.minor,.choice,.methods label,.submit-quote,.inspect{border-radius:9px;min-width:0}
.service,.search,.minor,.methods label{border:1px solid var(--line)}
.service,.search{width:100%;padding:10px 13px;min-height:43px}
.picker,.choice{justify-content:space-between;width:100%}
.search{background:var(--field);border-color:transparent;flex:1;color:var(--soft)}
.search input{background:none;color:var(--ink);outline:none;min-width:0;flex:1;width:100%}
.search:focus-within,.methods label:focus-within,.pool button:focus-visible{outline:2px solid var(--blue);outline-offset:1px}
.minor,.inspect{padding:7px 12px;font-weight:600;font-size:13px}
.minor{background:var(--panel);justify-content:center;color:var(--ink)}
.pool button:disabled{opacity:.48;cursor:not-allowed}
.pool button:enabled,.methods label{cursor:pointer}
.pool button:enabled:hover,.methods label:hover{background-color:var(--ui-bg-muted)}
.chooser,.checkout,.offer{display:grid;gap:10px;min-width:0}
.actions,.country-name{display:flex;gap:7px;align-items:center;flex-wrap:wrap}
.actions .minor{display:flex;gap:5px;align-items:center;padding:7px 9px;font-size:12px}
.actions .minor:last-child{margin-left:auto}
.choices,.service-choices{max-height:400px;overflow:auto;overscroll-behavior:contain;display:grid;gap:10px}
.service-choices{max-height:224px;gap:3px}
.choice{padding:8px 10px;font-size:14px;text-align:left}
.service-menu summary{list-style:none;cursor:pointer}
.service-menu summary::-webkit-details-marker{display:none}
.service-menu[open] .chooser{padding:10px;border:1px solid var(--line);border-radius:12px;margin-top:6px}
.service,.minor,option{background:var(--panel);color:var(--ink)}
.country-name{font-size:15px;overflow-wrap:anywhere}
.service-choices .choice{overflow-wrap:anywhere;white-space:normal}
.checkout strong{overflow-wrap:anywhere;min-width:0}
.country-name span{font-size:19px}
.iso{color:var(--blue);background:var(--ui-accent-soft);font-size:12px;letter-spacing:.04em;padding:2px 7px;border-radius:5px}
.stats:empty{display:none}
.offer .submit-quote:disabled{background:var(--ui-bg-muted);color:var(--soft);opacity:1}
.pool .offer .submit-quote:disabled{opacity:1}
.search input::placeholder{color:var(--ui-text-muted)}
:global(.dark) .pool select{color-scheme:dark}
.pool button:enabled:focus-visible, .pool select:focus-visible{outline:2px solid var(--blue);outline-offset:2px}
.offer,.checkout{padding:14px;border:1px solid var(--line);border-radius:12px}
.offer strong{font-size:17px;font-variant-numeric:tabular-nums}
.offer .submit-quote{width:100%;padding:9px}
.pick,.methods .chosen,.chosen,.minor[aria-pressed=true],.choice[aria-pressed=true]{background:var(--ui-accent-soft);border-color:var(--blue)}
.checkout{scroll-margin:85px;gap:14px}
.toolbar,.pager{flex-wrap:wrap}
.toolbar .search{min-width:140px}
.pane h2{justify-content:space-between}
.pane h2 .minor{display:flex;align-items:center;gap:4px}
.pick-title{font-size:13px;font-weight:700;letter-spacing:.02em}
.quote-main{font-size:16px;flex-wrap:wrap}
.quote-main strong:last-child{font-size:20px}
.stats{gap:14px;flex-wrap:wrap;color:var(--soft);font-size:12px}
.stats span{gap:5px}
.stats :deep(svg){color:var(--soft)}
.methods{gap:6px}
.methods label{padding:8px 4px;flex:1;text-align:center;font-size:13px}
.agree{align-items:flex-start}
.agree input{margin-top:4px;accent-color:var(--blue)}
.submit-quote,.inspect{background:var(--blue);color:var(--ui-text-on-accent);font-weight:600}
.submit-quote{padding:12px}
.pool .submit-quote:enabled:hover,.pool .inspect:enabled:hover{background:var(--ui-accent-hover)}
.toolbar{padding:20px 22px}
.resend-dialog{width:min(92vw,420px);margin:auto;border:1px solid var(--line);border-radius:16px;background:var(--ui-bg-page);color:var(--ink);padding:22px;font-size:14px;line-height:1.6}
.resend-dialog::backdrop{background:rgb(0 0 0 / 42%)}
.resend-dialog h2{font-size:19px;font-weight:700}
.resend-dialog p{margin-top:10px}
.resend-fee,.resend-actions{display:flex;align-items:center;justify-content:flex-end;gap:8px}
.resend-dialog .resend-actions{margin-top:20px;flex-wrap:wrap}
.resend-fee{margin-top:14px;padding:12px 14px;border-radius:10px;background:var(--field);justify-content:space-between}
.resend-fee strong{font-size:18px;color:var(--blue)}
.batch{justify-content:flex-start;padding-top:0}
.scroll{overflow-x:auto}
.scroll input{accent-color:var(--blue)}
table{border-collapse:collapse;width:100%;text-align:left;font-size:13px;white-space:nowrap;font-variant-numeric:tabular-nums}
td,th{padding:18px 12px;border-block:1px solid var(--line)}
td:first-child,th:first-child{padding-left:22px}
td:last-child,th:last-child{padding-right:22px}
th{padding-block:13px;font-weight:550;color:var(--soft)}
.opened{background:var(--field)}
.chip{border-radius:18px;display:inline-block;padding:3px 10px;font-size:12px;background:var(--ui-bg-muted);color:var(--ink)}
.complete{background:var(--ui-success-soft);color:var(--ui-success)}
.pending{background:var(--ui-warning-soft);color:var(--ui-warning)}
.pager{padding:18px 22px}
.pager span{margin:0 auto 0 0}
.pager select{border:1px solid var(--line)}
td:nth-child(4){white-space:normal;max-width:180px;overflow-wrap:anywhere}
.pager b{background:var(--blue);border-radius:6px;color:var(--ui-text-on-accent);padding:7px 12px}
.details{border-top:1px solid var(--line);color:var(--ui-text-primary);background:var(--ui-bg-page)}
.blank{text-align:center;padding:45px 20px;color:var(--soft);border-bottom:1px solid var(--line)}
.warning,.expired{color:var(--ui-warning)}
.warning{background:var(--ui-warning-soft);padding:12px;border-radius:9px;margin-bottom:12px}
.pool aside{margin-top:20px;border-color:var(--line);color:var(--soft);background:var(--panel)}
.pool aside h2{color:var(--ink)}
@media(max-width:1060px){
  .workspace{grid-template-columns:minmax(0,1fr);gap:16px}
  .urgent{order:-1}
  .pane h2,.toolbar,.inner,.details,.pager{padding:15px}
  .pager{gap:7px}
  .pager .minor{padding:6px}
  .credit{flex-wrap:wrap}
  .pool-heading{margin-bottom:16px}
  .pane h2{font-size:16px;min-height:56px}
  .pane h2>svg{display:none}
}
@media(max-width:720px){
  table,tbody{display:block;width:100%}
  thead{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}
  tr{display:grid;grid-template-columns:minmax(0,1fr) auto auto;gap:10px;align-items:center;padding:16px;border-top:1px solid var(--line)}
  td,td:last-child{padding:0;border:none;white-space:normal;overflow-wrap:anywhere}
  td:first-child{display:none}
  td:nth-child(4){grid-column:1/3;grid-row:3;font-weight:600}
  td:nth-child(5){grid-column:3;grid-row:3}
  td:nth-child(2){font-weight:650;grid-column:1/3}
  td:nth-child(3){grid-row:2;grid-column:1/3}
  td:nth-child(3)::before{content:attr(data-caption);color:var(--soft);margin-right:8px}
  td:nth-child(5){text-align:right}
  td:nth-child(6){grid-column:1/3;grid-row:4}
  td:nth-child(7){grid-row:2;grid-column:3;text-align:right}
  td:last-child{grid-column:3;grid-row:4;text-align:right}
  tr:has(.resend-actions button + button) td:last-child{grid-column:1/-1;grid-row:5}
  td .resend-actions{flex-wrap:wrap}
  .pager{border-top:1px solid var(--line);flex-wrap:wrap}
  .pool-heading h1{font-size:22px}
}
</style>
