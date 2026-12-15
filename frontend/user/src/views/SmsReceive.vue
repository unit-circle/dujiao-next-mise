<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft, ArrowRight, Check, Clock3, Copy, Gift, History, LoaderCircle, MessageSquareText, Phone, RefreshCw, ShieldCheck, Ticket } from 'lucide-vue-next'
import SmsPoolDelivery from '../components/SmsPoolDelivery.vue'
import { Button } from '../components/ui/button'
import { Input } from '../components/ui/input'
import { smsReceiveAPI, type SmsAccount, type SmsLease, type SmsProduct } from '../api/smsReceive'
import { smsCanAct, smsChargeKey, smsNeedsRefresh, smsOrderId, smsRemainingSeconds, smsStatusKey } from '../utils/smsReceive'
import { useUserAuthStore } from '../stores/userAuth'

const { t, locale } = useI18n()
const route = useRoute()
const auth = useUserAuthStore()
const account = ref<SmsAccount | null>(null)
const products = ref<SmsProduct[]>([])
const loading = ref(true)
const busy = ref('')
const error = ref('')
const notice = ref('')
const code = ref('')
const orderCodes = ref<string[]>([])
const copied = ref('')
const now = ref(Date.now())
const actionKeys = new Map<string, string>()
let createBaseline: Set<string> | null = null
let disposed = false
const polling = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let clock: ReturnType<typeof setInterval> | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
const leases = computed(() => account.value?.leases || [])
const active = computed(() => leases.value.filter(smsNeedsRefresh))
const history = computed(() => leases.value.filter(lease => !smsNeedsRefresh(lease)))
const actionBlocked = computed(() => Boolean(busy.value) || loading.value || polling.value)
const canCreate = computed(() => account.value?.enabled === true && account.value.available_uses > 0 && active.value.length === 0 && !actionBlocked.value)
const keyFor = (action: string) => {
  if (!actionKeys.has(action)) actionKeys.set(action, crypto.randomUUID())
  return actionKeys.get(action)!
}
const productTitle = (value: SmsProduct['title']) => typeof value === 'string' ? value : value?.[locale.value] || value?.['zh-CN'] || value?.['en-US'] || ''
const message = (e: any) => e?.message || t('smsReceive.failed')

async function load() {
  const token = localStorage.getItem('user_token')
  const { data } = await smsReceiveAPI.me()
  if (!disposed && token === localStorage.getItem('user_token')) {
    account.value = { ...data.data, leases: Array.isArray(data.data?.leases) ? data.data.leases : [] }
    if (createBaseline && account.value?.leases.some(lease => !createBaseline!.has(lease.id))) {
      actionKeys.delete('create'); createBaseline = null
    }
  }
}

async function refresh() {
  if (actionBlocked.value) return
  loading.value = true; error.value = ''
  try { await load() } catch (e) { error.value = message(e) } finally { loading.value = false }
}

async function mutate(action: string, task: () => Promise<any>) {
  if (actionBlocked.value) return
  busy.value = action; error.value = ''; notice.value = ''
  try {
    const result = await task()
    actionKeys.delete(action)
    if (action === 'redeem') { code.value = ''; notice.value = t('smsReceive.redeemed') }
    await load()
    return result
  } catch (e) { error.value = message(e); try { await load() } catch { /* Keep the last confirmed state. */ } }
  finally { busy.value = '' }
}

function createLease() {
  if (!canCreate.value) return
  if (!actionKeys.has('create')) createBaseline = new Set(leases.value.map(lease => lease.id))
  void mutate('create', () => smsReceiveAPI.create(keyFor('create')))
}

function act(lease: SmsLease, action: 'change' | 'release') {
  if (!smsCanAct(lease, action, actionBlocked.value)) return
  const key = `${lease.id}:${action}:${lease.phone}:${lease.expires_at || ''}`
  void mutate(key, () => smsReceiveAPI[action](lease.id, keyFor(key)))
}

async function redeem(value = code.value) {
  if (!value.trim()) return
  await mutate('redeem', () => smsReceiveAPI.redeem(value.trim()))
}

async function claimOrder() {
  const id = smsOrderId(route.query.order_id)
  if (!id) return
  busy.value = 'claim'
  const token = localStorage.getItem('user_token')
  try {
    const { data } = await smsReceiveAPI.claim(id)
    if (disposed || token !== localStorage.getItem('user_token')) return
    if (data.data?.handled) {
      orderCodes.value = Array.isArray(data.data.codes) ? data.data.codes.filter((v: unknown) => typeof v === 'string') : []
      notice.value = t(orderCodes.value.length ? 'smsReceive.orderCardsReady' : 'smsReceive.orderCredited')
      await load()
    }
  } catch (e) { error.value = message(e) }
  finally { busy.value = '' }
}

async function poll() {
  if (disposed) return
  if (!document.hidden && !actionBlocked.value && active.value.length) {
    polling.value = true
    try {
      for (const lease of active.value) {
        if (disposed || document.hidden) break
        const token = localStorage.getItem('user_token')
        const { data } = await smsReceiveAPI.refresh(lease.id)
        if (disposed || token !== localStorage.getItem('user_token')) return
        const fresh = data.data?.lease || data.data
        if (fresh && fresh.id === lease.id && account.value) account.value.leases = account.value.leases.map(item => item.id === fresh.id ? fresh : item)
      }
      await load()
    } catch (e) { if (!disposed) error.value = message(e) }
    finally { polling.value = false }
  }
  if (!disposed) timer = setTimeout(poll, 5000)
}

function visibilityChanged() {
  if (!document.hidden) { clearTimeout(timer); if (!polling.value) void poll() }
}

async function copy(value: string, id: string) {
  if (!value) return
  try { await navigator.clipboard.writeText(value); copied.value = id; clearTimeout(copyTimer); copyTimer = setTimeout(() => { copied.value = '' }, 2000) }
  catch { error.value = t('smsReceive.copyFailed') }
}

function remaining(lease: SmsLease) {
  const seconds = smsRemainingSeconds(lease.expires_at, now.value)
  if (seconds === null) return t('smsReceive.expiryUnknown')
  if (!seconds) return t('smsReceive.expiryChecking')
  return t('smsReceive.remaining', { minutes: Math.floor(seconds / 60), seconds: String(seconds % 60).padStart(2, '0') })
}
function date(value?: string) {
  const stamp = value ? new Date(value) : null
  return stamp && Number.isFinite(stamp.getTime()) ? stamp.toLocaleString(locale.value) : '—'
}

watch(() => auth.token, () => {
  account.value = null; orderCodes.value = []; code.value = ''; notice.value = ''; error.value = ''
  actionKeys.clear(); createBaseline = null
  clearTimeout(timer)
  if (auth.token && !disposed) {
    void load().catch(e => { error.value = message(e) })
    timer = setTimeout(poll, 5000)
  }
})

onMounted(async () => {
  document.addEventListener('visibilitychange', visibilityChanged)
  clock = setInterval(() => { now.value = Date.now() }, 1000)
  try {
    await load()
    try { const { data } = await smsReceiveAPI.products(); products.value = (data.data?.items || []).filter((item: SmsProduct) => item.enabled) } catch { /* Account functions remain available when the catalogue is unavailable. */ }
    await claimOrder()
  } catch (e) { error.value = message(e) }
  finally { loading.value = false; if (!disposed) timer = setTimeout(poll, 5000) }
})
onUnmounted(() => { disposed = true; clearTimeout(timer); clearInterval(clock); clearTimeout(copyTimer); document.removeEventListener('visibilitychange', visibilityChanged); code.value = ''; orderCodes.value = [] })
</script>

<template>
  <main class="sms-page">
    <div class="sms-container">
      <RouterLink to="/me" class="sms-back"><ArrowLeft :size="16" />{{ t('smsReceive.back') }}</RouterLink>
      <SmsPoolDelivery :key="auth.token" />
      <details :open="Boolean(route.query.order_id) || undefined" class="rounded-xl border p-4 mb-6"><summary class="cursor-pointer font-medium mb-4">{{ t('smsPool.legacy') }}</summary>
      <header class="sms-heading"><div><span class="sms-eyebrow"><MessageSquareText :size="16" />{{ t('smsReceive.eyebrow') }}</span><h1>{{ t('smsReceive.title') }}</h1><p>{{ t('smsReceive.subtitle') }}</p></div><Button variant="outline" :disabled="loading || Boolean(busy) || polling" @click="refresh"><RefreshCw :size="16" :class="{ 'animate-spin': loading }" />{{ t('smsReceive.refresh') }}</Button></header>
      <p v-if="error" role="alert" class="sms-error">{{ error }}</p><p v-if="notice" role="status" class="sms-notice">{{ notice }}</p>
      <div v-if="loading && !account" class="sms-card sms-loading"><LoaderCircle class="animate-spin" />{{ t('smsReceive.loading') }}</div>
      <template v-if="account">
        <div v-if="!account.enabled" class="sms-notice">{{ t('smsReceive.disabled') }}</div>
        <section class="sms-summary"><div class="sms-summary-main"><span>{{ t('smsReceive.available') }}</span><strong>{{ account.available_uses }}<small>{{ t('smsReceive.usesUnit') }}</small></strong><p>{{ t('smsReceive.quotaRule') }}</p></div><dl><div><dt>{{ t('smsReceive.reserved') }}</dt><dd>{{ account.reserved_uses }}</dd></div><div><dt>{{ t('smsReceive.charged') }}</dt><dd>{{ account.charged_uses }}</dd></div></dl></section>
        <section v-if="orderCodes.length" class="sms-card"><h2><Ticket :size="20" />{{ t('smsReceive.orderCardsTitle') }}</h2><div v-for="(value, index) in orderCodes" :key="index" class="sms-redeemed-card"><code>{{ value }}</code><Button variant="outline" size="sm" @click="copy(value, `card-${index}`)">{{ copied === `card-${index}` ? t('smsReceive.copied') : t('smsReceive.copy') }}</Button><Button size="sm" :disabled="actionBlocked" @click="redeem(value)">{{ t('smsReceive.redeem') }}</Button></div><p class="sms-muted">{{ t('smsReceive.cardSave') }}</p></section>
        <div class="sms-workspace">
          <section class="sms-card sms-start"><h2><Phone :size="20" />{{ t('smsReceive.startTitle') }}</h2><p class="sms-muted">{{ t('smsReceive.startDescription') }}</p><ol class="sms-steps"><li><span>1</span>{{ t('smsReceive.step1') }}</li><li><span>2</span>{{ t('smsReceive.step2') }}</li><li><span>3</span>{{ t('smsReceive.step3') }}</li></ol><Button class="sms-start-button" :disabled="!canCreate" @click="createLease"><LoaderCircle v-if="busy === 'create'" :size="18" class="animate-spin" /><Phone v-else :size="18" />{{ busy === 'create' ? t('smsReceive.getting') : t('smsReceive.getNumber') }}</Button><p v-if="active.length" class="sms-muted">{{ t('smsReceive.activeHint') }}</p></section>
          <section class="sms-card"><h2><Gift :size="20" />{{ t('smsReceive.redeemTitle') }}</h2><p class="sms-muted">{{ t('smsReceive.redeemDescription') }}</p><form class="sms-redeem" autocomplete="off" @submit.prevent="redeem()"><label for="sms-code">{{ t('smsReceive.cardLabel') }}</label><Input id="sms-code" v-model="code" maxlength="160" autocomplete="off" spellcheck="false" :placeholder="t('smsReceive.cardPlaceholder')" :disabled="actionBlocked" /><Button type="submit" :disabled="!code.trim() || actionBlocked">{{ busy === 'redeem' ? t('smsReceive.working') : t('smsReceive.redeem') }}</Button></form></section>
        </div>
        <section class="sms-leases" :aria-label="t('smsReceive.numbersTitle')">
          <article v-for="lease in active" :key="lease.id" class="sms-card sms-lease">
            <div class="sms-lease-heading"><h2><MessageSquareText :size="20" />{{ t('smsReceive.numbersTitle') }}</h2><span class="sms-status">{{ t(`smsReceive.status.${smsStatusKey(lease.status)}`) }}</span></div>
            <p v-if="lease.pending_action" class="sms-muted"><LoaderCircle :size="14" class="inline animate-spin" /> {{ t('smsReceive.pending') }}</p>
            <div class="sms-number-line"><div><span>{{ t('smsReceive.phone') }}</span><strong>{{ lease.phone || t('smsReceive.allocating') }}</strong></div><Button variant="outline" size="icon" :disabled="!lease.phone" :aria-label="t('smsReceive.copyPhone')" @click="copy(lease.phone, `phone-${lease.id}`)"><Check v-if="copied === `phone-${lease.id}`" :size="18" /><Copy v-else :size="18" /></Button></div>
            <div class="sms-code-line"><div><span>{{ t('smsReceive.smsCode') }}</span><strong :class="{ 'sms-code-waiting': !lease.sms_code }">{{ lease.sms_code || t('smsReceive.waitingCode') }}</strong></div><Button variant="outline" size="icon" :disabled="!lease.sms_code" :aria-label="t('smsReceive.copyCode')" @click="copy(lease.sms_code, `sms-${lease.id}`)"><Check v-if="copied === `sms-${lease.id}`" :size="18" /><Copy v-else :size="18" /></Button></div>
            <div class="sms-lease-footer"><span class="sms-muted"><Clock3 :size="15" />{{ lease.quota_charged ? t('smsReceive.chargedOnce') : remaining(lease) }}</span><div><Button variant="outline" :disabled="!smsCanAct(lease, 'change', actionBlocked)" @click="act(lease, 'change')">{{ t('smsReceive.change') }}</Button><Button variant="outline" :disabled="!smsCanAct(lease, 'release', actionBlocked)" @click="act(lease, 'release')">{{ t('smsReceive.release') }}</Button></div></div>
            <p v-if="lease.error" class="sms-error" role="alert">{{ lease.error }}</p>
          </article>
        </section>
        <p v-if="account?.frozen_uses" class="sms-muted mb-4">{{ t('smsReceive.frozenUses', { count: account.frozen_uses }) }}</p>
        <section v-if="products.length" class="sms-card"><h2><Ticket :size="20" />{{ t('smsReceive.buyTitle') }}</h2><div class="sms-products"><RouterLink v-for="product in products" :key="product.id" :to="`/products/${encodeURIComponent(product.slug)}`" class="sms-product"><img :src="product.images?.[0] || '/images/gpt-sms.png'" alt="" class="h-14 w-16 rounded-lg object-cover" /><div><strong>{{ productTitle(product.title) }}</strong><p>{{ t('smsReceive.productUses', { count: product.uses }) }} · {{ t(`smsReceive.mode.${product.mode}`) }}</p><p>{{ product.capacity_ready ? t('smsReceive.capacityAvailable', { count: product.available_quantity ?? 0 }) : t('smsReceive.capacityUnavailable') }}</p></div><div><b>¥{{ product.price_amount }}</b><ArrowRight :size="18" /></div></RouterLink></div></section>
        <section class="sms-card"><h2><History :size="20" />{{ t('smsReceive.historyTitle') }}</h2><p v-if="!history.length" class="sms-empty">{{ t('smsReceive.historyEmpty') }}</p><div v-else class="sms-history"><article v-for="lease in history" :key="lease.id"><div><strong>{{ lease.phone || '—' }}</strong><span>{{ t(`smsReceive.status.${smsStatusKey(lease.status)}`) }}</span><small>{{ date(lease.created_at) }}</small></div><div class="sms-history-code"><code v-if="lease.sms_code">{{ lease.sms_code }}</code><span v-else>{{ t('smsReceive.noCode') }}</span><Button v-if="lease.sms_code" variant="ghost" size="icon" :aria-label="t('smsReceive.copyCode')" @click="copy(lease.sms_code, `history-${lease.id}`)"><Check v-if="copied === `history-${lease.id}`" :size="16" /><Copy v-else :size="16" /></Button><small>{{ t(`smsReceive.${smsChargeKey(lease.quota_charged)}`) }}</small></div></article></div></section>
        <aside class="sms-safety"><ShieldCheck :size="20" /><div><strong>{{ t('smsReceive.noticeTitle') }}</strong><p>{{ t('smsReceive.noticeBody') }}</p></div></aside>
      </template>
      <Button v-else-if="!loading" variant="outline" @click="refresh">{{ t('smsReceive.refresh') }}</Button>
      </details>
    </div>
  </main>
</template>

<style scoped>
.sms-page{min-height:70vh;padding:104px 20px 64px;background:var(--ui-bg,transparent);color:var(--ui-text-primary)}.sms-container{max-width:1060px;margin:0 auto}.sms-back{display:inline-flex;align-items:center;gap:7px;font-size:13px;color:var(--ui-text-muted);margin-bottom:24px}.sms-heading{display:flex;justify-content:space-between;align-items:center;gap:20px;margin-bottom:24px}.sms-heading h1{font-size:32px;font-weight:750;letter-spacing:-.03em;margin:8px 0}.sms-heading p,.sms-muted{font-size:14px;line-height:1.7;color:var(--ui-text-muted)}.sms-eyebrow{display:flex;align-items:center;gap:7px;font-size:12px;font-weight:650;color:var(--ui-accent,#1971c2)}.sms-card{padding:25px;border:1px solid var(--ui-border);border-radius:16px;background:var(--ui-bg-elevated);margin-bottom:20px}.sms-card h2{display:flex;align-items:center;gap:9px;font-size:17px;font-weight:650;margin-bottom:14px}.sms-card h2 svg{color:var(--ui-accent,#1971c2)}.sms-summary{display:flex;justify-content:space-between;align-items:center;padding:27px 30px;margin-bottom:22px;border:1px solid var(--ui-border);border-radius:16px;background:var(--ui-accent-soft,#edf7ff)}.sms-summary-main>span{font-size:13px;color:var(--ui-text-muted)}.sms-summary-main>strong{display:block;font-size:42px;line-height:1.3;font-weight:750;margin:6px 0;font-variant-numeric:tabular-nums}.sms-summary-main small{font-size:14px;font-weight:500;margin-left:10px}.sms-summary-main p{font-size:12px;color:var(--ui-text-muted)}.sms-summary dl{display:flex;gap:38px;text-align:center}.sms-summary dt{font-size:12px;color:var(--ui-text-muted)}.sms-summary dd{font-size:24px;font-weight:650;margin-top:6px}.sms-workspace{display:grid;grid-template-columns:1.2fr 1fr;gap:20px}.sms-steps{display:flex;gap:16px;list-style:none;margin:22px 0}.sms-steps li{flex:1;font-size:13px;line-height:1.6}.sms-steps span{display:grid;place-items:center;width:26px;height:26px;font-size:12px;border-radius:50%;background:var(--ui-accent-soft,#edf7ff);color:var(--ui-accent,#1971c2);margin-bottom:7px}.sms-start-button{width:100%;margin-bottom:12px}.sms-redeem{display:grid;gap:12px;margin-top:22px}.sms-redeem label{font-size:13px;font-weight:600}.sms-error,.sms-notice{border-radius:10px;padding:13px 16px;margin-bottom:16px;font-size:14px;line-height:1.65;overflow-wrap:anywhere}.sms-error{background:color-mix(in srgb,var(--destructive,#dc2626) 8%,transparent);color:var(--destructive,#b91c1c);border:1px solid color-mix(in srgb,var(--destructive,#dc2626) 22%,transparent)}.sms-notice{background:var(--ui-accent-soft,#edf7ff);color:var(--ui-accent,#1971c2)}.sms-lease-heading{display:flex;align-items:center;justify-content:space-between;gap:12px}.sms-status{font-size:12px;padding:5px 10px;border-radius:20px;background:var(--ui-accent-soft,#edf7ff);color:var(--ui-accent,#1971c2)}.sms-number-line,.sms-code-line{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:20px 0;border-bottom:1px solid var(--ui-border)}.sms-number-line span,.sms-code-line span{display:block;font-size:12px;color:var(--ui-text-muted);margin-bottom:7px}.sms-number-line strong{font-size:26px;letter-spacing:.03em;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}.sms-code-line strong{font-size:34px;letter-spacing:.15em;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}.sms-code-line strong.sms-code-waiting{font-size:15px;letter-spacing:0;font-weight:400;color:var(--ui-text-muted)}.sms-lease-footer{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-top:18px}.sms-lease-footer>.sms-muted{display:flex;gap:6px;align-items:center;font-size:12px}.sms-lease-footer>div{display:flex;gap:8px}.sms-products{display:grid;gap:12px;grid-template-columns:repeat(2,minmax(0,1fr))}.sms-product{display:flex;justify-content:space-between;gap:15px;padding:16px;border:1px solid var(--ui-border);border-radius:10px;transition:background .2s}.sms-product:hover{background:var(--ui-accent-soft,#edf7ff)}.sms-product strong{font-size:14px}.sms-product p{font-size:12px;color:var(--ui-text-muted);margin-top:6px}.sms-product>div:last-child{display:flex;align-items:center;gap:10px;white-space:nowrap}.sms-history article{display:flex;align-items:center;justify-content:space-between;gap:15px;padding:16px 0;border-top:1px solid var(--ui-border)}.sms-history article>div{display:flex;align-items:center;flex-wrap:wrap;gap:10px}.sms-history strong{font-size:14px}.sms-history span,.sms-history small{font-size:12px;color:var(--ui-text-muted)}.sms-history code{font-size:21px;letter-spacing:.12em;font-weight:650}.sms-empty{padding:30px 0;text-align:center;font-size:14px;color:var(--ui-text-muted)}.sms-safety{display:flex;gap:12px;padding:8px 4px;color:var(--ui-text-muted)}.sms-safety>svg{flex-shrink:0;margin-top:2px}.sms-safety strong{font-size:13px}.sms-safety p{font-size:12px;line-height:1.8;margin-top:4px}.sms-loading{display:flex;align-items:center;justify-content:center;gap:10px;min-height:180px}.sms-redeemed-card{display:flex;align-items:center;gap:10px;margin:12px 0;flex-wrap:wrap}.sms-redeemed-card code{overflow-wrap:anywhere;flex:1;min-width:180px}
@media(max-width:700px){.sms-page{padding:88px 14px 40px}.sms-heading{align-items:flex-start}.sms-heading h1{font-size:26px}.sms-summary{padding:22px;align-items:flex-start;gap:20px}.sms-summary dl{gap:20px}.sms-summary dd{font-size:20px}.sms-summary-main>strong{font-size:34px}.sms-workspace{grid-template-columns:1fr;gap:0}.sms-card{padding:20px}.sms-products{grid-template-columns:1fr}.sms-lease-footer{align-items:flex-start;flex-direction:column}.sms-lease-footer>div{align-self:flex-end}.sms-history article{align-items:flex-start;flex-direction:column}.sms-number-line strong{font-size:22px}.sms-heading>button{padding:8px}.sms-summary-main p{max-width:210px}}
</style>
