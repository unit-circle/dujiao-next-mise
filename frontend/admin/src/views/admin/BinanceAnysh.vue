<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

interface Invoice {
  id?: string; order_no?: string; network?: string; requested_amount_usd?: string
  expected_amount_usdt?: string; receive_address?: string; status?: string
  credited_amount_usd?: string; fee_amount_usd?: string; received_amount_usdt?: string
  expires_at?: string; server_time?: string
}
interface Row {
  id: string; state: string; requested: string; network: string; invoice: Invoice
  total: string; fee: string; quote_expires: string; issue?: string
  withdrawal_state: string; withdrawal_id?: string; tx_id?: string
}
interface Config { minimum_amount_usdt: string; networks: {network: string; asset: string}[]; current_order?: Invoice }
const props = defineProps<{base: string}>()
const emit = defineEmits<{setup: []}>()
const { t, te } = useI18n()
const tr = (k: string) => t('funding.' + k)
const endpoint = props.base + '/binance/anysh'
const rows = ref<Row[]>([])
const config = ref<Config>()
const current = computed(() => rows.value.find(r => !['credited', 'closed'].includes(r.state)))
const history = computed(() => rows.value.filter(r => r.id !== current.value?.id))
const busy = ref(false), loaded = ref(false), error = ref(''), configError = ref('')
const amount = ref(''), suffix = ref(''), ack = ref(false), now = ref(Date.now())
const supported = computed(() => config.value?.networks.some(n => n.network === 'BEP20' && n.asset === 'USDT'))
const canPreview = computed(() => current.value && !current.value.withdrawal_state && ['awaiting_payment','ready'].includes(current.value.state))
const canConfirm = computed(() => {
  const r = current.value
  return loaded.value && r?.state === 'ready' && !r.withdrawal_state && ack.value &&
    suffix.value.length === 6 && suffix.value.toLowerCase() === r.invoice.receive_address?.slice(-6).toLowerCase() &&
    Date.parse(r.quote_expires) > now.value
})
const canCancel = computed(() => current.value?.invoice.id && (!current.value.withdrawal_state || current.value.withdrawal_state === 'rejected'))
const note = (key: string) => te('funding.'+key) ? tr(key) : tr('issueUnknown')
const state = (row: Row) => tr('atState_' + row.state)
function reset() { ack.value = false; suffix.value = '' }
watch(() => [current.value?.id,current.value?.total,current.value?.fee,current.value?.quote_expires].join('|'), reset)
async function load() {
  const {data} = await api.get(endpoint)
  if (!Array.isArray(data.data)) throw new Error(tr('refreshFailed'))
  rows.value = data.data; loaded.value = true
}
async function refreshConfig() {
  try { const {data} = await api.get(endpoint+'/config'); config.value = data.data; configError.value = ''; if (!amount.value && config.value?.current_order?.requested_amount_usd) amount.value = config.value.current_order.requested_amount_usd }
  catch (e) {config.value = undefined; configError.value = e instanceof Error ? e.message : tr('refreshFailed')}
}
async function run(action = 'refresh', id?: string) {
  if (busy.value || (action !== 'refresh' && !loaded.value) || (action === 'confirm' && !canConfirm.value)) return
  busy.value = true; error.value = ''
  try {
    if (action !== 'refresh') {
      await api.post(endpoint+'/'+action, action === 'create' ? {amount: amount.value, network: 'BEP20'} :
        {id: id || current.value?.id, suffix: suffix.value, acknowledged: ack.value})
      reset()
    }
  } catch (e) {error.value = e instanceof Error ? e.message : tr('refreshFailed')}
  finally {
    try {await load()} catch {loaded.value = false; reset(); error.value ||= tr('refreshFailed')}
    if (action === 'refresh' || !current.value) await refreshConfig()
    busy.value = false
  }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void run()
  timer = setInterval(() => {now.value = Date.now(); if (!document.hidden && now.value % 30000 < 1000) void run()},1000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm" :aria-label="tr('atTitle')">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="text-lg font-semibold">{{ tr('atTitle') }}</h3>
      <div class="flex gap-2"><Button variant="outline" :disabled="busy" @click="emit('setup')">{{ tr('atSettings') }}</Button><Button variant="outline" :disabled="busy" @click="run()">{{ tr('atRefresh') }}</Button></div>
    </div>
    <p class="rounded-lg bg-muted/50 p-3 leading-6">{{ tr('atHelp') }}</p>
    <p v-if="configError" role="alert" class="text-destructive">{{ configError }}</p>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
    <form v-if="!current" class="space-y-3 rounded-lg border p-4" @submit.prevent="run('create')">
      <p v-if="config?.current_order" class="font-medium">{{ tr('atExisting') }} · {{ config.current_order.order_no }} · {{ config.current_order.expected_amount_usdt }} USDT</p>
      <div class="grid gap-3 sm:grid-cols-2">
        <label>{{ tr('atRequested') }}<Input v-model.trim="amount" class="mt-1" inputmode="decimal" pattern="[0-9]+(\.[0-9]{1,2})?" required :disabled="busy" :aria-label="tr('atRequested')" /></label>
        <label>{{ tr('atNetwork') }}<select class="mt-1 h-9 w-full rounded-md border bg-background px-3" :disabled="busy || !supported"><option value="BEP20">USDT · BSC (BEP20)</option></select></label>
      </div>
      <p v-if="config" class="text-muted-foreground">{{ tr('atMinimum') }} {{ config.minimum_amount_usdt }} USDT</p>
      <Button type="submit" :disabled="busy || !loaded || !supported || !amount">{{ config?.current_order ? tr('atUseExisting') : tr('atCreate') }}</Button>
    </form>
    <article v-if="current" class="space-y-4 rounded-lg border p-4">
      <div class="flex flex-wrap items-center justify-between gap-2"><strong class="break-all">{{ current.invoice.order_no || current.id }}</strong><span class="rounded bg-muted px-2 py-1">{{ state(current) }}</span></div>
      <p v-if="current.issue" role="alert" class="text-destructive">{{ note(current.issue) }}</p>
      <dl class="grid gap-4 rounded-md bg-muted/40 p-3 sm:grid-cols-2 lg:grid-cols-4">
        <div><dt class="text-muted-foreground">{{ tr('atRequested') }}</dt><dd class="mt-1 text-lg tabular-nums">{{ current.requested }} USD</dd></div>
        <div><dt class="text-muted-foreground">{{ tr('atExpected') }}</dt><dd class="mt-1 text-lg font-bold tabular-nums">{{ current.invoice.expected_amount_usdt || '—' }} USDT</dd></div>
        <div><dt class="text-muted-foreground">{{ tr('atNetworkFee') }}</dt><dd class="mt-1 text-lg tabular-nums">{{ current.fee || '—' }} USDT</dd></div>
        <div><dt class="text-muted-foreground">{{ tr('atTotal') }}</dt><dd class="mt-1 text-lg font-bold tabular-nums">{{ current.total || '—' }} USDT</dd></div>
      </dl>
      <p class="text-muted-foreground">{{ tr('atExactNotice') }}</p>
      <dl class="space-y-2 break-all"><div><dt class="text-muted-foreground">{{ tr('atAddress') }}</dt><dd class="font-mono">{{ current.invoice.receive_address || '—' }}</dd></div><div><dt class="text-muted-foreground">{{ tr('atDeadline') }}</dt><dd>{{ current.invoice.expires_at ? new Date(current.invoice.expires_at).toLocaleString() : '—' }} · {{ current.network }}</dd></div></dl>
      <div v-if="current.state==='ready'" class="space-y-3 rounded-md border p-3">
        <label class="block">{{ tr('atSuffix') }}<Input v-model.trim="suffix" maxlength="6" autocomplete="off" class="mt-1 max-w-xs" :aria-label="tr('atSuffix')" :disabled="busy" /></label>
        <label class="flex items-start gap-2"><input v-model="ack" type="checkbox" class="mt-1" :disabled="busy" /><span>{{ tr('atAcknowledge') }}</span></label>
        <Button :disabled="busy || !canConfirm" @click="run('confirm')">{{ tr('atPay') }}</Button>
      </div>
      <div class="flex flex-wrap gap-2">
        <Button v-if="canPreview" :disabled="busy || !loaded" @click="run('preview')">{{ tr('atPreview') }}</Button>
        <Button v-if="current.state==='creating'" variant="outline" :disabled="busy" @click="run('create')">{{ tr('atResume') }}</Button>
        <Button v-if="current.invoice.id" variant="outline" :disabled="busy" @click="run('check')">{{ tr('atCheck') }}</Button>
        <Button v-if="canCancel" variant="outline" :disabled="busy" @click="run('cancel')">{{ tr('atCancel') }}</Button>
      </div>
      <p v-if="current.withdrawal_id || current.tx_id" class="break-all text-xs text-muted-foreground">{{ tr('atWithdrawal') }}: {{ current.withdrawal_id || '—' }}<br />TxID: {{ current.tx_id || '—' }}</p>
    </article>
    <section v-if="history.length" class="space-y-2" :aria-label="tr('atHistory')"><h3 class="font-semibold">{{ tr('atHistory') }}</h3><article v-for="row in history" :key="row.id" class="space-y-2 rounded-md border p-3"><div class="flex flex-wrap items-center gap-2"><strong class="break-all">{{ row.invoice.order_no }}</strong><span>{{ state(row) }}</span><Button variant="outline" size="sm" :disabled="busy" @click="run('check',row.id)">{{ tr('atCheck') }}</Button></div><p>{{ tr('atExpected') }} {{ row.invoice.expected_amount_usdt || '—' }} USDT · {{ tr('atCredited') }} {{ row.invoice.credited_amount_usd || '—' }} USD</p><p class="break-all text-xs text-muted-foreground">TxID: {{ row.tx_id || '—' }}</p></article></section>
  </section>
</template>
