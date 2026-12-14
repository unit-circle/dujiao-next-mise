<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Badge } from '@/components/ui/badge'
import { directRefundState, type DirectClosure } from '../utils/status'

const props = defineProps<{ closure: DirectClosure }>()
const { t } = useI18n()
const state = computed(() => directRefundState(props.closure))
const credited = computed(() => state.value === 'credited')
</script>

<template>
  <section class="rounded-xl border bg-card p-4 text-sm" role="status" data-testid="direct-closure">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-base font-semibold">{{ t('directClosure.closed') }}</h2>
      <Badge :variant="credited ? 'success' : 'warning'" size="sm">
        <span class="sr-only">{{ t('directClosure.state') }}</span>
        {{ t(credited ? 'directClosure.received' : state === 'pending' ? 'directClosure.processing' : 'directClosure.checking') }}
      </Badge>
    </div>
    <p class="mt-2 leading-6 text-muted-foreground">
      {{ t(closure.reason === 'ineligible' ? 'directClosure.ineligible' : 'directClosure.undelivered') }}
    </p>
    <dl v-if="state !== 'review'" class="mt-3 grid gap-2 border-t pt-3">
      <div v-if="Number(closure.amount) > 0 && closure.currency" class="flex flex-wrap justify-between gap-2">
        <dt class="text-muted-foreground">{{ t(credited ? 'directClosure.amount' : 'directClosure.expected') }}</dt>
        <dd class="font-semibold tabular-nums">{{ closure.amount }} {{ closure.currency }}</dd>
      </div>
      <div class="flex flex-wrap justify-between gap-2">
        <dt class="text-muted-foreground">{{ t('directClosure.destination') }}</dt>
        <dd>{{ t('directClosure.wallet') }}</dd>
      </div>
    </dl>
    <p v-if="!credited" class="mt-3 leading-6">{{ t(state === 'pending' ? 'directClosure.pendingHint' : 'directClosure.reviewHint') }}</p>
  </section>
</template>
