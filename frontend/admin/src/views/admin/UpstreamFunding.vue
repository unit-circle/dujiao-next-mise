<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { CreditCard, Plus, Settings2, ArrowUpRight, Wallet, Landmark } from 'lucide-vue-next'
import AnyshFunding from './AnyshFunding.vue'
import type { Recipient } from './WithdrawalBook.vue'
import BinanceSupplier from './BinanceSupplier.vue'
import BinanceAnysh from './BinanceAnysh.vue'
import BinanceWithdrawal from './BinanceWithdrawal.vue'
import BitgetExchange from './BitgetExchange.vue'
import EvmWithdrawal from './EvmWithdrawal.vue'
import BitgetWithdrawal from './BitgetWithdrawal.vue'

const props = defineProps<{ connectionId: number }>()
const emit = defineEmits<{ close: [] }>()
const { t, te } = useI18n()
const tr = (key: string) => t('funding.' + key)
const base = '/admin/upstream-funding/' + props.connectionId
const settings = reactive({ enabled: false, threshold: '', target: '', auto_limit: '', address: '', bitget_address: '', exchange_address: '', revision: 0 })
const savedSupplier = ref('')
const extraDraft = ref('')
const extras = computed(() => extraDraft.value.split(/[\s,，;；]+/).filter(Boolean))
const savedExtras = ref<string[]>([])
const poolSaved = computed(() => extras.value.join('\n') === savedExtras.value.join('\n'))
const poolInvalid = computed(() => {
  const all = [settings.address, ...extras.value].filter(Boolean)
  return all.length > 10 || (!settings.address && !!extras.value.length) ||
    all.some(a => !/^0x[a-fA-F0-9]{40}$/.test(a) || /^0x0{40}$/.test(a)) ||
    new Set(all.map(a => a.toLowerCase())).size !== all.length
})
function allowed(address: string) {
  return !!address && [savedSupplier.value, ...savedExtras.value].some(a => a.toLowerCase() === address.toLowerCase())
}
const savedExchange = ref('')
const platforms = [
  { id: 'okx', title: 'okxTab', icon: Wallet },
  { id: 'bitget', title: 'exchange', icon: ArrowUpRight },
  { id: 'binance', title: 'bnTab', icon: Landmark },
  { id: 'anysh', title: 'anyshTab', icon: CreditCard }
] as const
const platform = ref<typeof platforms[number]['id']>('okx')
const anyshConfigured = ref(false)
const initial = ref<Recipient>()
const startPayout = ref(false)
function selectPlatform(id:typeof platform.value) {
  if (platform.value === id) return
  initial.value = undefined
  startPayout.value=false
  platform.value = id
}
function startTransfer(id:'okx'|'binance'|'bitget', row?:Recipient) {
  initial.value = row
  startPayout.value=id==='bitget'
  if (id==='okx') destination.value='book'
  platform.value=id
  if(id==='okx' && !configured.value) showSettings.value=true
}
const binanceConfigured = ref(false)
const binanceSupplier = ref(false)
const binanceAnysh = ref(false)
const binancePending = ref(false)
const showSettings = ref(false)
const exchangeConfigured = ref(false)
const payoutConfigured = ref(false)
const supplierChain = ref('USDT-Polygon')
const supplierChains = ref(['USDT-Polygon'])
const savedBitget = ref('')
const editSupplier = ref(false)
const destination = ref<'supplier' | 'bitget' | 'evm' | 'book'>('supplier')
const supplierSelected = computed(() => !!savedSupplier.value && !editSupplier.value && settings.address === savedSupplier.value && poolSaved.value)
const bitgetSelected = computed(() => !!savedBitget.value && settings.bitget_address === savedBitget.value)
const keys = reactive({ key: '', secret: '', passphrase: '' })
const walletKeys = reactive({ key: '', secret: '' })
const walletConfigured = ref(false)
const walletMessage = ref('')
const evmPanel = ref<InstanceType<typeof EvmWithdrawal> | null>(null)
const walletPanel = ref<InstanceType<typeof BitgetWithdrawal> | null>(null)
interface Order { source?: string; id: string; state: string; usd: string; net: string; fee: string; chain: string; address: string; automatic: boolean; review_required?: boolean; issue: string; expires: string; created_at: string }
type Source = 'supplier' | 'okx'
interface Reading { value: string; at: string | null; message?: string }
const sources: Source[] = ['supplier', 'okx']
const balances = reactive<Record<Source, Reading>>({supplier:{value:'',at:null},okx:{value:'',at:null}})
const exchangeError = ref('')
const stale = reactive({supplier:false,okx:false})
const history = ref<Order[]>([])
const active = computed(() => history.value.find(o => !['credited','cancelled','failed','review_closed'].includes(o.state)))
const ready = ref(false)
const configured = ref(false)
const busy = ref(false)
const testSavedWallet = computed(() => walletConfigured.value && !walletKeys.key && !walletKeys.secret)
const canSaveWalletKeys = computed(() => ready.value && !busy.value &&
  (Boolean(walletKeys.key && walletKeys.secret) || testSavedWallet.value))
const refreshing = ref(false)
const amount = ref('')
interface Terms { issue?: string; chain?: string; fee?: string; minimum?: string; maximum?: string; precision?: string }
const terms = ref<Terms>()
const termsLoading = ref(false)
const decimal = /^\d{1,48}(?:\.\d{1,48})?$/
let termsVersion = 0
function clearTerms() {
  termsVersion++
  terms.value = undefined
  termsLoading.value = false
}
watch([supplierChain, amount, destination, configured, () => settings.revision], clearTerms, { flush: 'sync' })

async function checkTerms() {
  if (!configured.value || busy.value || termsLoading.value) return
  clearTerms()
  const version = termsVersion
  const value = amount.value.trim()
  if (value && (!decimal.test(value) || !/[1-9]/.test(value))) {
    terms.value = { issue: 'terms:invalid_amount' }
    return
  }
  if ((value.split('.')[1]?.length || 0) > 6) {
    terms.value = { issue: 'terms:precision:6' }
    return
  }
  termsLoading.value = true
  try {
    const { data } = await api.get(base + '/terms', { params: value ? { amount: value } : {} })
    if (version !== termsVersion) return
    const result: Terms = data.data
    const validNumber = (n?: string) => typeof n === 'string' && decimal.test(n)
    const validDetails = result?.chain === 'USDT-Polygon' &&
      [result.fee, result.minimum, result.maximum].every(validNumber) && typeof result.precision === 'string' &&
      /^(?:[0-9]|1[0-8])$/.test(result.precision)
    if (validDetails && (!result.issue || result.issue.startsWith('terms:'))) terms.value = result
    else terms.value = { issue: result?.issue?.startsWith('terms:') ? result.issue : 'terms:data' }
  } catch {
    if (version === termsVersion) terms.value = { issue: 'terms_failed' }
  } finally {
    if (version === termsVersion) termsLoading.value = false
  }
}
const message = ref('')
const checking = ref('')
const receipts = reactive<Record<string,string>>({})
async function lookup(id: string) {
  if (checking.value) return
  checking.value = id
  receipts[id] = ''
  try {
    const { data } = await api.get(base + '/orders/' + encodeURIComponent(id) + '/withdrawal')
    const r = data.data.receipt as { wdId:string; state:string } | null
    if (!r) { receipts[id] = tr('no_record'); return }
    const known:Record<string,string> = {'2':'state_ok','-1':'state_failed','-2':'state_cancelled'}
    const label = known[r.state]
    const status = label ? tr(label) : tr('state_other') + ' ' + r.state
    receipts[id] = tr('receipt') + ' ' + r.wdId + ' · ' + status
  } catch (err) {
    receipts[id] = err instanceof Error ? err.message : tr('refreshFailed')
  } finally { checking.value = '' }
}
let timer: ReturnType<typeof setInterval> | undefined
function issue(value: string) {
  if (value.startsWith('terms:')) {
    const [, kind, detail] = value.split(':')
    if (/^terms:(transport|timeout|data|chain|disabled|contract|fee_currency|burn|fee|invalid_amount)$/.test(value))
      return tr('terms_' + kind)
    if (/^terms:(http:\d{3}|api:\d{1,10}|precision:\d{1,2})$/.test(value) ||
        (/^terms:(minimum|maximum):[^:]+$/.test(value) && detail && decimal.test(detail)))
      return t('funding.terms_' + kind, { value: detail })
    return tr('terms_unknown')
  }
  if (value.startsWith('short:') && decimal.test(value.slice(6))) return t('funding.short', { amount: value.slice(6) })
  if (/^wd:(\d{1,10}|HTTP \d{3}|timeout|network|response)$/.test(value)) {
    const code = value.slice(3)
    const key = 'wd_' + code
    const detail = te('funding.' + key) ? tr(key) + ' (' + code + ')' : code
    return tr('returned') + ' · ' + detail
  }
  return /^[a-z_]+$/.test(value) && te('funding.' + value) ? tr(value) : tr('issueUnknown')
}
let refreshVersion = 0
async function load(initial = false, savedWalletRevision?: number, version?: number) {
  const {data} = await api.get(base)
  if (version !== undefined && version !== refreshVersion) return
  const result = data.data
  const orders: Order[] = result.orders || []
  history.value = orders.filter(o => !o.source)
  binancePending.value = orders.some(o => o.source === 'binance' && ['preparing','ready','blocked','submitting','sent'].includes(o.state))
  configured.value = result.configured
  walletConfigured.value = !!result.bitget_configured
  savedSupplier.value = result.settings.address || ''
  savedExtras.value = result.settings.extra_addresses || []
  savedExchange.value = result.settings.exchange_address || ''
  anyshConfigured.value = !!result.anysh_configured
  binanceConfigured.value = !!result.binance_configured
  exchangeConfigured.value = !!result.exchange_configured
  payoutConfigured.value = !!result.payout_configured
  savedBitget.value = result.settings.bitget_address || ''
  if (initial) {
    Object.assign(settings, result.settings)
    editSupplier.value = false
    extraDraft.value = savedExtras.value.join('\n')
  } else if (savedWalletRevision !== undefined && settings.revision === savedWalletRevision &&
      result.settings.revision === savedWalletRevision + 1) {
    settings.revision = result.settings.revision
  }
  ready.value = true
}
async function refresh(force = false) {
  if (refreshing.value && !force) return
  const version = ++refreshVersion
  refreshing.value = true
  void walletPanel.value?.refreshView()
  void evmPanel.value?.refreshView()
  try {
    const [{data}] = await Promise.all([api.get(base + '/balances'), load(!ready.value, undefined, version)])
    if (version !== refreshVersion) return
    for (const k of sources) {
      const r = data.data[k] as Reading
      if (k === 'okx') exchangeError.value = r.message || ''
      stale[k] = !r.at
      if (r.at) balances[k] = r
    }
  } catch {
    if (version !== refreshVersion) return
    exchangeError.value = ''
    stale.okx = stale.supplier = true
  } finally {
    if (version === refreshVersion) refreshing.value = false
  }
}
async function saveWalletKeys() {
  if (!canSaveWalletKeys.value) return
  const revision = settings.revision
  busy.value = true
  walletMessage.value = ''
  try {
    await api.put(base + '/bitget/credentials', { ...walletKeys, revision })
    Object.assign(walletKeys, { key: '', secret: '' })
    await load(false, revision)
    walletMessage.value = tr('walletConnectionTested')
    await walletPanel.value?.refreshView()
  } catch (err) {
    walletMessage.value = err instanceof Error ? err.message : tr('refreshFailed')
  } finally { busy.value = false }
}
async function act(action: 'save' | 'preview' | 'confirm' | 'cancel' | 'finish-review' | 'recheck-recipient') {
  if (busy.value) return
  clearTerms()
  busy.value = true
  message.value = ''
  try {
    if (action === 'save') {
      if (poolInvalid.value) return
      await api.put(base, { ...settings, ...keys, extra_addresses: extras.value })
      Object.assign(keys, {key:'',secret:'',passphrase:''})
      await load(true)
      showSettings.value = false
      message.value = tr('saved')
    } else if (action === 'preview' && !binancePending.value && supplierSelected.value && supplierChain.value) {
      await api.post(base+'/preview', {id:crypto.randomUUID(),usd:amount.value, chain:supplierChain.value})
    } else if (action !== 'preview' && active.value) {
      if ((action === 'confirm' || action === 'recheck-recipient') && !supplierSelected.value) return
      const {data} = await api.post(base+'/'+action, {id:active.value.id})
      if (action === 'finish-review') message.value = tr(data.data.review)
    }
  } catch (err) { message.value = err instanceof Error ? err.message : tr('refreshFailed') }
  // A poll started before this action might still return the previous order state.
  finally { await refresh(true); busy.value = false }
}
async function loadChains() {
  if (busy.value) return
  busy.value = true
  message.value = ''
  try {
    const {data} = await api.get(base + '/supplier-networks')
    supplierChains.value = (data.data as Terms[]).map(r => r.chain!).filter(Boolean)
    if (!supplierChains.value.includes(supplierChain.value)) supplierChain.value = ''
    if (!supplierChains.value.length) message.value = tr('noRoutes')
  } catch (e) { message.value = e instanceof Error ? e.message : tr('refreshFailed') }
  finally { busy.value = false }
}
async function importBook(event:Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || busy.value) return
  busy.value = true
  try {
    if (file.size > 8192) throw Error()
    const doc = JSON.parse(await file.text())
    if (!Array.isArray(doc.extra_addresses) || doc.extra_addresses.length>9) throw Error()
    const addresses = [doc.address,...doc.extra_addresses,doc.bitget_address,doc.exchange_address]
    if (addresses.some(a => typeof a !== 'string' || !/^0x[a-fA-F0-9]{40}$/.test(a) || /^0x0{40}$/.test(a)) ||
        new Set(addresses.map(a => a.toLowerCase())).size !== addresses.length) throw Error()
    editSupplier.value = savedSupplier.value !== doc.address
    settings.address = doc.address
    settings.bitget_address = doc.bitget_address
    settings.exchange_address = doc.exchange_address
    extraDraft.value = doc.extra_addresses.join('\n')
    settings.enabled = false
    message.value = tr('importReview')
  } catch { message.value = tr('importInvalid') }
  finally { busy.value = false }
}
async function exchangeSaved(revision:number) {
  try { await load(false, revision); message.value = ['anysh','bitget'].includes(platform.value) ? tr('saved') : '' }
  catch { message.value = tr('refreshFailed') }
}
async function addAddress() {
  if (!configured.value) { showSettings.value = true; return }
  initial.value=undefined
  showSettings.value=false
  destination.value='book'
  await nextTick()
  await evmPanel.value?.newAddress()
}
async function openBook() {
  if (!configured.value) { showSettings.value = true; return }
  showSettings.value = false
  destination.value = 'book'
  await nextTick()
  evmPanel.value?.openBook()
}
function stageRecipient() {
  const current = active.value
  if (!current || current.issue !== 'supplier_unlisted' || allowed(current.address) || !supplierSelected.value || extras.value.length >= 9) return
  showSettings.value = true
  extraDraft.value = [...extras.value, current.address].join('\n')
}
function chooseSupplier(event: Event) {
  editSupplier.value = (event.target as HTMLSelectElement).value === 'edit'
  settings.address = editSupplier.value ? '' : savedSupplier.value
}
watch(platform, () => {
  binanceSupplier.value = false
  Object.assign(keys, {key:'', secret:'', passphrase:''})
  Object.assign(walletKeys, {key:'', secret:''})
  amount.value = message.value = walletMessage.value = ''
  clearTerms()
  showSettings.value = false
  if (platform.value === 'okx') void refresh()
},{flush:'sync'})
onMounted(() => { void refresh(); timer = setInterval(() => { if (platform.value === 'okx') void refresh() }, 30000) })
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="min-w-0 space-y-5 rounded-xl border bg-card p-4 sm:p-6" :aria-label="tr('title')">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-xl font-semibold">{{ tr('title') }}</h2>
      <div class="flex gap-2"><Button v-if="platform === 'okx'" variant="outline" :disabled="refreshing" @click="refresh()">{{ tr('refresh') }}</Button><Button variant="ghost" @click="emit('close')">{{ tr('close') }}</Button></div>
    </div>
    <nav :aria-label="tr('sourceTab')" class="grid grid-cols-2 gap-y-3 border-b sm:flex sm:flex-wrap sm:gap-4">
      <button v-for="item in platforms" :key="item.id" type="button" :aria-pressed="platform === item.id"
        class="-mb-px flex min-w-0 items-center justify-center gap-2 border-b-2 px-1 pb-3 text-sm font-semibold sm:px-3"
        :class="platform === item.id ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground'"
        :disabled="busy" @click="selectPlatform(item.id)">
        <component :is="item.icon" class="hidden size-4 sm:block" aria-hidden="true" />{{ tr(item.title) }}
      </button>
    </nav>
    <p v-if="platform !== 'okx' && message" role="status" class="text-sm">{{ message }}</p>
    <AnyshFunding v-if="platform==='anysh' && ready" :base="base" :configured="anyshConfigured" :revision="settings.revision"
      :okx="configured" :binance="binanceConfigured" :bitget="payoutConfigured" @saved="exchangeSaved" @transfer="startTransfer" />
    <p v-else-if="platform==='anysh'" class="text-sm">{{ tr('refreshFailed') }}</p>
    <BitgetExchange v-else-if="platform === 'bitget'" :start-payout="startPayout" :initial="initial" @leave="initial=undefined" :base="base + '/exchange'" :book="base + '/books/bitget'"
      :configured="exchangeConfigured" :payout-configured="payoutConfigured" :wallet="savedBitget" :exchange="savedExchange" :revision="settings.revision" @saved="exchangeSaved" />
    <template v-else-if="platform === 'binance'">
      <div v-if="binanceConfigured && !initial" class="flex flex-wrap gap-2" role="group" :aria-label="tr('destination')">
        <Button :variant="!binanceSupplier && !binanceAnysh ? 'default' : 'outline'" :aria-pressed="!binanceSupplier && !binanceAnysh" @click="binanceSupplier=false; binanceAnysh=false">{{ tr('customTransfer') }}</Button>
        <Button :variant="binanceSupplier && !binanceAnysh ? 'default' : 'outline'" :aria-pressed="binanceSupplier && !binanceAnysh" @click="binanceSupplier=true; binanceAnysh=false">{{ tr('supplierManual') }}</Button>
        <Button :variant="binanceAnysh ? 'default' : 'outline'" :aria-pressed="binanceAnysh" @click="binanceAnysh=true">{{ tr('atTitle') }}</Button>
      </div>
      <BinanceAnysh v-if="binanceAnysh && binanceConfigured && !initial" :base="base" @setup="selectPlatform('anysh')" />
      <BinanceSupplier v-else-if="binanceSupplier && binanceConfigured && !initial" :base="base" />
      <BinanceWithdrawal v-else :initial="initial" @leave="initial=undefined" :base="base" :configured="binanceConfigured"
        :revision="settings.revision" @saved="exchangeSaved" />
    </template>
    <template v-else>
      <div class="flex flex-wrap items-center gap-2" role="group" :aria-label="tr('destination')">
        <Button v-for="(name,tab) in {book:'customTransfer',supplier:'supplierManual',evm:'evmTitle',bitget:'bitgetManual'}" :key="tab"
          :variant="!showSettings && destination === tab ? 'default' : 'outline'" :aria-pressed="!showSettings && destination === tab"
          @click="initial=undefined; showSettings = false; destination = tab; tab==='book' && evmPanel?.leaveAdd()">{{ tr(name) }}</Button>
        <Button class="sm:ml-auto" variant="outline" :disabled="busy || !ready" @click="addAddress">
          <Plus class="size-4" />{{ tr('newAddr') }}
        </Button>
        <Button :variant="showSettings ? 'secondary' : 'ghost'" :aria-pressed="showSettings" @click="showSettings = !showSettings">
          <Settings2 class="size-4" />{{ tr('optionsTab') }}
        </Button>
      </div>
      <div v-if="!showSettings && destination === 'supplier'" class="grid gap-3 rounded-lg bg-muted/50 p-4 sm:grid-cols-2">
        <div v-for="k in sources" :key="k" class="min-w-0">
          <div class="text-sm text-muted-foreground">{{ tr(k) }}</div><strong class="block text-xl tabular-nums sm:text-2xl">{{ balances[k].value || '—' }} {{ k === 'okx' ? 'USDT' : 'USD' }}</strong>
          <small class="text-muted-foreground" v-if="balances[k].at">{{ tr('updated') }} {{ new Date(balances[k].at!).toLocaleTimeString() }}</small>
          <span v-if="stale[k]" class="block text-sm text-amber-700">{{ k === 'okx' && exchangeError ? exchangeError : k === 'okx' && !configured ? tr('unconfigured') : tr('refreshFailed') }}</span>
        </div>
      </div>
      <p v-if="ready && !configured" class="text-sm text-muted-foreground">{{ tr('unconfigured') }} · {{ tr('optionsTab') }}</p>
      <form v-show="showSettings" class="space-y-4" @submit.prevent="act('save')">
        <h3 class="font-semibold">{{ tr('connection') }}</h3>
        <div class="grid gap-3 md:grid-cols-3">
          <label v-for="field in (['key','secret','passphrase'] as const)" :key="field" class="text-sm">{{ tr(field) }}
            <Input v-model="keys[field]" type="password" autocomplete="new-password" :placeholder="configured ? '••••••••' : ''" />
          </label>
        </div>
        <h3 class="border-t pt-4 font-semibold">{{ tr('presetAddresses') }}</h3>
        <p class="text-sm text-muted-foreground">{{ tr('customHelp') }}</p>
        <div class="grid gap-3 md:grid-cols-2">
          <div class="min-w-0 space-y-1">
            <label for="funding-supplier-address" class="text-sm">{{ tr('supplierAddress') }}</label>
            <select v-if="savedSupplier" id="funding-supplier-address" :value="editSupplier ? 'edit' : 'saved'" class="h-9 w-full rounded-md border border-input bg-background px-3 text-sm" @change="chooseSupplier">
              <option value="saved">{{ tr('savedAddress') }} · {{ savedSupplier }}</option>
              <option value="edit">{{ tr('changeAddress') }}</option>
            </select>
            <Input v-if="!savedSupplier || editSupplier" :id="savedSupplier ? 'funding-new-supplier-address' : 'funding-supplier-address'" v-model.trim="settings.address" :aria-label="tr('supplierAddress')" placeholder="0x…" autocomplete="off" spellcheck="false" />
          </div>
          <label class="block min-w-0 text-sm">{{ tr('bitgetAddress') }}
            <Input v-model.trim="settings.bitget_address" placeholder="0x…" autocomplete="off" spellcheck="false" />
          </label>
        </div>
        <div class="space-y-2 rounded-lg border p-3 text-sm">
          <label for="funding-extra-recipients" class="font-medium">{{ tr('supplierPool') }} · {{ extras.length + (settings.address ? 1 : 0) }}/10</label>
          <p class="text-muted-foreground">{{ tr('supplierPoolHint') }}</p>
          <textarea id="funding-extra-recipients" v-model="extraDraft" rows="3" autocomplete="off" spellcheck="false"
            class="block w-full rounded-md border border-input bg-transparent px-3 py-2 font-mono text-sm" :placeholder="tr('supplierPoolPlaceholder')" />
          <p v-if="poolInvalid" role="alert" class="text-destructive">{{ tr('supplierPoolInvalid') }}</p>
          <p v-else-if="!poolSaved" role="status">{{ tr('supplierPoolDraft') }}</p>
        </div>
        <div class="grid gap-3 md:grid-cols-2">
          <label class="text-sm">{{ tr('exchangeAddress') }}
            <Input v-model.trim="settings.exchange_address" placeholder="0x…" autocomplete="off" spellcheck="false" />
          </label>
          <label class="text-sm">{{ tr('importBook') }}
            <input class="block w-full rounded-md border p-2" type="file" accept=".json,application/json" :disabled="!ready || busy" @change="importBook" />
          </label>
        </div>
        <div class="flex items-center gap-2 border-t pt-4"><Switch id="upstream-auto-funding" v-model="settings.enabled" /><label for="upstream-auto-funding" class="font-semibold">{{ tr('auto') }}</label></div>
        <div v-show="settings.enabled" class="grid gap-3 md:grid-cols-3">
          <label v-for="field in (['threshold','target','auto_limit'] as const)" :key="field" class="text-sm">{{ tr(field) }}<Input v-model="settings[field]" inputmode="decimal" :required="settings.enabled" /></label>
        </div>
        <Button type="submit" variant="outline" :disabled="!ready || busy || poolInvalid">{{ tr('save') }}</Button>
      </form>
      <p v-if="message" role="status" class="text-sm">{{ message }}</p>
      <div v-show="!showSettings" class="min-w-0 space-y-4">
      <EvmWithdrawal :initial="initial" @leave="initial=undefined" :wallet="savedBitget" :exchange="savedExchange" v-if="destination === 'evm' || destination === 'book'" :key="destination"
        :exchange-only="destination === 'evm'" :exchange-configured="exchangeConfigured" :wallet-configured="walletConfigured"
        @open-book="openBook" ref="evmPanel" :base="base + '/evm'" :configured="configured"
        :format-issue="issue" @balance-change="refresh" />
      <template v-if="destination === 'bitget'">
        <Button variant="outline" @click="openBook">{{ tr('otherNetworks') }}</Button>
        <details class="rounded-lg border p-3 text-sm">
          <summary class="cursor-pointer font-medium">{{ tr('walletConnection') }}</summary>
          <form class="mt-3 space-y-3" @submit.prevent="saveWalletKeys">
          <div class="grid gap-3 md:grid-cols-2">
            <label v-for="field in (['key', 'secret'] as const)" :key="field" class="block text-sm">
              {{ tr(field === 'key' ? 'walletApiKey' : 'walletApiSecret') }}
              <Input v-model.trim="walletKeys[field]" type="password" autocomplete="new-password" spellcheck="false"
                :placeholder="walletConfigured ? '••••••••' : ''" />
            </label>
          </div>
          <Button type="submit" variant="outline" :disabled="!canSaveWalletKeys">{{ tr(testSavedWallet ? 'walletTestSaved' : 'walletSaveTest') }}</Button>
          <p v-if="walletMessage" role="status" class="text-sm">{{ walletMessage }}</p>
        </form>
        </details>
        <BitgetWithdrawal ref="walletPanel" :base="base + '/bitget'" :configured="configured" :wallet-configured="walletConfigured"
          :address="savedBitget" :address-saved="bitgetSelected && !busy" :format-issue="issue" @balance-change="refresh" />
      </template>
      <div v-if="destination === 'supplier'" class="space-y-3">
        <h3 class="font-semibold">{{ tr('manual') }}</h3>
        <p class="text-sm text-muted-foreground">{{ tr('chainHelp') }}</p>
        <form class="flex flex-wrap items-end gap-2" @submit.prevent="act('preview')">
          <label class="text-sm">{{ tr('evmNetwork') }}
            <select v-model="supplierChain" class="block h-9 rounded-md border bg-background px-2" :disabled="busy || !!active">
              <option disabled value="">{{ tr('evmChoose') }}</option>
              <option v-for="name in supplierChains" :key="name" :value="name">{{ name }}</option>
            </select>
          </label>
          <Button type="button" variant="outline" :disabled="!configured || busy || !!active" @click="loadChains">{{ tr('loadRoutes') }}</Button>
          <label class="text-sm">{{ tr('amount') }}<Input v-model="amount" inputmode="decimal" required /></label>
          <Button type="submit" :disabled="!supplierChain || !configured || !supplierSelected || busy || !!active || binancePending">{{ tr('preview') }}</Button>
          <Button v-if="supplierChain === 'USDT-Polygon'" type="button" variant="outline" :disabled="!configured || busy || termsLoading" @click="checkTerms">
            {{ tr(termsLoading ? 'termsLoading' : 'termsCheck') }}
          </Button>
        </form>
        <p v-if="supplierChain === 'USDT-Polygon'" class="text-sm text-muted-foreground">{{ tr('termsHelp') }}</p>
        <div v-if="terms" role="status" class="space-y-1 rounded-lg border p-3 text-sm">
          <p class="font-medium" :class="terms.issue ? 'text-amber-700 dark:text-amber-400' : 'text-emerald-700 dark:text-emerald-400'">
            {{ terms.issue ? issue(terms.issue) : tr(amount.trim() ? 'termsAmountOK' : 'termsNetworkOK') }}
          </p>
          <p v-if="terms.chain" class="flex flex-wrap gap-x-4 gap-y-1 tabular-nums">
            <span>{{ terms.chain }}</span>
            <span>{{ tr('termsRange') }} {{ terms.minimum }} – {{ terms.maximum }} USDT</span>
            <span>{{ t('funding.termsDecimals', { value: terms.precision }) }}</span>
            <span>{{ tr('fee') }} {{ terms.fee }} USDT</span>
          </p>
        </div>
        <p v-if="!supplierSelected" class="text-sm text-muted-foreground">{{ tr('useSavedSupplier') }}</p>
        <p v-if="binancePending" role="status" class="text-sm">{{ tr('bnInProgress') }}</p>
        <p v-if="active" class="text-sm">{{ tr('existing') }}</p>
        <div v-if="active" class="space-y-2 rounded-lg border p-4" aria-live="polite">
          <strong>{{ tr(active.state) }} · {{ active.usd }} USD</strong>
          <p v-if="active.net">{{ tr('net') }} {{ active.net }} USDT <span v-if="active.fee">· {{ tr('fee') }} {{ active.fee }} USDT</span></p>
          <p v-if="active.address" class="break-all text-sm">{{ tr('supplierInvoiceAddress') }} · {{ active.chain }} · <code>{{ active.address }}</code></p>
          <p v-if="active.state==='ready' && active.review_required" class="text-sm">{{ tr('supplierReviewReady') }}</p>
          <p v-if="active.state==='ready'">{{ tr('expires') }} {{ new Date(active.expires).toLocaleString() }}</p>
          <p v-if="['submitting', 'sent'].includes(active.state)" class="text-sm">{{ tr('reference') }} <code>{{ active.id }}</code></p>
          <p v-if="active.issue" role="alert">{{ issue(active.issue) }}</p>
          <template v-if="active.state==='blocked' && active.issue==='supplier_unlisted'">
            <Button v-if="!allowed(active.address)" variant="outline" :disabled="busy || !supplierSelected || extras.length >= 9" @click="stageRecipient">{{ tr('supplierStage') }}</Button>
            <Button v-else variant="outline" :disabled="busy || !supplierSelected" @click="act('recheck-recipient')">{{ tr('supplierRecheck') }}</Button>
          </template>
          <Button v-if="active.state==='submitting' && !active.automatic" variant="outline" :disabled="busy || (active.issue?.startsWith('review_') && active.issue !== 'review_available')" @click="act('finish-review')">{{ tr('finish_review') }}</Button>
          <Button v-if="active.state==='ready' && (!active.automatic || active.review_required)" :disabled="busy || !supplierSelected" @click="act('confirm')">{{ tr('confirm') }}</Button>
          <Button v-if="['preparing','ready','blocked'].includes(active.state)" variant="outline" :disabled="busy" @click="act('cancel')">{{ tr('cancel') }}</Button>
        </div>
      </div>
      <div v-if="destination === 'supplier' && history.length" class="space-y-2 border-t pt-4"><h3 class="font-semibold">{{ tr('history') }}</h3>
        <div v-for="o in history" :key="o.id" class="flex flex-wrap justify-between gap-2 border-b py-2 text-sm">
          <span>{{ new Date(o.created_at).toLocaleString() }} · {{ tr(o.automatic ? 'auto' : 'manual') }}</span>
          <span>{{ o.usd }} USD · {{ tr(o.state) }}</span>
          <Button v-if="['submitting','sent','failed','credited','review_closed'].includes(o.state) || o.issue?.startsWith('wd:')" variant="outline" :disabled="!!checking" @click="lookup(o.id)">{{ checking === o.id ? tr('pending_receipt') : tr('lookup') }}</Button>
          <p v-if="o.address" class="w-full break-all text-muted-foreground">{{ tr('supplierInvoiceAddress') }} · {{ o.chain }} · {{ o.address }}</p>
          <p v-if="o.issue" class="w-full text-muted-foreground">{{ tr('recordedIssue') }} · {{ issue(o.issue) }}</p>
          <p v-if="receipts[o.id]" class="w-full" role="status">{{ receipts[o.id] }}</p>
        </div>
      </div>
      </div>
    </template>
  </section>
</template>
