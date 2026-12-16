<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'

export interface Feedback {
  state: string
  asset?: string
  to_exchange?: boolean
  receipt_state?: string
  receipt_checked_at?: string | null
  received_at?: string | null
  received_amount?: string
  tx_id?: string
  actual_fee?: string
}
const props = defineProps<{ row:Feedback; locked:boolean; wallet?:boolean; walletConfigured?:boolean }>()
const emit = defineEmits<{ check:[] }>()
const { t } = useI18n()
const tr = (key:string) => t('funding.' + key)
const chainOnly = computed(() => !props.wallet && !props.row.to_exchange)
const received = computed(() => props.row.receipt_state === 'received')
const status = computed(() => {
  const r = props.row
  switch (r.receipt_state) {
    case 'received': return chainOnly.value ? 'receiptMatch' : 'walletReceived'
    case 'mismatch': return 'walletMismatch'
    case 'check_failed': return 'walletCheckFailed'
    case 'exchange_only': return 'receiptOnly'
    case 'failed': return r.to_exchange ? 'receiptDepositFail' : 'walletTransferFailed'
    case 'unconfigured': return r.to_exchange ? 'receiptExchangeKey' : props.walletConfigured ? 'walletAwaitingCheck' : 'walletUnconfigured'
  }
  if (props.wallet && !props.walletConfigured) return 'walletUnconfigured'
  if (!r.tx_id) return props.wallet ? 'walletAwaitingHash' : 'receiptWait'
  return r.to_exchange ? 'depositPending' : 'walletAwaitingConfirmation'
})
</script>

<template>
  <div class="space-y-2 rounded-md bg-muted/40 p-3 text-sm" aria-live="polite">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <p class="font-medium">
        {{ tr(row.to_exchange ? 'exchange' : wallet ? 'walletReceipt' : 'receiptDest') }} ·
        <span :class="received ? 'text-emerald-700 dark:text-emerald-400' : ['failed','mismatch','check_failed'].includes(row.receipt_state || '') ? 'text-destructive' : ''">{{ tr(status) }}</span>
      </p>
      <Button v-if="!received" variant="outline" size="sm" :disabled="locked || (wallet && !walletConfigured)" @click="emit('check')">
        {{ tr(wallet ? 'walletCheck' : 'receiptReview') }}
      </Button>
    </div>
    <p v-if="row.tx_id" class="break-all">{{ tr('walletTxId') }} <code>{{ row.tx_id }}</code></p>
    <p v-if="row.actual_fee">{{ tr('receiptBNFee') }} {{ row.actual_fee }} {{ row.asset }}</p>
    <p v-if="received && row.received_amount">{{ tr(chainOnly ? 'receiptChainAmount' : 'walletActual') }} {{ row.received_amount }} {{ row.asset || 'USDT' }}</p>
    <p v-if="received && row.received_at">{{ tr(chainOnly ? 'receiptChainAt' : row.to_exchange ? 'receiptEntryAt' : 'walletReceivedAt') }} {{ new Date(row.received_at).toLocaleString() }}</p>
    <p v-if="row.receipt_checked_at" class="text-xs text-muted-foreground">{{ tr('walletCheckedAt') }} {{ new Date(row.receipt_checked_at).toLocaleString() }}</p>
  </div>
</template>
