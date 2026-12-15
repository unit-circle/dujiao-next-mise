<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessageSquareText, ArrowRight } from 'lucide-vue-next'
import { smsOrderMode } from '../utils/smsReceive'
const props = defineProps<{ order: any }>()
const { t } = useI18n()
const numberID = computed(() => props.order?.service_kind === 'smspool' ? props.order.service_reference : '')
const mode = computed(() => smsOrderMode(props.order))
const paid = computed(() => ['paid', 'fulfilling', 'delivered', 'completed', 'partially_delivered'].includes(props.order?.status))
</script>

<template>
  <section v-if="numberID" class="mb-5 rounded-xl border border-primary/20 bg-primary/5 p-5"><h2 class="font-semibold">{{ t('smsPool.title') }}</h2><RouterLink :to="{ path: '/sms', query: { number_id: numberID } }" class="mt-3 inline-flex items-center gap-2 rounded-lg bg-primary px-4 py-2.5 text-sm text-primary-foreground">{{ t('smsPool.openDelivery') }}<ArrowRight class="h-4 w-4" /></RouterLink></section>
  <section v-else-if="mode" class="mb-5 flex flex-wrap items-center justify-between gap-4 rounded-xl border border-primary/20 bg-primary/5 p-5">
    <div class="flex items-start gap-3"><MessageSquareText class="mt-0.5 h-5 w-5 shrink-0 text-primary" /><div><h2 class="font-semibold">{{ t('smsReceive.title') }}</h2><p class="mt-1 text-sm text-muted-foreground">{{ t(paid ? 'smsReceive.orderReady' : 'smsReceive.orderPending') }}</p></div></div>
    <RouterLink v-if="paid" :to="{ path: '/sms', query: { order_id: String(order.id) } }" class="inline-flex items-center gap-2 rounded-lg bg-primary px-4 py-2.5 text-sm font-semibold text-primary-foreground">{{ t('smsReceive.open') }}<ArrowRight class="h-4 w-4" /></RouterLink>
  </section>
</template>
