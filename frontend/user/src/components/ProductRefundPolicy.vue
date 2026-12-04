<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ShieldCheck } from 'lucide-vue-next'
import { productRefundKind } from '../utils/afterSales'
const props = defineProps<{ product: any }>()
const { t } = useI18n()
const kind = computed(() => productRefundKind(props.product))
</script>

<template>
  <section v-if="kind !== 'unsupported'" class="product-refund-policy" data-testid="product-refund-policy">
    <h2><ShieldCheck :size="18" />{{ t('afterSales.policyTitle') }}</h2>
    <p>{{ t(`afterSales.policy.${kind}`) }}</p>
    <p>{{ t('afterSales.policy.review') }}</p>
    <p>{{ t('afterSales.policy.cash') }}</p>
  </section>
</template>

<style scoped>
.product-refund-policy{margin-top:22px;padding:18px;border:1px solid var(--ui-border,#e2e8f0);border-radius:12px;background:var(--ui-bg-muted,#f8fafc);font-size:13px;line-height:1.8;color:var(--ui-text-muted,#64748b)}.product-refund-policy h2{display:flex;align-items:center;gap:8px;font-size:14px;font-weight:650;color:var(--ui-text-primary,#1e293b);margin-bottom:7px}.product-refund-policy h2 svg{color:var(--ui-accent,#1971c2)}.product-refund-policy p+p{margin-top:6px}
</style>
