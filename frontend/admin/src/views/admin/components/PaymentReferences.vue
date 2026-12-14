<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminPayment } from '@/api/types'
import OrderReference from './OrderReference.vue'

type References = Pick<AdminPayment, 'provider_type' | 'channel_type' | 'gateway_order_no' | 'provider_ref' | 'alipay_trade_no'>
const props = defineProps<{ payment: References }>()
const { t } = useI18n()

// Only use the verified server projection. A gateway reference can initially
// be a copy of the merchant order number and is never proof of an Alipay ID.
const rows = computed(() => {
  const payment = props.payment
  if (payment.provider_type === 'wallet') return []
  const merchant = payment.gateway_order_no?.trim()
  const provider = payment.provider_ref?.trim()
  const alipay = payment.channel_type === 'alipay'
  const verified = alipay ? payment.alipay_trade_no?.trim() : undefined
  const result = [{ label: 'merchantOrderNo', value: merchant }]
  // Historical official payments may have a platform reference only.
  if (!alipay || payment.provider_type !== 'official' || (provider && provider !== merchant && provider !== verified)) {
    result.push({
      label: payment.provider_type === 'epay' ? 'epayReference' : 'detailProviderRef',
      value: provider === merchant ? undefined : provider,
    })
  }
  if (alipay) result.push({ label: 'alipayTradeNo', value: verified })
  return result
})
</script>

<template>
  <dl v-if="rows.length" class="grid min-w-0 gap-x-4 gap-y-2 text-xs sm:grid-cols-2">
    <div v-for="row in rows" :key="row.label" class="min-w-0">
      <dt class="text-muted-foreground">{{ t('admin.payments.' + row.label) }}</dt>
      <dd class="mt-0.5 flex min-h-6 items-center">
        <OrderReference v-if="row.value" :number="row.value" />
        <span v-else class="text-muted-foreground">{{ t('admin.payments.unavailable') }}</span>
      </dd>
    </div>
  </dl>
</template>
