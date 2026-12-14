<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

const props = defineProps<{
  base: string
  configured: boolean
  walletConfigured: boolean
  address: string
  addressSaved: boolean
  formatIssue: (issue: string) => string
}>()
const emit = defineEmits<{ balanceChange: [] }>()
const { t } = useI18n()
const tr = (key: string) => t('funding.' + key)

interface Withdrawal {
  id: string
  state: string
  net: string
  fee: string
  total: string
  chain: string
  address: string
  issue?: string
  withdrawal_id?: string
  tx_id?: string
  receipt_state?: string
  received_amount?: string
  received_at?: string | null
  receipt_checked_at?: string | null
  expires: string
  created_at: string
}
const stateLabels: Record<string, string> = {
  ready: 'bitgetReady', sent: 'bitgetSent', completed: 'okxTransferred', expired: 'bitgetExpired',
}
const label = (state: string) => tr(stateLabels[state] || state)
const receiptLabels: Record<string, string> = {
  received: 'walletReceived', mismatch: 'walletMismatch', failed: 'walletTransferFailed',
  unconfigured: 'walletUnconfigured', check_failed: 'walletCheckFailed',
}
function receiptLabel(row: Withdrawal) {
  if (row.receipt_state === 'unconfigured' && props.walletConfigured) return tr('walletAwaitingCheck')
  if (!row.receipt_state || row.receipt_state === 'pending') {
    if (!props.walletConfigured) return tr('walletUnconfigured')
    return tr(row.tx_id ? 'walletAwaitingConfirmation' : 'walletAwaitingHash')
  }
  return tr(receiptLabels[row.receipt_state] || 'walletCheckUnknown')
}
const amount = ref('')
const active = ref<Withdrawal | null>(null)
const history = ref<Withdrawal[]>([])
const busy = ref(false)
const loaded = ref(false)
const message = ref('')
const loadError = ref('')
const canPreview = computed(() => loaded.value && !busy.value && props.configured && props.addressSaved
  && !active.value && !!amount.value.trim())
const canConfirm = computed(() => loaded.value && !busy.value && props.configured && props.addressSaved
  && active.value?.state === 'ready' && active.value.address.toLowerCase() === props.address.toLowerCase())
const past = computed(() => history.value.filter(row => row.id !== active.value?.id))

let readSequence = 0
async function load() {
  const sequence = ++readSequence
  try {
    const { data } = await api.get(props.base)
    if (sequence !== readSequence) return
    active.value = data.data.active ?? null
    history.value = data.data.orders ?? []
    loaded.value = true
    loadError.value = ''
  } catch (err) {
    if (sequence !== readSequence) return
    loaded.value = false
    loadError.value = err instanceof Error ? err.message : tr('refreshFailed')
  }
}

async function refreshView() {
  if (!busy.value) await load()
}
defineExpose({ refreshView })

async function act(action: 'preview' | 'confirm' | 'cancel' | 'lookup', order = active.value) {
  if (busy.value || !loaded.value) return
  if (action === 'preview' && !canPreview.value) return
  if (action === 'confirm' && !canConfirm.value) return
  if (action !== 'preview' && !order) return
  busy.value = true
  message.value = ''
  try {
    const body = action === 'preview' ? { id: crypto.randomUUID(), amount: amount.value.trim() } : { id: order!.id }
    await api.post(props.base + '/' + action, body)
  } catch (err) {
    message.value = err instanceof Error ? err.message : tr('refreshFailed')
  } finally {
    await load()
    if (action === 'confirm' || action === 'lookup') emit('balanceChange')
    busy.value = false
  }
}
onMounted(load)
</script>

<template>
  <section class="space-y-3" :aria-label="tr('bitgetManual')">
    <h3 class="font-semibold">{{ tr('bitgetManual') }}</h3>
    <p v-if="!configured" class="text-sm text-muted-foreground">{{ tr('unconfigured') }}</p>
    <p v-if="!addressSaved" class="text-sm text-muted-foreground">{{ tr('useSavedBitget') }}</p>
    <form class="flex flex-wrap items-end gap-2" @submit.prevent="act('preview')">
      <label class="text-sm">{{ tr('bitgetAmount') }}
        <Input v-model="amount" inputmode="decimal" required />
      </label>
      <Button type="submit" :disabled="!canPreview">{{ tr('bitgetPreview') }}</Button>
    </form>
    <p v-if="loadError" role="alert">
      {{ loadError }}
      <Button variant="outline" size="sm" :disabled="busy" @click="load">{{ tr('bitgetReload') }}</Button>
    </p>
    <div v-if="active" class="space-y-2 rounded-lg border p-4" aria-live="polite">
      <strong>{{ label(active.state) }}</strong>
      <p>{{ tr('bitgetNet') }} {{ active.net }} USDT · {{ tr('fee') }} {{ active.fee }} USDT</p>
      <p>{{ tr('bitgetTotal') }} {{ active.total }} USDT</p>
      <p class="break-all text-sm">{{ active.chain }} · <code>{{ active.address }}</code></p>
      <p v-if="active.withdrawal_id">{{ tr('receipt') }} <code>{{ active.withdrawal_id }}</code></p>
      <p v-if="active.tx_id" class="break-all text-sm">{{ tr('walletTxId') }} <code>{{ active.tx_id }}</code></p>
      <p v-if="active.issue" role="status">{{ formatIssue(active.issue) }}</p>
      <template v-if="active.state === 'ready'">
        <p>{{ tr('bitgetExpires') }} {{ new Date(active.expires).toLocaleString() }}</p>
        <Button :disabled="!canConfirm" @click="act('confirm')">{{ tr('bitgetConfirm') }}</Button>
      </template>
      <Button v-if="['ready', 'blocked'].includes(active.state)" variant="outline" :disabled="busy || !loaded" @click="act('cancel')">{{ tr('bitgetCancel') }}</Button>
      <Button v-if="['submitting', 'sent'].includes(active.state)" variant="outline" :disabled="busy || !loaded" @click="act('lookup')">{{ tr('lookup') }}</Button>
    </div>
    <p v-if="message" role="alert">{{ message }}</p>
    <div v-if="past.length" class="space-y-2 border-t pt-4">
      <h3 class="font-semibold">{{ tr('bitgetHistory') }}</h3>
      <div v-for="row in past" :key="row.id" class="space-y-1 border-b py-2 text-sm">
        <p>{{ new Date(row.created_at).toLocaleString() }} · {{ tr('bitgetNet') }} {{ row.net }} USDT · {{ label(row.state) }}</p>
        <p class="break-all">{{ row.chain }} · {{ row.address }}</p>
        <p v-if="row.withdrawal_id">{{ tr('receipt') }} <code>{{ row.withdrawal_id }}</code></p>
        <p v-if="row.issue">{{ formatIssue(row.issue) }}</p>
        <template v-if="row.state === 'completed'">
          <p class="font-medium">{{ tr('walletReceipt') }} · {{ receiptLabel(row) }}</p>
          <p v-if="row.tx_id" class="break-all">{{ tr('walletTxId') }} <code>{{ row.tx_id }}</code></p>
          <p v-if="row.receipt_state === 'received' && row.received_amount">{{ tr('walletActual') }} {{ row.received_amount }} USDT</p>
          <p v-if="row.receipt_state === 'received' && row.received_at">{{ tr('walletReceivedAt') }} {{ new Date(row.received_at).toLocaleString() }}</p>
          <p v-if="row.receipt_checked_at" class="text-muted-foreground">{{ tr('walletCheckedAt') }} {{ new Date(row.receipt_checked_at).toLocaleString() }}</p>
          <Button v-if="row.receipt_state !== 'received'" variant="outline" size="sm" :disabled="busy || !loaded || !walletConfigured"
            @click="act('lookup', row)">{{ tr('walletCheck') }}</Button>
        </template>
      </div>
    </div>
  </section>
</template>
