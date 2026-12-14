<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import BitgetWithdrawal from './BitgetWithdrawal.vue'

const props = defineProps<{ connectionId: number }>()
const emit = defineEmits<{ close: [] }>()
const { t, te } = useI18n()
const tr = (key: string) => t('funding.' + key)
const base = '/admin/upstream-funding/' + props.connectionId
const settings = reactive({ enabled: false, threshold: '', target: '', auto_limit: '', address: '', bitget_address: '', revision: 0 })
const savedSupplier = ref('')
const savedBitget = ref('')
const editSupplier = ref(false)
const destination = ref<'supplier' | 'bitget'>('supplier')
const supplierSelected = computed(() => !!savedSupplier.value && !editSupplier.value && settings.address === savedSupplier.value)
const bitgetSelected = computed(() => !!savedBitget.value && settings.bitget_address === savedBitget.value)
const keys = reactive({ key: '', secret: '', passphrase: '' })
const walletKeys = reactive({ key: '', secret: '' })
const walletConfigured = ref(false)
const walletMessage = ref('')
const walletPanel = ref<InstanceType<typeof BitgetWithdrawal> | null>(null)
interface Order { id: string; state: string; usd: string; net: string; fee: string; chain: string; address: string; automatic: boolean; issue: string; expires: string; created_at: string }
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
watch([amount, destination, configured, () => settings.revision], clearTerms, { flush: 'sync' })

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
  history.value = result.orders || []
  configured.value = result.configured
  walletConfigured.value = !!result.bitget_configured
  savedSupplier.value = result.settings.address || ''
  savedBitget.value = result.settings.bitget_address || ''
  if (initial) {
    Object.assign(settings, result.settings)
    editSupplier.value = false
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
async function act(action: 'save' | 'preview' | 'confirm' | 'cancel' | 'finish-review') {
  if (busy.value) return
  clearTerms()
  busy.value = true
  message.value = ''
  try {
    if (action === 'save') {
      await api.put(base, { ...settings, ...keys })
      Object.assign(keys, {key:'',secret:'',passphrase:''})
      await load(true)
      message.value = tr('saved')
    } else if (action === 'preview' && supplierSelected.value) {
      await api.post(base+'/preview', {id:crypto.randomUUID(),usd:amount.value})
    } else if (action !== 'preview' && active.value) {
      if (action === 'confirm' && !supplierSelected.value) return
      const {data} = await api.post(base+'/'+action, {id:active.value.id})
      if (action === 'finish-review') message.value = tr(data.data.review)
    }
  } catch (err) { message.value = err instanceof Error ? err.message : tr('refreshFailed') }
  // A poll started before this action might still return the previous order state.
  finally { await refresh(true); busy.value = false }
}
function chooseSupplier(event: Event) {
  editSupplier.value = (event.target as HTMLSelectElement).value === 'edit'
  settings.address = editSupplier.value ? '' : savedSupplier.value
}
onMounted(() => { void refresh(); timer = setInterval(() => void refresh(), 30000) })
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="space-y-5 rounded-xl border bg-card p-5" :aria-label="tr('title')">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-xl font-semibold">{{ tr('title') }}</h2>
      <div class="flex gap-2"><Button variant="outline" :disabled="refreshing" @click="refresh()">{{ tr('refresh') }}</Button><Button variant="ghost" @click="emit('close')">{{ tr('close') }}</Button></div>
    </div>
    <div class="grid gap-3 sm:grid-cols-2">
      <div v-for="k in sources" :key="k" class="rounded-lg border p-4">
        <div class="text-sm">{{ tr(k) }}</div><strong class="block text-2xl">{{ balances[k].value || '—' }} {{ k === 'okx' ? 'USDT' : 'USD' }}</strong>
        <small v-if="balances[k].at">{{ tr('updated') }} {{ new Date(balances[k].at!).toLocaleTimeString() }}</small>
        <span v-if="stale[k]" class="block text-sm text-amber-700">{{ k === 'okx' && exchangeError ? exchangeError : k === 'okx' && !configured ? tr('unconfigured') : tr('refreshFailed') }}</span>
      </div>
    </div>
    <form class="space-y-3" @submit.prevent="act('save')">
      <h3 class="font-semibold">{{ tr('connection') }}</h3>
      <div class="grid gap-3 md:grid-cols-3">
        <label v-for="field in (['key','secret','passphrase'] as const)" :key="field" class="text-sm">{{ tr(field) }}
          <Input v-model="keys[field]" type="password" autocomplete="new-password" :placeholder="configured ? '••••••••' : ''" />
        </label>
      </div>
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
      <div class="flex items-center gap-2"><Switch id="upstream-auto-funding" v-model="settings.enabled" /><label for="upstream-auto-funding" class="font-semibold">{{ tr('auto') }}</label></div>
      <div class="grid gap-3 md:grid-cols-3">
        <label v-for="field in (['threshold','target','auto_limit'] as const)" :key="field" class="text-sm">{{ tr(field) }}<Input v-model="settings[field]" inputmode="decimal" :required="settings.enabled" /></label>
      </div>
      <Button type="submit" variant="outline" :disabled="!ready || busy">{{ tr('save') }}</Button>
    </form>
    <p v-if="message" role="status">{{ message }}</p>
    <div class="flex flex-wrap gap-2 border-t pt-4" role="group" :aria-label="tr('destination')">
      <Button type="button" :variant="destination === 'supplier' ? 'default' : 'outline'" :aria-pressed="destination === 'supplier'" @click="destination = 'supplier'">{{ tr('supplierManual') }}</Button>
      <Button type="button" :variant="destination === 'bitget' ? 'default' : 'outline'" :aria-pressed="destination === 'bitget'" @click="destination = 'bitget'">{{ tr('bitgetManual') }}</Button>
    </div>
    <template v-if="destination === 'bitget'">
      <form class="space-y-3" @submit.prevent="saveWalletKeys">
        <h3 class="font-semibold">{{ tr('walletConnection') }}</h3>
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
      <BitgetWithdrawal ref="walletPanel" :base="base + '/bitget'" :configured="configured" :wallet-configured="walletConfigured"
        :address="savedBitget" :address-saved="bitgetSelected && !busy" :format-issue="issue" @balance-change="refresh" />
    </template>
    <div v-if="destination === 'supplier'" class="space-y-3">
      <h3 class="font-semibold">{{ tr('manual') }}</h3>
      <form class="flex flex-wrap items-end gap-2" @submit.prevent="act('preview')">
        <label class="text-sm">{{ tr('amount') }}<Input v-model="amount" inputmode="decimal" required /></label>
        <Button type="submit" :disabled="!configured || !supplierSelected || busy || !!active">{{ tr('preview') }}</Button>
        <Button type="button" variant="outline" :disabled="!configured || busy || termsLoading" @click="checkTerms">
          {{ tr(termsLoading ? 'termsLoading' : 'termsCheck') }}
        </Button>
      </form>
      <p class="text-sm text-muted-foreground">{{ tr('termsHelp') }}</p>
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
      <p v-if="active" class="text-sm">{{ tr('existing') }}</p>
      <div v-if="active" class="space-y-2 rounded-lg border p-4" aria-live="polite">
        <strong>{{ tr(active.state) }} · {{ active.usd }} USD</strong>
        <p v-if="active.net">{{ tr('net') }} {{ active.net }} USDT · {{ tr('fee') }} {{ active.fee }} USDT</p>
        <p v-if="active.chain" class="break-all text-sm">{{ active.chain }} · {{ active.address }}</p>
        <p v-if="active.state==='ready'">{{ tr('expires') }} {{ new Date(active.expires).toLocaleString() }}</p>
        <p v-if="['submitting', 'sent'].includes(active.state)" class="text-sm">{{ tr('reference') }} <code>{{ active.id }}</code></p>
        <p v-if="active.issue" role="alert">{{ issue(active.issue) }}</p>
        <Button v-if="active.state==='submitting' && !active.automatic" variant="outline" :disabled="busy || (active.issue?.startsWith('review_') && active.issue !== 'review_available')" @click="act('finish-review')">{{ tr('finish_review') }}</Button>
        <Button v-if="active.state==='ready' && !active.automatic" :disabled="busy || !supplierSelected" @click="act('confirm')">{{ tr('confirm') }}</Button>
        <Button v-if="['preparing','ready','blocked'].includes(active.state)" variant="outline" :disabled="busy" @click="act('cancel')">{{ tr('cancel') }}</Button>
      </div>
    </div>
    <div v-if="destination === 'supplier' && history.length" class="space-y-2 border-t pt-4"><h3 class="font-semibold">{{ tr('history') }}</h3>
      <div v-for="o in history" :key="o.id" class="flex flex-wrap justify-between gap-2 border-b py-2 text-sm">
        <span>{{ new Date(o.created_at).toLocaleString() }} · {{ tr(o.automatic ? 'auto' : 'manual') }}</span>
        <span>{{ o.usd }} USD · {{ tr(o.state) }}</span>
        <Button v-if="['submitting','sent','failed','credited','review_closed'].includes(o.state) || o.issue?.startsWith('wd:')" variant="outline" :disabled="!!checking" @click="lookup(o.id)">{{ checking === o.id ? tr('pending_receipt') : tr('lookup') }}</Button>
        <p v-if="o.issue" class="w-full text-muted-foreground">{{ tr('recordedIssue') }} · {{ issue(o.issue) }}</p>
        <p v-if="receipts[o.id]" class="w-full" role="status">{{ receipts[o.id] }}</p>
      </div>
    </div>
  </section>
</template>
