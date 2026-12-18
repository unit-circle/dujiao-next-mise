<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import TransferFeedback, { type Feedback } from './TransferFeedback.vue'
import BinanceWithdrawalAmounts from './BinanceWithdrawalAmounts.vue'
import WithdrawalBook, { type Recipient } from './WithdrawalBook.vue'

interface Order extends Omit<Recipient,'id'>, Omit<Feedback,'asset'> {
  id:string; state:string; amount:string; fee:string; expires:string; created_at:string; reject_code?:number; remote_id?:string; tx_id?:string
}
interface Network { chain:string; contract:string; minimum:string; maximum:string; fee:string; step:string }
const props = defineProps<{ initial?:Recipient; base:string; configured:boolean; revision:number }>()
const emit = defineEmits<{ leave:[]; saved:[revision:number] }>()
const { t } = useI18n()
const tr = (k:string) => t('funding.' + k)
const url = props.base + '/binance'
const book = props.base + '/books/binance'
const keys = reactive({key:'',secret:''})
const orders = ref<Order[]>([])
const freshPreview = ref("")
const active = computed(() => orders.value.find(o => ['ready','submitting','sent'].includes(o.state)))
const priorOrder = computed(() => !!props.initial && !!active.value && active.value.id !== freshPreview.value)

const bookVersion = ref(0)
const entries = ref<Recipient[]>([])
const id = ref('')
const amount = ref('')
const suffix = ref('')
const ack = ref(false)
const busy = ref(false)
const loaded = ref(false)
const error = ref('')
const info = ref('')
const asset = ref(props.initial?.asset || 'USDT')
const symbol = computed(() => asset.value.trim().toUpperCase())
const available = ref('')
const networks = ref<Network[]>([])
const recipients = computed(() => entries.value.filter(r => r.asset === symbol.value))
const recipient = computed(() => recipients.value.find(r => r.id === id.value))
const route = computed(() => networks.value.find(n => n.chain === recipient.value?.chain && n.contract === recipient.value?.contract))
const canConfirm = computed(() => !priorOrder.value && loaded.value && active.value?.state === 'ready' && ack.value &&
  /^[a-fA-F0-9]{6}$/.test(suffix.value) && active.value.address.slice(-6).toLowerCase() === suffix.value.toLowerCase())
watch(symbol, () => { networks.value = []; available.value = id.value = amount.value = '' }, {flush:'sync'})
watch(recipient, () => { amount.value = '' }, {flush:'sync'})
function failure(e:unknown) { return e instanceof Error ? e.message : tr('refreshFailed') }
async function history() {
  loaded.value = false
  try {
    const { data } = await api.get(url)
    if (!Array.isArray(data.data)) throw Error(tr('refreshFailed'))
    const previous = active.value?.id
    orders.value = data.data.map((item:Order) => ({...item}))
    if (active.value?.id !== previous) { suffix.value = ''; ack.value = false }
    loaded.value = true
  } catch(e) { error.value ||= failure(e) }
}
async function run(action:'save'|'list'|'balance'|'preview'|'cancel'|'confirm'|'lookup', historical?:Order) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  const row = historical || active.value
  try {
    if (action === 'save') {
      const revision = props.revision
      info.value = ''
      const { data } = await api.put(url + '/credentials', { ...keys, revision })
      info.value = tr(data.data.enabled ? 'saved' : 'bnReadOnly')
      entries.value = []
      bookVersion.value++
      emit('saved',revision)
      return
    }
    if (action === 'list') { await history(); return }
    if (action === 'balance') {
      available.value = ''
      networks.value = []
      const { data } = await api.get(book + '/networks?asset=' + encodeURIComponent(symbol.value))
      networks.value = data.data.networks
      available.value = data.data.available
      return
    }
    if (action === 'preview') {
      if (!loaded.value || row || !route.value || !recipient.value || !amount.value) return
      info.value = ''
      const result=await api.post(url + '/preview', {binding:id.value, amount:amount.value.trim()})
      freshPreview.value=result?.data?.data?.id || ''
    } else {
      if (!row || (action === 'confirm' && !canConfirm.value)) return
      const input = action === 'confirm' ? {id:row.id, suffix:suffix.value, acknowledged:ack.value} : {id:row.id}
      const { data } = await api.post(url + '/' + action, input)
      if (data?.data?.state && ['completed','rejected','cancelled'].includes(data.data.state)) {
        info.value = tr('bn_' + data.data.state) + ' · ' + row.amount + ' ' + row.asset + ' · ' + row.chain
      }
    }
  } catch(e) { error.value = failure(e) }
  finally {
    if (action === 'save') Object.assign(keys,{key:'',secret:''})
    if (!['list','balance'].includes(action)) {
      if (action !== 'lookup') {
        suffix.value = amount.value = ''
        ack.value = false
      }
      if (action === 'save' || action === 'confirm') { id.value = available.value = ''; networks.value = [] }
      if (props.configured || (action === 'save' && !error.value)) await history()
    }
    busy.value = false
  }
}
let usedInitial=false
watch([entries,loaded,busy], async ()=>{
  const row=props.initial
  if(!row || usedInitial || active.value || !loaded.value || busy.value || !entries.value.length) return
  usedInitial=true
  if(!entries.value.some(e=>e.id===row.id && e.anysh)) { error.value=tr('routeChanged');return }
  await run('balance')
  if(symbol.value!==row.asset)return
  id.value=row.id
  if(!route.value){id.value='';error.value ||= tr('routeChanged')}
})
let timer:ReturnType<typeof setInterval>
onMounted(() => {
  if (props.configured) void run('list')
  timer = setInterval(() => {
    const row = active.value
    if (document.hidden || !props.configured) return
    if (!row) {
      if (orders.value.some(o => o.state === 'completed' && !['received','exchange_only','failed','mismatch'].includes(o.receipt_state || ''))) void run('list')
      return
    }
    if (row.state !== 'ready') void run('lookup')
    else if (Date.parse(row.expires) <= Date.now()) void run('list')
  }, 30000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm">
    <template v-if="configured">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="text-base font-semibold">{{ tr(active?.state === 'ready' ? 'bnCheck' : 'bnStart') }}</h3>
        <Button size="sm" variant="outline" :disabled="busy" @click="run('list')">{{ tr('bnRefresh') }}</Button>
      </div>
      <WithdrawalBook v-if="!active" :key="bookVersion" :base="book" :coin="symbol" :locked="busy || !!active" @loaded="entries = $event" />
      <div v-if="priorOrder" role="alert" class="flex flex-wrap items-center gap-3 rounded-lg border p-3">
          {{ tr('priorOrder') }}
          <Button variant="outline" :disabled="busy" @click="emit('leave')">{{ tr('reviewPrior') }}</Button>
        </div>
        <div v-else-if="active" class="space-y-3 rounded-lg border bg-muted/30 p-4">
        <p class="break-all font-semibold">{{ tr('bn_' + active.state) }} · {{ active.label }} · {{ active.chain === 'BSC' ? 'BSC (BEP20)' : active.chain }}</p>
        <code class="block break-all">{{ active.address }}</code>
        <p v-if="active.contract" class="break-all text-muted-foreground">{{ tr('evmContract') }} · {{ active.contract }}</p>
        <BinanceWithdrawalAmounts :amount="active.amount" :fee="active.fee" :asset="active.asset" :chain="active.chain"
          :anysh="initial?.anysh || recipient?.anysh" />
        <p class="break-all">{{ tr('bnId') }} · {{ active.remote_id || active.id }}</p>
        <template v-if="active.state === 'ready'">
          <p>{{ tr('bitgetExpires') }} {{ new Date(active.expires).toLocaleString() }}</p>
          <label class="block">{{ tr('bnSuffix') }}
            <Input v-model.trim="suffix" class="mt-1 max-w-48 font-mono" autocomplete="off" maxlength="6" :disabled="busy" />
          </label>
          <label class="flex items-center gap-2"><input v-model="ack" type="checkbox" :disabled="busy" />{{ tr('bnAck') }}</label>
          <div class="flex flex-wrap gap-2">
            <Button variant="outline" :disabled="busy" @click="run('cancel')">{{ tr('bnCancel') }}</Button>
            <Button variant="destructive" :disabled="busy || !canConfirm" @click="run('confirm')">{{ tr('bnConfirm') }}</Button>
          </div>
        </template>
        <template v-else>
          <p>{{ tr('bnPending') }}</p>
          <p v-if="active.receipt_state==='check_failed'" class="text-destructive">{{ tr('walletCheckFailed') }}</p>
          <p v-if="active.receipt_checked_at" class="text-muted-foreground">{{ tr('walletCheckedAt') }} {{ new Date(active.receipt_checked_at).toLocaleString() }}</p>
          <Button variant="outline" :disabled="busy" @click="run('lookup')">{{ tr('bnLookup') }}</Button>
        </template>
      </div>
      <template v-else>
        <form class="flex flex-wrap items-end gap-3" @submit.prevent="run('balance')">
          <label>{{ tr('evmAsset') }}<Input v-model="asset" class="mt-1 uppercase" maxlength="24" :disabled="busy" required /></label>
          <Button variant="outline" type="submit" :disabled="busy || !/^[A-Z0-9]{1,24}$/.test(symbol)">{{ tr('evmFetch') }}</Button>
          <strong v-if="available" class="py-2 tabular-nums">{{ tr('bnFree') }} · {{ available }} {{ symbol }}</strong>
        </form>
        <form class="grid items-end gap-3 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_auto]" @submit.prevent="run('preview')">
          <label class="min-w-0">{{ tr('evmAddress') }} / {{ tr('evmNetwork') }}
            <select v-model="id" class="mt-1 block h-9 w-full rounded-md border bg-background px-2" :disabled="busy || !recipients.length" required>
              <option value="" disabled>{{ tr(recipients.length ? 'evmChoose' : 'addrEmpty') }}</option>
              <option v-for="r in recipients" :key="r.id" :value="r.id">{{ r.anysh ? 'Anysh / ' : '' }}{{ r.label }} · {{ r.chain === 'BSC' ? 'BSC (BEP20)' : r.chain }} · {{ r.address }}</option>
            </select>
          </label>
          <label>{{ tr('bnAmount') }} ({{ symbol }})<Input v-model="amount" class="mt-1" inputmode="decimal" :disabled="busy" required /></label>
          <Button type="submit" :disabled="!loaded || busy || !route || !amount">{{ tr('bnPreview') }}</Button>
        </form>
        <code v-if="recipient" class="block break-all">{{ recipient.address }}</code>
        <template v-if="route">
          <p>{{ tr('bnRange') }} {{ route.minimum }} – {{ route.maximum }} {{ symbol }}</p>
          <BinanceWithdrawalAmounts :amount="amount" :fee="route.fee" :asset="symbol" :chain="route.chain" :anysh="recipient?.anysh" />
        </template>
        <p v-else-if="recipient && available" role="alert">{{ tr('evmEmpty') }}</p>
        <p class="text-muted-foreground">{{ tr('bnHelp') }}</p>
      </template>
    </template>
    <p v-if="error" role="alert" class="break-words text-destructive">{{ error }}</p>
    <p v-if="info" role="status">{{ info }}</p>
    <details v-if="!active" :open="!configured" class="rounded-lg border p-3">
      <summary class="cursor-pointer font-medium">{{ tr(configured ? 'optionsTab' : 'bnKeys') }}</summary>
      <p class="mt-2 text-muted-foreground">{{ tr('bnKeyHelp') }}</p>
      <form class="mt-3 grid items-end gap-3 md:grid-cols-[1fr_1fr_auto]" @submit.prevent="run('save')">
        <label v-for="k in (['key','secret'] as const)" :key="k">{{ tr(k) }}
          <Input v-model="keys[k]" type="password" autocomplete="new-password" required class="mt-1" :disabled="busy || !!active" />
        </label>
        <Button type="submit" :disabled="busy || !!active || !keys.key || !keys.secret">{{ tr('save') }}</Button>
      </form>
    </details>
    <details v-if="orders.length" :open="!active" class="rounded-lg border p-3">
      <summary class="cursor-pointer font-medium">{{ tr('bnHistory') }} · {{ orders.length }}</summary>
      <div v-for="r in orders" :key="r.id" class="mt-3 space-y-1 break-all border-t pt-3">
        <strong>{{ tr('bn_'+r.state) }} {{ r.reject_code }} · {{ tr('bnAmount') }} {{ r.amount }} {{ r.asset }} / {{ r.chain === 'BSC' ? 'BSC (BEP20)' : r.chain }}</strong> · {{ new Date(r.created_at).toLocaleString() }}
        <p>{{ r.label }} · {{ r.address }}</p>
        <p class="text-muted-foreground">{{ tr('bnId') }} · {{ r.remote_id || r.id }}</p>
        <TransferFeedback v-if="r.state === 'completed'" :row="r" :locked="busy" @check="run('lookup',r)" />
      </div>
    </details>
  </section>
</template>
