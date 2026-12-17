<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import TransferFeedback from './TransferFeedback.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

const props = defineProps<{ initial?:Binding; exchangeOnly?:boolean; exchangeConfigured?:boolean; walletConfigured?:boolean; wallet?:string; exchange?:string; base: string; configured: boolean; formatIssue: (value: string) => string }>()
const emit = defineEmits<{ leave:[]; balanceChange: []; openBook: [] }>()
const { t } = useI18n()
const tr = (key: string) => t('funding.' + key)
interface Network {
  chain: string; contract: string; minimum: string; maximum: string; precision: number; fee: string
}
interface Binding {
  anysh?:boolean;
  id: string; label: string; address: string; asset: string; chain: string; contract: string
}
interface Order {
  id: string; binding_id: string; asset: string; chain: string; address: string; contract: string
  net: string; fee: string; total: string; state: string; expires: string; created_at: string
  to_exchange?:boolean; client_id?:string; receipt_checked_at?:string; issue?: string; withdrawal_id?: string; tx_id?: string; receipt_state?: string
}
const states: Record<string,string> = {
  ready: 'bitgetReady', sent: 'bitgetSent', completed: 'okxTransferred', expired: 'bitgetExpired',
  cancelled: 'evmCancelled', blocked: 'evmBlocked', failed: 'evmFailed',
}
const symbol = ref(props.initial?.asset || 'USDT')
const asset = computed(() => symbol.value.trim().toUpperCase())
const busy = ref(false)
const loaded = ref(false)
const bindings = ref<Binding[]>([])
const networks = ref<Network[]>([])
const exchangeChains = ref<string[]>([])
const permitted = (addr:string, chain:string) => !props.exchange || addr.toLowerCase() !== props.exchange.toLowerCase() || exchangeChains.value.includes(chain)
const candidateNetworks = computed(() => networks.value.filter(n => permitted(address.value.trim(),n.chain) &&
  !bindings.value.some(b=>b.address.toLowerCase()===address.value.trim().toLowerCase() && b.asset===asset.value && b.chain===n.chain)))
const available = ref('')
const queried = ref(false)
const orders = ref<Order[]>([])
const otherActive = ref(false)
const bookActive = ref(false)
const freshPreview = ref("")
const active = ref<Order|null>(null)
const priorOrder = computed(() => !!props.initial && !!active.value && active.value.id !== freshPreview.value)

const message = ref('')
const loadError = ref('')
const adding = ref(false)
const label = ref('')
const address = ref('')
const acknowledged = ref(false)
const selected = ref<string[]>([])
const recipient = ref('')
const binding = ref('')
watch(binding, () => { amount.value = '' })
const amount = ref('')
const removing = ref('')
const title = computed(() => tr(props.exchangeOnly ? 'evmTitle' : 'bookTransfer'))
const exchangeReady = computed(() => !!props.exchange && !!props.exchangeConfigured)
const saved = computed(() => bindings.value.filter(b => b.asset === asset.value && (!props.exchangeOnly || b.address.toLowerCase() === props.exchange?.toLowerCase())))
const recipients = computed(() => [...new Map(saved.value.map(b => [b.address, b])).values()])
const routes = computed(() => saved.value.filter(b => b.address === recipient.value))
const current = computed(() => routes.value.find(b => b.id === binding.value))
const details = computed(() => networks.value.find(n => permitted(recipient.value,n.chain) && n.chain === current.value?.chain && n.contract === current.value?.contract))
const selectSaved = async (entry:Binding) => {
  if (busy.value) return
  adding.value=false
  symbol.value=entry.asset
  await nextTick()
  recipient.value=entry.address
  await query()
  binding.value=''
  if (networks.value.some(n=>n.chain===entry.chain && n.contract===entry.contract) && permitted(entry.address,entry.chain)) {
    binding.value=entry.id
    if(bookPanel.value)bookPanel.value.open=false
  } else message.value ||= tr('routeChanged')
}
const canAdd = computed(() => label.value.trim() && /^0x[\da-f]{40}$/i.test(address.value.trim()) &&
  selected.value.some(c => candidateNetworks.value.some(n => n.chain === c)) && acknowledged.value && !busy.value && loaded.value)
const canPreview = computed(() => loaded.value && props.configured && !busy.value && !otherActive.value && !bookActive.value &&
  !active.value && details.value && !!amount.value.trim())
const canConfirm = computed(() => !priorOrder.value && loaded.value && props.configured && !busy.value && active.value?.state === 'ready' &&
  bindings.value.some(b => b.id === active.value?.binding_id && b.asset === active.value.asset &&
    b.address === active.value.address && b.chain === active.value.chain && b.contract === active.value.contract))
const history = computed(() => orders.value.filter(o => o.id !== active.value?.id && (!props.exchangeOnly || o.to_exchange)))
const symbols = computed(() => [...new Set(['USDT','USDC','ETH',...bindings.value.map(b => b.asset)])])
const errorText = (e: unknown) => e instanceof Error ? e.message : tr('refreshFailed')
let version = 0
async function load() {
  const seq = ++version
  try {
    const {data} = await api.get(props.base)
    if (seq !== version) return
    const v = data.data
    bindings.value = v.bindings || []
    orders.value = (v.orders || []).map((row:Order) => ({ ...row }))
    active.value = v.active || null
    otherActive.value = !!v.other_active
    bookActive.value = !!(props.exchangeOnly && v.active && !v.active.to_exchange)
    if (bookActive.value) active.value = null
    if (props.exchangeOnly && props.exchange && !address.value) {
      address.value = props.exchange
      label.value = tr('exchange')
    }
    loaded.value = true
    loadError.value = ''
  } catch (e) {
    if (seq !== version) return
    loaded.value = false
    loadError.value = errorText(e)
  }
}
async function refreshView() { if (!busy.value) await load() }
const bookPanel = ref<HTMLDetailsElement>()
function openBook() {
  if (!bookPanel.value) return
  bookPanel.value.open = true
}
async function newAddress() {
  if (busy.value || props.exchangeOnly) return
  adding.value=true
  resetSelection()
  address.value=label.value=recipient.value=removing.value=''
  await nextTick()
  openBook()
  if(props.configured) await query()
}
function leaveAdd(){
  if (busy.value || !adding.value) return
  adding.value=false
  address.value=label.value=''
  resetSelection()
}
defineExpose({ refreshView, openBook, newAddress, leaveAdd })
async function initialize() {
  await load()
  if(!props.exchangeOnly && props.initial && !active.value && !adding.value) {
    const entry = saved.value.find(r=>r.id===props.initial?.id && r.anysh)
    if(!entry){ message.value=tr('routeChanged');return }
    await selectSaved(entry)
  }
  if (props.exchangeOnly && exchangeReady.value && props.exchange && props.configured && !active.value && !bookActive.value) {
    await preset(props.exchange,tr('exchange'))
  }
}
onMounted(initialize)
watch(() => [props.exchange, props.exchangeConfigured, props.configured], () => {
  if (!props.exchangeOnly) return
  resetSelection()
  recipient.value = address.value = ''
  void initialize()
})
function resetSelection() {
  selected.value = []
  acknowledged.value = false
  binding.value = ''
  amount.value = ''
}
watch(asset, () => {
  resetSelection()
  recipient.value = ''
  networks.value = []
  queried.value = false
  available.value = ''
  message.value = ''
})
watch([label,address,selected], () => { acknowledged.value = false }, {deep:true})
function preferred(addr:string) {
  if (!addr) return ''
  if (addr === props.exchange?.toLowerCase()) return asset.value + '-Plasma'
  if (addr === props.wallet?.toLowerCase()) return asset.value + '-Polygon'
  return ''
}
function chooseRoute() {
  const valid = routes.value.filter(b => permitted(recipient.value,b.chain) && networks.value.some(n => n.chain === b.chain && n.contract === b.contract))
  binding.value = valid.find(b => b.chain === preferred(recipient.value))?.id || (valid.length===1 ? valid[0]!.id : '')
  amount.value = ''
}
watch(recipient, chooseRoute)
async function preset(addr:string, title:string) {
  await query()
  if (!queried.value) return
  const lower = addr.toLowerCase()
  recipient.value = lower
  chooseRoute()
  address.value = addr
  label.value = title
  acknowledged.value = false
  const chain = preferred(lower)
  selected.value = candidateNetworks.value.some(n => n.chain === chain) && !routes.value.some(b => b.chain === chain) ? [chain] : []
  if (!binding.value) {
    const alreadyBound = routes.value.some(r => permitted(lower,r.chain) && networks.value.some(n => n.chain === r.chain && n.contract === r.contract))
    if (!alreadyBound) {
      message.value = tr(candidateNetworks.value.length ? 'bindFirst' : 'noRoutes')
      if (bookPanel.value) bookPanel.value.open = true
    }
  }
}
async function query() {
  if (busy.value || !/^[A-Z0-9]{1,24}$/.test(asset.value)) return
  busy.value = true
  message.value = ''
  resetSelection()
  networks.value = []
  available.value = ''
  queried.value = false
  const coin = asset.value
  try {
    const {data} = await api.get(props.base + '/networks?asset=' + encodeURIComponent(coin))
    if (asset.value !== coin) return
    exchangeChains.value = data.data.exchange_chains || []
    networks.value = data.data.networks || []
    available.value = data.data.available || ''
    queried.value = true
    chooseRoute()
  } catch (e) { message.value = errorText(e) }
  finally { busy.value = false }
}
async function act(action: 'bindings'|'remove'|'preview'|'confirm'|'lookup'|'cancel', historical?:Order) {
  if (busy.value || !loaded.value) return
  if (action === 'bindings' && !canAdd.value) return
  if (action === 'preview' && !canPreview.value) return
  if (action === 'confirm' && !canConfirm.value) return
  busy.value = true
  ++version
  message.value = ''
  try {
    if (action === 'bindings') {
      await api.post(props.base + '/bindings', {
        address: address.value.trim(), label: label.value.trim(), asset: asset.value,
        networks: candidateNetworks.value.filter(n => selected.value.includes(n.chain)).map(({chain,contract}) => ({chain,contract})),
        acknowledged: acknowledged.value,
      })
      recipient.value = address.value.trim().toLowerCase()
      adding.value=false
      if (!props.exchangeOnly) address.value = label.value = ''
      resetSelection()
      message.value = tr('evmSaved')
    } else if (action === 'remove') {
      if (!removing.value) return
      await api.delete(props.base + '/bindings/' + encodeURIComponent(removing.value))
      removing.value = binding.value = ''
    } else {
      const body = action === 'preview'
        ? {id: crypto.randomUUID(), binding: binding.value, amount: amount.value.trim(), ...(props.exchangeOnly ? {exchangeOnly:true} : {})}
        : {id: historical?.id || active.value!.id}
      const result = await api.post(props.base + '/' + action, body)
      if(action==='preview') freshPreview.value=result?.data?.data?.id || ''
      if (action === 'confirm') {
        available.value = ''
        queried.value = false
        networks.value = []
        resetSelection()
      }
    }
  } catch (e) { message.value = errorText(e) }
  finally {
    await load()
    if (action === 'bindings') {
      chooseRoute()
      if (binding.value && bookPanel.value) bookPanel.value.open = false
    }
    busy.value = false
    if (action === 'confirm' || action === 'lookup') emit('balanceChange')
  }
}
</script>

<template>
  <section class="space-y-4 text-sm" :aria-label="title">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="text-base font-semibold">{{ title }}</h3>
      <Button variant="outline" size="sm" :disabled="busy" @click="load">{{ tr('bitgetReload') }}</Button>
    </div>
    <p v-if="!configured" class="text-muted-foreground">{{ tr('unconfigured') }}</p>
    <p v-if="loadError" role="alert">{{ loadError }}</p>
    <p v-if="otherActive" role="status">{{ tr('evmOther') }}</p>
    <Button v-if="bookActive" variant="outline" @click="emit('openBook')">{{ tr('openBookOrder') }}</Button>
    <p v-if="exchangeOnly && !exchangeReady" role="status">{{ tr('needExchange') }}</p>
    <div v-if="priorOrder" role="alert" class="flex flex-wrap items-center gap-3 rounded-lg border p-3">
          {{ tr('priorOrder') }}
          <Button variant="outline" :disabled="busy" @click="emit('leave')">{{ tr('reviewPrior') }}</Button>
        </div>
        <div v-else-if="active && !adding" class="space-y-3 rounded-lg border p-4" aria-live="polite">
      <strong>{{ tr(states[active.state] || active.state) }} · {{ active.chain }}</strong>
      <p class="break-all">{{ tr('evmAddress') }} · <code>{{ active.address }}</code></p>
      <p v-if="active.contract" class="break-all text-muted-foreground">{{ tr('evmContract') }} · {{ active.contract }}</p>
      <div class="grid gap-3 sm:grid-cols-3">
        <p v-for="(key,field) in {net:'bitgetNet',fee:'fee',total:'bitgetTotal'}" :key="field">
          {{ tr(key) }}<strong class="block text-base tabular-nums">{{ active[field] }} {{ active.asset }}</strong>
        </p>
      </div>
      <p v-if="active.client_id && !active.withdrawal_id" class="break-all">{{ tr('receiptRef') }} · {{ active.client_id }}</p>
      <p v-if="active.tx_id" class="break-all">{{ tr('walletTxId') }} · {{ active.tx_id }}</p>
      <p v-if="active.receipt_checked_at" class="text-xs text-muted-foreground">{{ tr('walletCheckedAt') }} {{ new Date(active.receipt_checked_at).toLocaleString() }}</p>
      <p v-if="active.withdrawal_id">{{ tr('receipt') }} {{ active.withdrawal_id }}</p>
      <p v-if="active.issue" role="status">{{ formatIssue(active.issue) }}</p>
      <p v-if="active.receipt_state === 'check_failed'">{{ tr('evmCheckFailed') }}</p>
      <p v-if="active.state === 'ready'">{{ tr('bitgetExpires') }} {{ new Date(active.expires).toLocaleString() }}</p>
      <div class="flex flex-wrap gap-2">
        <Button v-if="active.state === 'ready'" :disabled="!canConfirm" @click="act('confirm')">{{ tr('evmConfirm') }}</Button>
        <Button v-if="['ready','blocked'].includes(active.state)" variant="outline" :disabled="busy || !loaded" @click="act('cancel')">{{ tr('bitgetCancel') }}</Button>
        <Button v-else variant="outline" :disabled="busy || !loaded" @click="act('lookup')">{{ tr('lookup') }}</Button>
      </div>
    </div>
    <template v-if="(!active || adding) && !bookActive && configured && (!exchangeOnly || exchangeReady)">
      <p v-if="exchangeOnly" class="break-all">{{ tr('receiptSaved') }} · <code>{{ exchange }}</code></p>
      <form class="flex flex-wrap items-end gap-3" @submit.prevent="exchangeOnly && exchange ? preset(exchange,tr('exchange')) : query()">
        <label>{{ tr('evmAsset') }}
          <Input v-model="symbol" list="evm-assets" maxlength="24" class="mt-1 uppercase" :disabled="busy" required />
          <datalist id="evm-assets"><option v-for="coin in symbols" :key="coin" :value="coin" /></datalist>
        </label>
        <Button variant="outline" type="submit" :disabled="busy || !/^[A-Z0-9]{1,24}$/.test(asset)">{{ tr('evmFetch') }}</Button>
        <span v-if="available" class="py-2 tabular-nums">{{ tr('evmAvailable') }} {{ available }} {{ asset }}</span>
      </form>
      <p v-if="queried && !networks.length" role="status">{{ tr('evmEmpty') }}</p>
      <details v-if="!adding && !exchangeOnly && (wallet || exchange)" class="text-muted-foreground">
        <summary class="cursor-pointer">{{ tr('presetAddresses') }}</summary>
        <div class="mt-2 flex flex-wrap gap-2">
        <Button v-if="wallet" variant="outline" :disabled="busy" @click="preset(wallet,'Bitget Wallet')">Bitget Wallet · Polygon</Button>
        <Button v-if="exchange" variant="outline" :disabled="busy" @click="preset(exchange,tr('exchange'))">{{ tr('exchange') }} · Plasma</Button>
        </div>
      </details>
      <form v-if="!adding && saved.length" class="grid gap-3 md:grid-cols-2" @submit.prevent="act('preview')">
        <label v-if="!exchangeOnly" class="min-w-0">{{ tr('evmAddress') }}
          <select v-model="recipient" :aria-label="tr('evmAddress')" class="mt-1 h-10 w-full rounded-md border bg-background px-2" :disabled="busy" required>
            <option disabled value="">{{ tr('evmChoose') }}</option>
            <option v-for="b in recipients" :key="b.id" :value="b.address">{{ b.anysh ? 'Anysh / ' : '' }}{{ b.label }} · {{ b.address }}</option>
          </select>
        </label>
        <label class="min-w-0" :class="{'md:col-span-2':exchangeOnly}">{{ tr('evmNetwork') }}
          <select v-model="binding" class="mt-1 h-10 w-full rounded-md border bg-background px-2" :disabled="busy || !recipient || !queried" required>
            <option disabled value="">{{ tr(queried ? 'evmChoose' : 'evmFetch') }}</option>
            <option v-for="b in routes" :key="b.id" :value="b.id" :disabled="!permitted(b.address,b.chain) || !networks.some(n => n.chain === b.chain && n.contract === b.contract)">{{ b.chain }}</option>
          </select>
        </label>
        <code v-if="recipient && !exchangeOnly" class="break-all text-xs md:col-span-2">{{ recipient }}</code>
        <template v-if="details">
          <label>{{ tr('bitgetNet') }} ({{ asset }})<Input v-model="amount" inputmode="decimal" class="mt-1" :disabled="busy" required /></label>
          <div class="self-end">
            <p>{{ tr('fee') }} {{ details.fee }} {{ asset }}</p>
            <p class="text-muted-foreground">{{ details.minimum }} – {{ details.maximum }} {{ asset }} · {{ tr('evmPrecision') }} {{ details.precision }}</p>
          </div>
          <Button class="justify-self-start" type="submit" :disabled="!canPreview">{{ tr('bitgetPreview') }}</Button>
        </template>
      </form>
      <details ref="bookPanel" class="min-w-0 rounded-lg border p-3 sm:p-4" :open="exchangeOnly ? !saved.length : adding || !saved.length || !!address">
        <summary class="cursor-pointer font-medium">{{ adding ? tr('newAddr') : tr('savedBook') }} · {{ asset }} {{ adding ? '' : '('+saved.length+')' }}</summary>
        <template v-if="!adding">
        <div v-for="b in saved" :key="b.id" class="flex flex-wrap items-center justify-between gap-2 border-b py-3">
          <div class="min-w-0 break-all">{{ b.anysh ? 'Anysh / ' : '' }}{{ b.label }} · {{ b.chain }}<br><code>{{ b.address }}</code></div>
          <Button v-if="!exchangeOnly && removing !== b.id" class="ml-auto" size="sm" variant="outline" :disabled="busy" @click="selectSaved(b)">{{ tr('useAddress') }}</Button>
          <Button v-if="removing !== b.id" variant="outline" size="sm" :disabled="busy" @click="removing=b.id">{{ tr('evmRemove') }}</Button>
          <div v-else class="flex gap-2">
            <Button variant="outline" size="sm" :disabled="busy" @click="removing=''">{{ tr('evmKeep') }}</Button>
            <Button variant="destructive" size="sm" :disabled="busy" @click="act('remove')">{{ tr('evmRemoveConfirm') }}</Button>
          </div>
        </div>
        </template>
        <form class="mt-3 space-y-3" @submit.prevent="act('bindings')">
          <h4 v-if="!adding" class="font-medium">{{ tr(exchangeOnly ? 'loadRoutes' : 'newAddr') }}</h4>
          <div class="grid gap-3 md:grid-cols-3">
            <label>{{ tr('evmLabel') }}<Input v-model="label" maxlength="48" autocomplete="off" :disabled="busy" required /></label>
            <label class="md:col-span-2">{{ tr('evmAddress') }}<Input v-model="address" :readonly="exchangeOnly" placeholder="0x…" autocomplete="off" spellcheck="false" :disabled="busy" required /></label>
          </div>
          <p class="text-muted-foreground">{{ tr('evmHint') }}</p>
          <div class="grid max-h-72 gap-2 overflow-y-auto lg:grid-cols-2">
            <p v-if="queried && !candidateNetworks.length">{{ tr('noRoutes') }}</p>
            <label v-for="n in candidateNetworks" :key="n.chain" class="flex items-start gap-2 rounded-md border p-3">
              <input v-model="selected" class="mt-1" type="checkbox" :value="n.chain" :disabled="busy" />
              <span class="min-w-0 break-all">{{ n.chain }} · {{ tr('fee') }} {{ n.fee }} {{ asset }}
                <span v-if="n.contract" class="block text-xs text-muted-foreground">{{ tr('evmContract') }} {{ n.contract }}</span>
              </span>
            </label>
          </div>
          <label class="flex items-start gap-2"><input v-model="acknowledged" type="checkbox" :disabled="busy || !selected.length" class="mt-1" />{{ tr('evmAck') }}</label>
          <Button type="submit" variant="outline" :disabled="!canAdd">{{ tr('evmBind') }}</Button>
          <Button v-if="adding" type="button" class="ml-2" variant="ghost" :disabled="busy" @click="leaveAdd">{{ tr('close') }}</Button>
        </form>
      </details>
    </template>
    <p v-if="message" role="alert" class="break-words">{{ message }}</p>
    <div v-if="history.length" class="space-y-2 border-t pt-4">
      <h4 class="font-semibold">{{ tr('evmHistory') }}</h4>
      <p class="text-muted-foreground">{{ tr('evmTracking') }}</p>
      <div v-for="o in history" :key="o.id" class="space-y-1 break-all border-b py-2">
        <p>{{ new Date(o.created_at).toLocaleString() }} · <strong>{{ o.net }} {{ o.asset }}</strong> · {{ tr(states[o.state] || o.state) }}</p>
        <p>{{ o.chain }} · {{ o.address }} · {{ tr('fee') }} {{ o.fee }} {{ o.asset }}</p>
        <p v-if="o.withdrawal_id">{{ tr('receipt') }} {{ o.withdrawal_id }}</p>
        <TransferFeedback v-if="o.state === 'completed'" :row="o" :locked="busy || !loaded"
          :wallet-configured="walletConfigured" @check="act('lookup',o)" />
        <p v-if="o.issue">{{ formatIssue(o.issue) }}</p>
      </div>
    </div>
  </section>
</template>
