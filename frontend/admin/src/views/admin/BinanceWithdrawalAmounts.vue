<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{ amount: string; fee: string; asset: string; chain: string; anysh?: boolean }>()
const { t } = useI18n()
const network = computed(() => props.chain === 'BSC' ? 'BSC (BEP20)' : props.chain)

// Keep the same 18 decimal places as the manual withdrawal API.
function units(text: string) {
  if (!/^(?:\d+\.?\d*|\.\d+)$/.test(text) || text.length > 40) return null
  const [whole, fraction = ''] = text.split('.')
  if (fraction.length > 18) return null
  return BigInt(whole + fraction.padEnd(18, '0'))
}
const net = computed(() => {
  const gross = units(props.amount.trim())
  const fee = units(props.fee)
  if (gross === null || fee === null) return null
  if (gross <= fee) return ''
  const digits = (gross - fee).toString().padStart(19, '0')
  const fraction = digits.slice(-18).replace(/0+$/, '')
  return digits.slice(0, -18) + (fraction ? '.' + fraction : '')
})
</script>

<template>
  <div class="space-y-2">
    <dl class="grid gap-3 rounded-lg border bg-background p-3 tabular-nums sm:grid-cols-3" aria-live="polite">
      <div>
        <dt class="text-muted-foreground">{{ t('funding.bnGross') }}</dt>
        <dd class="break-all text-lg font-semibold">{{ net === null ? '—' : amount.trim() }} {{ asset }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">{{ t('funding.bnFee', { network }) }}</dt>
        <dd class="break-all text-lg font-semibold">{{ fee }} {{ asset }}</dd>
      </div>
      <div>
        <dt class="text-muted-foreground">{{ t('funding.bnNet') }}</dt>
        <dd class="break-all text-lg font-semibold text-primary">{{ net || '—' }} {{ asset }}</dd>
      </div>
    </dl>
    <p v-if="net === ''" role="alert" class="text-destructive">{{ t('funding.bnFeeTooHigh') }}</p>
    <p class="text-muted-foreground">{{ t('funding.bnFeeHint') }}</p>
    <p v-if="anysh" class="text-muted-foreground">{{ t('funding.bnAnyshMin') }}</p>
  </div>
</template>
