<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { AdminDirectClosure } from '@/api/types'
import { formatMoney } from '@/utils/format'

defineProps<{ closure?: AdminDirectClosure }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="closure" class="mt-1 space-y-0.5 whitespace-normal text-xs leading-5">
    <div class="font-medium text-destructive">{{ t(closure.reason === 'ineligible' ? 'procurement.closure.ineligible' : 'procurement.closure.undelivered') }}</div>
    <div :class="closure.refund_status === 'credited' ? 'text-emerald-700 dark:text-emerald-400' : 'text-amber-700 dark:text-amber-400'">
      {{ t('procurement.closure.' + closure.refund_status) }}
      <span v-if="Number(closure.amount) > 0" class="ml-1 font-mono">{{ formatMoney(closure.amount, closure.currency) }}</span>
    </div>
  </div>
</template>
