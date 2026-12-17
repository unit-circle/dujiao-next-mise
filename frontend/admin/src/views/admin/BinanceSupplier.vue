<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

interface Topup {
  id: string
  source?: string
  chain: string
  binance_chain?: string
  state: string
  usd: string
  net: string
  fee: string
  total: string
  address: string
  expires: string
  created_at: string
  issue?: string
  tx_id?: string
  withdrawal_id?: string
}
const chain = 'USDT-BSC'
const network = (row?: Topup) => !row || row.chain === chain ? 'USDT / BSC (BEP20)' : row.chain
const props = defineProps<{ base: string }>()
const { t, te } = useI18n()
const tr = (k: string) => t('funding.' + k)
const orders = ref<Topup[]>([])
const pool = ref<string[]>([])
const active = computed(() => orders.value.find(o => ['preparing','ready','blocked','submitting','sent'].includes(o.state)))
const current = computed(() => active.value?.source === 'binance' ? active.value : undefined)
const history = computed(() => orders.value.filter(o => o.source === 'binance' && o.id !== current.value?.id))
const busy = ref(false)
const loaded = ref(false)
const error = ref('')
const usd = ref('')
const suffix = ref('')
const ack = ref(false)
const canConfirm = computed(() => {
  const row = current.value
  return row?.state === 'ready' && row.chain === chain && row.binance_chain === 'BSC' && row.address.length === 42 && ack.value &&
    suffix.value.toLowerCase() === row.address.slice(-6).toLowerCase() &&
    Date.parse(row.expires) > Date.now() + 60000
})

function status(row: Topup) {
  if (row.state === 'sent' && row.tx_id) return tr('bnWaiting')
  return tr(['submitting','sent','ready'].includes(row.state) ? 'bn_' + row.state : row.state)
}
function issue(code: string) {
  if (code === 'supplier_unlisted') return tr('bnOutside')
  return te('funding.' + code) ? tr(code) : tr('issueUnknown')
}
function resetConfirmation() {
  suffix.value = ''
  ack.value = false
}
watch(() => current.value?.id, resetConfirmation)

async function run(action: 'refresh' | 'preview' | 'confirm' | 'cancel' | 'lookup') {
  if (busy.value || (action !== 'refresh' && !loaded.value)) return
  const row = current.value
  if (action === 'confirm' && !canConfirm.value) return
  if (action === 'preview' && (active.value || !usd.value || !pool.value.length)) return
  busy.value = true
  error.value = ''
  try {
    if (action !== 'refresh') {
      const body = action === 'preview' ? { usd: usd.value, chain } : action === 'confirm'
        ? { id: row?.id, chain, suffix: suffix.value, acknowledged: ack.value } : { id: row?.id }
      await api.post(props.base + '/binance/supplier/' + action, body)
      if (action === 'preview') usd.value = ''
    }
  } catch (e) {
    error.value = e instanceof Error ? e.message : tr('refreshFailed')
  } finally {
    if (action !== 'refresh') resetConfirmation()
    try {
      const { data } = await api.get(props.base)
      const { settings, orders: rows } = data.data
      pool.value = [settings.address, ...(settings.extra_addresses || [])].filter(Boolean)
      orders.value = rows || []
      loaded.value = true
    } catch {
      loaded.value = false
      resetConfirmation()
      error.value ||= tr('refreshFailed')
    }
    busy.value = false
  }
}
let timer: ReturnType<typeof setInterval>
onMounted(() => {
  void run('refresh')
  timer = setInterval(() => {
    if (!document.hidden && active.value && !error.value) void run('refresh')
  }, 30000)
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="text-base font-semibold">{{ tr('bnTab') }} → {{ tr('supplierManual') }} · {{ network(current) }}</h3>
      <Button size="sm" variant="outline" :disabled="busy" @click="run('refresh')">{{ tr('bnRefresh') }}</Button>
    </div>
    <details class="rounded-lg border p-3">
      <summary class="cursor-pointer font-medium">{{ tr('supplierPool') }} · {{ pool.length }}/10</summary>
      <ol class="mt-2 list-inside list-decimal space-y-1 break-all font-mono">
        <li v-for="address in pool" :key="address">{{ address }}</li>
      </ol>
    </details>
    <p class="text-muted-foreground">{{ tr('bnSupplierHelp') }}</p>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
    <div v-if="current" class="space-y-3 rounded-lg border p-4" aria-live="polite">
      <strong class="block">{{ status(current) }} · {{ current.usd }} USD</strong>
      <p v-if="current.address" class="space-y-1">
        <span class="block text-muted-foreground">{{ tr('supplierInvoiceAddress') }}</span>
        <code class="block select-all break-all">{{ current.address }}</code>
      </p>
      <div v-if="current.total" class="grid gap-3 rounded-md bg-muted p-3 sm:grid-cols-3">
        <div v-for="(value, label) in {net:current.net, networkFee:current.fee, bnTotal:current.total}" :key="label">
          <p class="text-muted-foreground">{{ tr(label) }}</p>
          <strong class="tabular-nums">{{ value }} USDT</strong>
        </div>
      </div>
      <p v-if="current.issue" role="alert">{{ issue(current.issue) }}</p>
      <p v-if="current.state === 'ready' && (current.chain !== chain || current.binance_chain !== 'BSC')" role="alert">{{ tr('bn_changed') }}</p>
      <template v-else-if="current.state === 'ready'">
        <p>{{ tr('expires') }} · {{ new Date(current.expires).toLocaleString() }}</p>
        <label class="block">{{ tr('bnSuffix') }}
          <Input v-model="suffix" class="mt-1 max-w-44" maxlength="6" autocomplete="off" :disabled="busy" />
        </label>
        <label class="flex items-center gap-2"><input v-model="ack" type="checkbox" :disabled="busy" />{{ tr('bnAck') }}</label>
      </template>
      <template v-if="['submitting','sent'].includes(current.state)">
        <p class="break-all">{{ tr('bnId') }} · {{ current.withdrawal_id || current.id }}</p>
        <p v-if="current.tx_id" class="break-all">TxID · {{ current.tx_id }}</p>
        <p>{{ tr('bnPending') }}</p>
        <Button variant="outline" :disabled="busy || !loaded" @click="run('lookup')">{{ tr('bnLookup') }}</Button>
      </template>
      <div v-else class="flex flex-wrap gap-2">
        <Button v-if="current.state === 'ready'" :disabled="busy || !loaded || !canConfirm" @click="run('confirm')">{{ tr('bnConfirm') }}</Button>
        <Button variant="outline" :disabled="busy || !loaded" @click="run('cancel')">{{ tr('cancel') }}</Button>
      </div>
    </div>
    <p v-else-if="active" role="status">{{ tr('okxInProgress') }}</p>
    <form v-else class="flex flex-wrap items-end gap-3" @submit.prevent="run('preview')">
      <label>{{ tr('amount') }}
        <Input v-model="usd" class="mt-1" inputmode="decimal" required :disabled="busy" />
      </label>
      <Button type="submit" :disabled="busy || !loaded || !pool.length || !usd">{{ tr('preview') }}</Button>
    </form>
    <div v-if="history.length" class="space-y-3">
      <h3 class="font-semibold">{{ tr('history') }}</h3>
      <details v-for="row in history" :key="row.id" class="space-y-1 break-all border-t pt-2">
        <summary class="cursor-pointer">{{ new Date(row.created_at).toLocaleString() }} · {{ row.usd }} USD · {{ status(row) }}</summary>
        <p>{{ network(row) }} · {{ row.address }}</p>
        <p v-if="row.total">{{ tr('net') }} {{ row.net }} USDT · {{ tr('networkFee') }} {{ row.fee }} USDT</p>
        <p>{{ tr('bnId') }} · {{ row.withdrawal_id || row.id }}</p>
        <p v-if="row.tx_id">TxID · {{ row.tx_id }}</p>
        <p v-if="row.issue">{{ issue(row.issue) }}</p>
      </details>
    </div>
  </section>
</template>
