<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

import WithdrawalBook, { type Recipient } from './WithdrawalBook.vue'

const props = defineProps<{ startPayout?:boolean; initial?:Recipient; base:string; book:string; configured:boolean; payoutConfigured:boolean; revision:number; wallet:string; exchange:string }>()
const emit = defineEmits<{ leave:[]; saved:[revision:number] }>()
const { t } = useI18n()
const tr = (key:string) => t('funding.' + key)
interface Route { chain:string; contract:string; deposit:boolean; withdraw:boolean; minimum:string; deposit_min:string; fee:string }
interface Report { available:string; asset:string; routes:Route[]; address?:string; matches?:boolean }
interface Draft { chain:string; address:string; asset:string; fee:string; amount:string; contract:string; preview_only:boolean }
const keys = reactive({key:'', secret:'', passphrase:''})
const asset = ref(props.initial?.asset || 'USDT')
const symbol = computed(() => asset.value.trim().toUpperCase())
const report = ref<Report>()
const draft = ref<Draft>()
const chain = ref('')
const amount = ref('')
const outgoing = ref(!!props.startPayout || !!props.initial || props.payoutConfigured)
interface Payout {
  id:string; state:string; asset:string; amount:string; address:string; label:string; chain:string; contract:string
  fee:string; created_at:string; expires:string; checked_at?:string; actual_fee?:string; tx_id?:string; remote_id?:string; code?:string
}
const payouts = ref<Payout[]>([])
const recordError = ref('')
const loaded = ref(false)
const payoutKeys = reactive({key:'', secret:'', passphrase:''})
const suffix = ref('')
const acknowledged = ref(false)
const payoutBase = props.base + '/payout'
const live = computed(() => outgoing.value && props.payoutConfigured)
const freshPreview = ref("")
const active = computed(() => payouts.value.find(p => ['ready','submitting','sent'].includes(p.state)))
const priorOrder = computed(() => !!props.initial && !!active.value && active.value.id !== freshPreview.value)

const confirmable = computed(() => !priorOrder.value && loaded.value && !busy.value && acknowledged.value && active.value?.state === 'ready' &&
  suffix.value.length === 6 && suffix.value.toLowerCase() === active.value.address.slice(-6).toLowerCase())
let epoch = 0
function clearAck(){ suffix.value=''; acknowledged.value=false }
async function reload(){
  const current=++epoch
  try {
    const {data}=await api.get(payoutBase)
    if(current!==epoch)return
    if(!Array.isArray(data.data))throw new Error(tr('refreshFailed'))
    payouts.value=data.data
    loaded.value=true
    recordError.value=''
  } catch(e){
    if(current!==epoch)return
    loaded.value=false
    recordError.value=e instanceof Error ? e.message : tr('refreshFailed')
  }
}
async function payout(mode:'credentials'|'preview'|'confirm'|'cancel'|'lookup'){
  if(busy.value || (mode==='confirm' && !confirmable.value))return
  const revision=props.revision
  const row=active.value
  if(mode!=='credentials' && (!live.value || !loaded.value || (mode==='preview' ? !!row || !target.value || !selected.value : !row)))return
  ++epoch
  busy.value=true
  error.value=''
  try {
    if(mode==='credentials'){
      await api.put(payoutBase+'/credentials',{...payoutKeys,revision})
      emit('saved',revision)
      return
    }
    const body=mode==='preview'
      ? {revision,binding:binding.value,asset:symbol.value,address:target.value,chain:chain.value,amount:amount.value.trim()}
      : mode==='confirm' ? {id:row!.id,acknowledged:acknowledged.value,suffix:suffix.value} : {id:row!.id}
    const result=await api.post(payoutBase+'/'+mode,body)
    if(mode==='preview')freshPreview.value=result?.data?.data?.id || ''
  } catch(e){
    error.value=e instanceof Error ? e.message : tr('refreshFailed')
  } finally {
    clearAck()
    Object.assign(payoutKeys,{key:'',secret:'',passphrase:''})
    if(mode==='confirm'){const issue=error.value;amount.value='';report.value=undefined;error.value=issue}
    if(mode!=='credentials')await reload()
    busy.value=false
  }
}
const busy = ref(false)
const error = ref('')
watch([live,()=>props.revision],()=>{
  ++epoch
  clearAck()
  loaded.value=false
  if(live.value)void reload()
},{immediate:true})
watch(()=>active.value?.id,clearAck)
const timer=setInterval(()=>{if(live.value && !busy.value)void reload()},30000)
onUnmounted(()=>{++epoch; clearInterval(timer)})
const choices = computed(() => report.value?.routes.filter(r => outgoing.value ? r.withdraw : r.deposit) || [])
const selected = computed(() => choices.value.find(r => r.chain === chain.value))
const entries = ref<Recipient[]>([])
const binding = ref('')
const recipients = computed(() => entries.value.filter(r => r.asset === symbol.value && r.chain === chain.value && r.contract === selected.value?.contract))
const walletAllowed = computed(() => !props.initial && !!props.wallet && (!live.value || (symbol.value==='USDT' && chain.value==='Polygon')))
const target = computed(() => binding.value ? recipients.value.find(r => r.id === binding.value)?.address : walletAllowed.value ? props.wallet : '')
watch([symbol,chain,outgoing], () => { binding.value = '' }, {flush:'sync'})
watch([binding,target], () => { amount.value='';clear() }, {flush:'sync'})
let usedInitial=false
watch([entries,loaded], async ()=>{
  const row=props.initial
  if (!row || usedInitial || !live.value || !loaded.value || active.value || !entries.value.length || busy.value) return
  usedInitial=true
  if (!entries.value.some(e=>e.id===row.id && e.anysh)) {error.value=tr('routeChanged');return}
  await run('load')
  if (!live.value || symbol.value!==row.asset) return
  chain.value=row.chain
  if (recipients.value.some(e=>e.id===row.id)) binding.value=row.id
  else {chain.value='';error.value ||= tr('routeChanged')}
})
function clear() {
  draft.value = undefined
  error.value = ''
  if (report.value) report.value.address = undefined
}
function chooseDefault() {
  clear()
  amount.value = ''
  const preferred = outgoing.value ? 'Polygon' : 'Plasma'
  chain.value = choices.value.find(r => r.chain.toLowerCase() === preferred.toLowerCase())?.chain || ''
}
watch([symbol, () => props.revision, () => props.exchange, () => props.wallet], () => {
  report.value = undefined
  chooseDefault()
}, {flush:'sync'})
watch(outgoing, () => {
  if(props.payoutConfigured) report.value=undefined
  chooseDefault()
}, {flush:'sync'})
watch([amount, chain], clear, {flush:'sync'})
async function run(mode:'save'|'load'|'address'|'preview') {
  if (busy.value) return
  clear()
  const revision = props.revision
  busy.value = true
  try {
    if (mode === 'save') {
      await api.put(props.base + '/credentials', {...keys, revision})
      emit('saved', revision)
      return
    }
    if (mode === 'preview') {
      if (live.value) return
      if (!outgoing.value || !selected.value || !target.value) return
      const {data} = await api.post(props.base + '/preview', {asset:symbol.value, chain:chain.value, amount:amount.value.trim(), address:target.value, binding:binding.value, revision})
      if (props.revision === revision && data.data.preview_only) draft.value = data.data
      return
    }
    const q = new URLSearchParams({asset:symbol.value})
    if (mode === 'address') q.set('chain',chain.value)
    else report.value = undefined
    const {data} = await api.get((live.value ? payoutBase : props.base) + '?' + q.toString())
    if (props.revision !== revision) return
    report.value = data.data
    if (mode === 'load') chooseDefault()
  } catch (e) {
    error.value = e instanceof Error ? e.message : tr('refreshFailed')
  } finally {
    if (mode === 'save') Object.assign(keys,{key:'',secret:'',passphrase:''})
    busy.value = false
  }
}
</script>

<template>
  <section class="space-y-4 text-sm">
    <div class="flex flex-wrap gap-2">
      <Button v-for="out in [false,true]" :key="String(out)" :variant="outgoing===out?'default':'outline'" :aria-pressed="outgoing===out" :disabled="busy" @click="outgoing=out">{{ tr(out?'payoutTab':'exchangeIn') }}</Button>
    </div>
    <WithdrawalBook v-if="outgoing && !active" :base="book" :coin="symbol" :locked="busy" @loaded="entries = $event" />
    <template v-if="configured || outgoing">
      <template v-if="outgoing">
        <details :open="!payoutConfigured" class="rounded-lg border p-3">
          <summary class="cursor-pointer font-medium">{{ tr(payoutConfigured?'payoutReplace':'payoutSetup') }}</summary>
          <p class="mt-2 text-muted-foreground">{{ tr('payoutKeys') }}</p>
          <form class="mt-3 grid gap-3 md:grid-cols-3" @submit.prevent="payout('credentials')">
            <label v-for="k in (['key','secret','passphrase'] as const)" :key="k">{{ tr(k) }}
              <Input v-model="payoutKeys[k]" type="password" autocomplete="new-password" required :disabled="busy || !!active" />
            </label>
            <Button class="justify-self-start" :disabled="busy || !!active" type="submit">{{ tr('save') }}</Button>
          </form>
        </details>
        <p v-if="live || configured" class="text-muted-foreground">{{ tr(live?'payoutHelp':'draftOnly') }}</p>
        <p v-if="recordError" role="alert" class="text-destructive">{{ recordError }}</p>
        <div v-if="priorOrder" role="alert" class="flex flex-wrap items-center gap-3 rounded-lg border p-3">
          {{ tr('priorOrder') }}
          <Button variant="outline" :disabled="busy" @click="emit('leave')">{{ tr('reviewPrior') }}</Button>
        </div>
        <div v-else-if="active" class="space-y-2 rounded-lg border p-4" aria-live="polite">
          <strong>{{ tr('payout_'+active.state) }} · {{ active.amount }} {{ active.asset }} · {{ active.chain }}</strong>
          <p class="break-all">{{ active.label }} · {{ active.address }}</p>
          <p v-if="active.contract" class="break-all">{{ tr('evmContract') }} · {{ active.contract }}</p>
          <p>{{ tr('networkFee') }} {{ active.fee }} {{ active.asset }}</p>
          <p class="break-all">{{ tr('receiptRef') }} · {{ active.id }}</p>
          <template v-if="active.state==='ready'">
            <p>{{ tr('bitgetExpires') }} {{ new Date(active.expires).toLocaleString() }}</p>
            <label class="block max-w-xs">{{ tr('bnSuffix') }}<Input v-model="suffix" autocomplete="off" maxlength="6" :disabled="busy" /></label>
            <label class="flex items-center gap-2"><input type="checkbox" v-model="acknowledged" :disabled="busy" />{{ tr('payoutAck') }}</label>
            <div class="flex flex-wrap gap-2">
              <Button :disabled="!confirmable" @click="payout('confirm')">{{ tr('payoutConfirm') }}</Button>
              <Button variant="outline" :disabled="busy" @click="payout('cancel')">{{ tr('bnCancel') }}</Button>
            </div>
          </template>
          <template v-else>
            <p v-if="active.remote_id">{{ tr('bnId') }} · {{ active.remote_id }}</p>
            <p v-if="active.code">Bitget · {{ active.code }}</p>
            <p>{{ tr('bnPending') }}</p>
            <Button variant="outline" :disabled="busy || !loaded" @click="payout('lookup')">{{ tr('payoutLookup') }}</Button>
          </template>
        </div>
      </template>
      <template v-if="(live && !active) || (!live && configured)">
      <form class="flex flex-wrap items-end gap-3" @submit.prevent="run('load')">
        <label>{{ tr('evmAsset') }}<Input v-model="asset" class="uppercase" required maxlength="24" :disabled="busy" /></label>
        <Button type="submit" variant="outline" :disabled="busy">{{ tr('exchangeFetch') }}</Button>
        <strong v-if="report" class="py-2">{{ tr('exchangeAvailable') }} · {{ report.available }} {{ report.asset }}</strong>
      </form>
      <div v-if="report" class="space-y-3">
        <label>{{ tr('evmNetwork') }}
          <select v-model="chain" :disabled="busy" class="ml-2 rounded-md border bg-background p-2">
            <option disabled value="">{{ tr('evmChoose') }}</option>
            <option v-for="r in choices" :key="r.chain" :value="r.chain">{{ r.chain }}</option>
          </select>
        </label>
        <p v-if="selected?.contract" class="break-all">{{ tr('evmContract') }} · {{ selected.contract }}</p>
        <template v-if="outgoing">
          <label class="block max-w-xl">{{ tr('evmAddress') }}
            <select v-model="binding" :disabled="busy" class="mt-1 block h-9 w-full rounded-md border bg-background px-2">
              <option value="" :disabled="!walletAllowed">{{ walletAllowed ? 'Bitget Wallet' : tr('evmChoose') }}</option>
              <option v-for="r in recipients" :key="r.id" :value="r.id">{{ r.anysh ? 'Anysh / ' : '' }}{{ r.label }} · {{ r.address }}</option>
            </select>
          </label>
          <code class="block break-all">{{ target || '—' }}</code>
          <p v-if="selected">{{ tr('exchangeMin') }} {{ selected.minimum }} {{ symbol }} · {{ tr('networkFee') }} {{ selected.fee }} {{ symbol }}</p>
          <form class="flex flex-wrap items-end gap-3" @submit.prevent="live ? payout('preview') : run('preview')">
            <label>{{ tr('exchangeAmount') }}<Input v-model="amount" inputmode="decimal" :disabled="busy" required /></label>
            <Button type="submit" :disabled="busy || !target || !selected || !amount || (live && !loaded)">{{ tr('exchangeOut') }}</Button>
          </form>
          <div v-if="draft" class="space-y-1 rounded-lg border p-4" role="status">
            <strong>Bitget · {{ draft.amount }} {{ draft.asset }} · {{ draft.chain }}</strong>
            <p class="break-all">{{ draft.address }}</p>
            <p v-if="draft.contract" class="break-all">{{ tr('evmContract') }} · {{ draft.contract }}</p>
            <p>{{ tr('networkFee') }} {{ draft.fee }} {{ draft.asset }} · {{ tr('draftOnly') }}</p>
          </div>
        </template>
        <template v-else>
          <p v-if="selected">{{ tr('exchangeMin') }} {{ selected.deposit_min }} {{ symbol }}</p>
          <Button :disabled="busy || !selected" @click="run('address')">{{ tr('exchangeVerify') }}</Button>
          <p v-if="report.address" class="break-all" :class="{'text-destructive':!report.matches}" role="status">
            {{ tr(report.matches?'addressMatch':'addressMismatch') }} · {{ report.address }}
          </p>
        </template>
      </div>
      </template>
      <div v-if="live" class="space-y-2 border-t pt-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <strong>{{ tr('payoutHistory') }}</strong>
          <Button variant="outline" :disabled="busy" @click="reload">{{ tr('bnRefresh') }}</Button>
        </div>
        <div v-for="o in payouts.filter(r=>r.id!==active?.id)" :key="o.id" class="space-y-1 break-all border-b py-2">
          <p>{{ new Date(o.created_at).toLocaleString() }} · <strong>{{ o.amount }} {{ o.asset }} · {{ tr('payout_'+o.state) }}</strong> {{ o.code }}</p>
          <p>{{ o.chain }} · {{ o.label }} · {{ o.address }}</p>
          <p>{{ tr('receiptRef') }} · {{ o.id }}</p>
          <p v-if="o.remote_id">{{ tr('bnId') }} · {{ o.remote_id }}</p>
          <p v-if="o.actual_fee">{{ tr('receiptBNFee') }} {{ o.actual_fee }} {{ o.asset }}</p>
          <p v-if="o.tx_id">{{ tr('walletTxId') }} · {{ o.tx_id }}</p>
          <p v-if="o.checked_at" class="text-muted-foreground">{{ tr('walletCheckedAt') }} {{ new Date(o.checked_at).toLocaleString() }}</p>
        </div>
      </div>
    </template>
    <details v-if="!outgoing" :open="!configured && !outgoing" class="rounded-lg border p-3">
      <summary class="cursor-pointer">{{ tr(configured ? 'exchangeReplace' : 'exchangeKeys') }}</summary>
      <p class="mt-2 text-muted-foreground">{{ tr('exchangeRead') }}</p>
      <form class="mt-3 grid gap-3 md:grid-cols-3" @submit.prevent="run('save')">
        <label v-for="k in (['key','secret','passphrase'] as const)" :key="k">{{ tr(k) }}
          <Input v-model="keys[k]" type="password" autocomplete="new-password" required :disabled="busy" />
        </label>
        <Button class="justify-self-start" :disabled="busy || !keys.key || !keys.secret || !keys.passphrase" type="submit">{{ tr('save') }}</Button>
      </form>
    </details>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
  </section>
</template>
