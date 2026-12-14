<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { orderLeaves } from '../utils/afterSales'
import { useLocalized } from '../composables/useProduct'
import OrderItemDialog from './OrderItemDialog.vue'
import DirectClosureNotice from './DirectClosureNotice.vue'
defineProps<{ order: any }>()
const { t } = useI18n()
const { getLocalizedText } = useLocalized()
const selected = ref('')
</script>
<template>
  <DirectClosureNotice v-if="order.direct_closure" :closure="order.direct_closure" class="mb-5" />
  <template v-else>
    <section class="mb-5 rounded-xl border p-4">
      <h2 class="font-semibold">{{ t('afterSales.title') }}</h2>
      <div class="mt-3 flex flex-wrap gap-2">
        <Button v-for="leaf in orderLeaves(order)" :key="leaf.order_no" variant="outline" size="sm" class="h-auto whitespace-normal text-left" @click="selected = leaf.order_no">
          {{ (leaf.items || []).map((item: any) => getLocalizedText(item.title)).join(' · ') || leaf.order_no }} · {{ t('afterSales.view') }}
        </Button>
      </div>
    </section>
    <OrderItemDialog :order-no="selected" @close="selected = ''" />
  </template>
</template>
