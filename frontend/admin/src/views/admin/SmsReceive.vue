<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import SmsCardInventory from '@/components/admin/SmsCardInventory.vue'
import SmsPoolOrders from '@/components/admin/SmsPoolOrders.vue'
import SmsPoolSettings from '@/components/admin/SmsPoolSettings.vue'
import { ArrowLeft, ArrowRight, Copy, LoaderCircle, MessageSquareText, RefreshCw, ShieldCheck, Ticket } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { api } from '@/api/client'
import { smsReceiveAdminAPI, type SmsCard, type SmsLease, type SmsProduct, type SmsProductInput, type SmsSettings } from '@/api/smsReceive'
import { smsChargeLabel, smsSettingsPayload, validSmsProduct } from '@/utils/smsReceive'

const { t, locale } = useI18n()
const route = useRoute()
const tab = ref<'settings' | 'products' | 'cards' | 'leases'>('settings')
const busy = ref('')
const loading = ref(true)
const error = ref('')
const notice = ref('')
const settings = ref<SmsSettings | null>(null)
const form = reactive({ enabled: false, api_key: '', cost_per_use: '' })
const upstreamQuota = ref<number | null>(null)
const tested = ref(false)
const products = ref<SmsProduct[]>([])
const categories = ref<{ id: number; name: any }[]>([])
const editID = ref<number | null>(null)
const productForm = reactive<SmsProductInput>({ title: '', category_id: 0, price_amount: '', uses: 1, mode: 'direct', enabled: false })
const productValid = computed(() => validSmsProduct(productForm))
const cards = ref<SmsCard[]>([])
const generated = ref<SmsCard[]>([])
const cardPage = ref(1)
const cardTotal = ref(0)
const cardForm = reactive({ name: '', uses: 1, quantity: 1, expires_at: '' })
const leases = ref<SmsLease[]>([])
const leasePage = ref(1)
const leaseTotal = ref(0)
const copied = ref(false)
const knownStatuses = new Set(['creating', 'waiting', 'received', 'pending', 'released', 'expired', 'failed', 'active', 'redeemed', 'disabled'])
const status = (value: string) => t(`smsReceive.status.${knownStatuses.has(value) ? value : 'unknown'}`)
const categoryName = (value: any) => typeof value === 'string' ? value : value?.[locale.value] || value?.['zh-CN'] || value?.['en-US'] || '—'
function date(value?: string | null) { return value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString(locale.value) : '—' }
function resultRows(data: any) { return Array.isArray(data.data) ? data.data : data.data?.items || data.data?.cards || data.data?.leases || [] }
function resultTotal(data: any, count: number) { return Number(data.pagination?.total ?? data.data?.total ?? count) }

async function loadSettings() {
  const { data } = await smsReceiveAdminAPI.settings()
  settings.value = data.data
  Object.assign(form, { enabled: data.data.enabled, cost_per_use: data.data.cost_per_use, api_key: '' })
}
async function loadProducts() { const { data } = await smsReceiveAdminAPI.products(); products.value = resultRows(data) }
async function loadCards() { const { data } = await smsReceiveAdminAPI.cards(cardPage.value); cards.value = resultRows(data); cardTotal.value = resultTotal(data, cards.value.length) }
async function loadLeases() { const { data } = await smsReceiveAdminAPI.leases(leasePage.value); leases.value = resultRows(data); leaseTotal.value = resultTotal(data, leases.value.length) }
async function run(action: string, task: () => Promise<void>) {
  if (busy.value || loading.value) return
  busy.value = action; error.value = ''; notice.value = ''
  try { await task() } catch (e: any) { error.value = e?.message || t('smsReceive.failed') }
  finally { busy.value = '' }
}
async function selectTab(value: typeof tab.value) {
  if (busy.value || loading.value) return
  tab.value = value
  await run('load', async () => { if (value === 'products') await loadProducts(); if (value === 'cards') await loadCards(); if (value === 'leases') await loadLeases() })
}
async function saveSettings() {
  if (!settings.value) return
  await run('settings', async () => {
    try { await smsReceiveAdminAPI.saveSettings(smsSettingsPayload(form)); await loadSettings(); tested.value = false; notice.value = t('smsReceive.saved') }
    finally { form.api_key = '' }
  })
}
async function testConnection() {
  await run('test', async () => {
    tested.value = false; upstreamQuota.value = null
    const { data } = await smsReceiveAdminAPI.test()
    upstreamQuota.value = typeof data.data?.available_uses === 'number' ? data.data.available_uses : typeof data.data?.remaining_uses === 'number' ? data.data.remaining_uses : null
    tested.value = true; notice.value = t('smsReceive.testPassed')
  })
}
function edit(product?: SmsProduct) {
  if (busy.value) return
  editID.value = product?.id ?? null
  Object.assign(productForm, product ? { title: categoryName(product.title), category_id: product.category_id, price_amount: product.price_amount, uses: product.uses, mode: product.mode, enabled: product.enabled } : { title: '', category_id: 0, price_amount: '', uses: 1, mode: 'direct', enabled: false })
}
async function saveProduct() {
  if (!productValid.value) return
  await run('product', async () => {
    const payload = { ...productForm }
    if (editID.value) await smsReceiveAdminAPI.updateProduct(editID.value, payload)
    else await smsReceiveAdminAPI.createProduct(payload)
    await loadProducts(); editID.value = null
    Object.assign(productForm, { title: '', category_id: 0, price_amount: '', uses: 1, mode: 'direct', enabled: false })
    notice.value = t('smsReceive.productSaved')
  })
}
async function generate() {
  if (!cardForm.name.trim() || !Number.isSafeInteger(cardForm.uses) || cardForm.uses < 1 || cardForm.uses > 1000000 || !Number.isSafeInteger(cardForm.quantity) || cardForm.quantity < 1 || cardForm.quantity > 1000) return
  const expiry = cardForm.expires_at ? new Date(cardForm.expires_at) : null
  if (expiry && (!Number.isFinite(expiry.getTime()) || expiry.getTime() <= Date.now())) { error.value = t('smsReceive.invalidExpiry'); return }
  await run('generate', async () => {
    const { data } = await smsReceiveAdminAPI.generateCards({ name: cardForm.name.trim(), uses: cardForm.uses, quantity: cardForm.quantity, ...(expiry ? { expires_at: expiry.toISOString() } : {}) })
    generated.value = data.data?.cards || []
    copied.value = false; cardPage.value = 1; await loadCards(); notice.value = t('smsReceive.generated')
  })
}
async function copyCards() {
  try { await navigator.clipboard.writeText(generated.value.map(card => card.code).filter(Boolean).join('\n')); copied.value = true }
  catch { error.value = t('smsReceive.copyFailed') }
}
async function refreshCardInventory() { await run('cards', async () => { await loadCards(); await loadSettings() }) }
async function pageCards(delta: number) { await run('cards', async () => { cardPage.value += delta; await loadCards() }) }
async function pageLeases(delta: number) { await run('leases', async () => { leasePage.value += delta; await loadLeases() }) }
async function initialize() {
  loading.value = true; error.value = ''
  try { await loadSettings(); const { data } = await api.get('/admin/categories'); categories.value = resultRows(data) }
  catch (e: any) { error.value = e?.message || t('smsReceive.failed') }
  finally { loading.value = false }
  if (route.query.tab === 'products' || route.query.tab === 'cards') await selectTab(route.query.tab)
}
onMounted(initialize)
</script>

<template>
  <div class="mx-auto max-w-6xl space-y-6 p-4 md:p-6">
    <header class="flex flex-wrap items-center justify-between gap-4"><div><h1 class="flex items-center gap-3 text-2xl font-bold"><MessageSquareText class="text-primary" />{{ t('smsReceive.title') }}</h1><p class="mt-2 text-sm text-muted-foreground">{{ t('smsReceive.description') }}</p></div><a href="/sms" target="_blank" rel="noopener noreferrer" class="rounded-lg border px-4 py-2 text-sm">{{ t('smsReceive.preview') }}</a></header>
    <p v-if="error" role="alert" class="rounded-lg border border-destructive/20 bg-destructive/5 p-4 text-sm text-destructive">{{ error }}</p><p v-if="notice" role="status" class="rounded-lg bg-primary/10 p-4 text-sm">{{ notice }}</p>
    <div v-if="loading" class="flex items-center gap-2 p-8"><LoaderCircle class="animate-spin" />{{ t('smsReceive.loading') }}</div>
    <Button v-if="!settings && !loading" variant="outline" @click="initialize">{{ t('smsReceive.refresh') }}</Button>
    <template v-if="settings">
      <nav class="flex gap-2 overflow-x-auto border-b pb-3"><Button v-for="value in (['settings', 'products', 'cards', 'leases'] as const)" :key="value" :variant="tab === value ? 'default' : 'outline'" :disabled="Boolean(busy)" @click="selectTab(value)">{{ t(`smsReceive.tabs.${value}`) }}</Button></nav>
      <section v-if="tab === 'settings'" class="grid gap-6 lg:grid-cols-[1.3fr_1fr]">
        <SmsPoolSettings />
        <section v-if="settings.capacity" class="mb-5 space-y-3 rounded-xl border bg-card p-5"><h2 class="font-semibold">{{ t('smsReceive.capacityTitle') }}</h2><p class="text-xs text-muted-foreground">{{ t('smsReceive.capacityHint') }}</p><p class="text-sm" :class="settings.capacity.ready ? 'text-emerald-700' : 'text-amber-700'">{{ t(settings.capacity.ready ? 'smsReceive.capacityReady' : 'smsReceive.capacityUnknown') }}</p><dl class="grid grid-cols-3 gap-3 text-sm"><div><dt class="text-xs text-muted-foreground">{{ t('smsReceive.capacityAvailable') }}</dt><dd class="mt-1 text-xl font-bold">{{ settings.capacity.available_uses }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('smsReceive.capacityHeld') }}</dt><dd class="mt-1 text-xl font-bold">{{ settings.capacity.held_uses }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('smsReceive.capacityCommitted') }}</dt><dd class="mt-1 text-xl font-bold">{{ settings.capacity.committed_uses }}</dd></div></dl><p class="text-xs text-muted-foreground">{{ t('smsReceive.capacitySynced') }}: {{ date(settings.capacity.synced_at) }}</p></section>
        <form class="space-y-5 rounded-xl border bg-card p-6" autocomplete="off" @submit.prevent="saveSettings"><h2 class="flex items-center gap-2 font-semibold"><ShieldCheck :size="19" />{{ t('smsReceive.connectionTitle') }}</h2><p class="text-sm leading-6 text-muted-foreground">{{ t('smsReceive.connectionDescription') }}</p><label class="grid gap-2 text-sm">{{ t('smsReceive.upstream') }}<Input :model-value="settings.upstream_base" readonly /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.apiKey') }}<Input v-model="form.api_key" type="password" autocomplete="new-password" spellcheck="false" :placeholder="settings.api_key_set ? t('smsReceive.keyConfigured') : t('smsReceive.keyPlaceholder')" :disabled="Boolean(busy)" /><span class="text-xs text-muted-foreground">{{ t('smsReceive.keyHint') }}</span></label><label class="grid gap-2 text-sm">{{ t('smsReceive.cost') }}<Input v-model="form.cost_per_use" inputmode="decimal" :disabled="Boolean(busy)" /><span class="text-xs text-muted-foreground">{{ t('smsReceive.costHint') }}</span></label><label class="flex items-center gap-3 text-sm"><input v-model="form.enabled" type="checkbox" :disabled="Boolean(busy) || (!settings.api_key_set && !form.api_key.trim())" />{{ t('smsReceive.enabled') }}</label><div class="flex flex-wrap gap-3"><Button type="submit" :disabled="Boolean(busy)">{{ t(busy === 'settings' ? 'smsReceive.working' : 'smsReceive.save') }}</Button><Button type="button" variant="outline" :disabled="Boolean(busy) || !settings.api_key_set || Boolean(form.api_key.trim())" @click="testConnection">{{ t(busy === 'test' ? 'smsReceive.working' : 'smsReceive.test') }}</Button></div><p v-if="tested" class="text-sm">{{ t('smsReceive.testPassed') }}<span v-if="upstreamQuota !== null"> · {{ t('smsReceive.upstreamQuota', { count: upstreamQuota }) }}</span></p></form>
        <aside class="h-fit space-y-4 rounded-xl border bg-card p-6"><h2 class="font-semibold">{{ t('smsReceive.flowTitle') }}</h2><ol class="list-inside list-decimal space-y-3 text-sm leading-6 text-muted-foreground"><li>{{ t('smsReceive.flow1') }}</li><li>{{ t('smsReceive.flow2') }}</li><li>{{ t('smsReceive.flow3') }}</li><li>{{ t('smsReceive.flow4') }}</li></ol><p class="rounded-lg bg-muted p-3 text-sm leading-6">{{ t('smsReceive.quotaPolicy') }}</p></aside>
      </section>
      <section v-if="tab === 'products'" class="space-y-5">
        <form class="space-y-5 rounded-xl border bg-card p-6" @submit.prevent="saveProduct"><h2 class="font-semibold">{{ t(editID ? 'smsReceive.editProduct' : 'smsReceive.newProduct') }}</h2><p class="text-sm text-muted-foreground">{{ t('smsReceive.productHint') }}</p><div class="grid gap-4 md:grid-cols-2"><label class="grid gap-2 text-sm">{{ t('smsReceive.productName') }}<Input v-model="productForm.title" required maxlength="120" :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.category') }}<select v-model.number="productForm.category_id" required class="h-10 rounded-md border bg-background px-3" :disabled="Boolean(busy)"><option :value="0" disabled>{{ t('smsReceive.chooseCategory') }}</option><option v-for="category in categories" :key="category.id" :value="category.id">{{ categoryName(category.name) }}</option></select></label><label class="grid gap-2 text-sm">{{ t('smsReceive.price') }}<Input v-model="productForm.price_amount" inputmode="decimal" required :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.uses') }}<Input v-model.number="productForm.uses" type="number" min="1" max="1000000" required :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.deliveryMode') }}<select v-model="productForm.mode" class="h-10 rounded-md border bg-background px-3" :disabled="Boolean(busy) || Boolean(editID)"><option value="direct">{{ t('smsReceive.mode.direct') }}</option><option value="card">{{ t('smsReceive.mode.card') }}</option></select></label><label class="flex items-center gap-3 text-sm"><input v-model="productForm.enabled" type="checkbox" :disabled="Boolean(busy)" />{{ t('smsReceive.listed') }}</label></div><div class="flex gap-3"><Button type="submit" :disabled="Boolean(busy) || !productValid">{{ t('smsReceive.save') }}</Button><Button v-if="editID" type="button" variant="outline" :disabled="Boolean(busy)" @click="edit()">{{ t('smsReceive.cancelEdit') }}</Button></div></form>
        <div class="overflow-x-auto rounded-xl border bg-card"><table class="w-full text-left text-sm"><thead class="bg-muted/50 text-muted-foreground"><tr><th class="p-4">{{ t('smsReceive.productName') }}</th><th class="p-4">{{ t('smsReceive.price') }}</th><th class="p-4">{{ t('smsReceive.uses') }}</th><th class="p-4">{{ t('smsReceive.deliveryMode') }}</th><th class="p-4">{{ t('smsReceive.state') }}</th><th class="p-4">{{ t('smsReceive.actions') }}</th></tr></thead><tbody><tr v-for="product in products" :key="product.id" class="border-t"><td class="p-4 font-medium">{{ categoryName(product.title) }}</td><td class="p-4">¥{{ product.price_amount }}</td><td class="p-4">{{ product.uses }}</td><td class="p-4">{{ t(`smsReceive.mode.${product.mode}`) }}</td><td class="p-4">{{ t(product.enabled ? 'smsReceive.listed' : 'smsReceive.unlisted') }}</td><td class="p-4"><Button variant="outline" size="sm" :disabled="Boolean(busy)" @click="edit(product)">{{ t('smsReceive.edit') }}</Button></td></tr><tr v-if="!products.length"><td colspan="6" class="p-10 text-center text-muted-foreground">{{ t('smsReceive.emptyProducts') }}</td></tr></tbody></table></div>
      </section>
      <section v-if="tab === 'cards'" class="space-y-5">
        <form class="space-y-4 rounded-xl border bg-card p-6" @submit.prevent="generate"><h2 class="flex items-center gap-2 font-semibold"><Ticket :size="19" />{{ t('smsReceive.generateTitle') }}</h2><p class="text-sm text-muted-foreground">{{ t('smsReceive.generateHint') }}</p><div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4"><label class="grid gap-2 text-sm">{{ t('smsReceive.batchName') }}<Input v-model="cardForm.name" required maxlength="120" :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.uses') }}<Input v-model.number="cardForm.uses" type="number" min="1" max="1000000" required :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.quantity') }}<Input v-model.number="cardForm.quantity" type="number" min="1" max="1000" required :disabled="Boolean(busy)" /></label><label class="grid gap-2 text-sm">{{ t('smsReceive.expiry') }}<Input v-model="cardForm.expires_at" type="datetime-local" :disabled="Boolean(busy)" /></label></div><Button type="submit" :disabled="Boolean(busy)">{{ t(busy === 'generate' ? 'smsReceive.working' : 'smsReceive.generate') }}</Button></form>
        <div v-if="generated.length" class="space-y-3 rounded-xl border border-primary/30 bg-primary/5 p-5"><h3 class="font-semibold">{{ t('smsReceive.saveCodes') }}</h3><p class="text-sm">{{ t('smsReceive.codeOnce') }}</p><textarea readonly rows="5" class="w-full rounded-lg border bg-background p-3 font-mono text-sm" :value="generated.map(card => card.code).filter(Boolean).join('\n')" :aria-label="t('smsReceive.generatedCodes')" /><Button variant="outline" @click="copyCards"><Copy :size="16" />{{ t(copied ? 'smsReceive.copied' : 'smsReceive.copyAll') }}</Button></div>
        <div class="flex justify-end"><Button variant="outline" :disabled="Boolean(busy)" @click="selectTab('cards')"><RefreshCw :size="16" />{{ t('smsReceive.refresh') }}</Button></div>
        <SmsCardInventory :cards="cards" :disabled="Boolean(busy)" @updated="refreshCardInventory" />
        <div class="flex items-center justify-end gap-3"><Button variant="outline" :disabled="cardPage <= 1 || Boolean(busy)" :aria-label="t('smsReceive.previousPage')" @click="pageCards(-1)"><ArrowLeft :size="16" /></Button><span class="text-sm">{{ t('smsReceive.page', { page: cardPage, total: cardTotal }) }}</span><Button variant="outline" :disabled="cardPage * 20 >= cardTotal || Boolean(busy)" :aria-label="t('smsReceive.nextPage')" @click="pageCards(1)"><ArrowRight :size="16" /></Button></div>
      </section>
      <section v-if="tab === 'leases'" class="space-y-4"><SmsPoolOrders /><div class="flex items-center justify-between"><p class="text-sm text-muted-foreground">{{ t('smsReceive.leaseHint') }}</p><Button variant="outline" :disabled="Boolean(busy)" @click="selectTab('leases')"><RefreshCw :size="16" />{{ t('smsReceive.refresh') }}</Button></div><div class="overflow-x-auto rounded-xl border bg-card"><table class="w-full text-left text-sm"><thead class="bg-muted/50 text-muted-foreground"><tr><th class="p-4">{{ t('smsReceive.leaseID') }}</th><th class="p-4">{{ t('smsReceive.phone') }}</th><th class="p-4">{{ t('smsReceive.state') }}</th><th class="p-4">{{ t('smsReceive.billing') }}</th><th class="p-4">{{ t('smsReceive.numberExpiry') }}</th></tr></thead><tbody><tr v-for="lease in leases" :key="lease.id" class="border-t"><td class="p-4 font-mono text-xs">{{ lease.id }}</td><td class="p-4">{{ lease.phone || '—' }}</td><td class="p-4"><span>{{ status(lease.status) }}</span><p v-if="lease.pending_action" class="mt-1 text-xs text-muted-foreground">{{ t('smsReceive.pending') }}</p><p v-if="lease.error" class="mt-1 max-w-xs text-xs text-destructive">{{ lease.error }}</p></td><td class="p-4">{{ t(`smsReceive.${smsChargeLabel(lease.quota_charged)}`) }}</td><td class="p-4">{{ date(lease.expires_at) }}</td></tr><tr v-if="!leases.length"><td colspan="5" class="p-10 text-center text-muted-foreground">{{ t('smsReceive.empty') }}</td></tr></tbody></table></div><div class="flex items-center justify-end gap-3"><Button variant="outline" :disabled="leasePage <= 1 || Boolean(busy)" :aria-label="t('smsReceive.previousPage')" @click="pageLeases(-1)"><ArrowLeft :size="16" /></Button><span class="text-sm">{{ t('smsReceive.page', { page: leasePage, total: leaseTotal }) }}</span><Button variant="outline" :disabled="leasePage * 20 >= leaseTotal || Boolean(busy)" :aria-label="t('smsReceive.nextPage')" @click="pageLeases(1)"><ArrowRight :size="16" /></Button></div></section>
    </template>
  </div>
</template>
