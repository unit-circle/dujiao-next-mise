<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { Copy, ExternalLink } from 'lucide-vue-next'
import type { AdminProcurementOrder } from '@/api/types'
import { copyText } from '@/utils/clipboard'
import { notifyError, notifySuccess } from '@/utils/notify'
import { getCodexOrderLink } from '@/utils/procurementOrders'

const props = defineProps<{ number?: string; connection?: AdminProcurementOrder['connection'] }>()
const { t } = useI18n()
const link = computed(() => getCodexOrderLink(props.number, props.connection))
async function copy() {
  if (!props.number) return
  try {
    await copyText(props.number)
    notifySuccess(t('procurement.referenceCopied'))
  } catch {
    notifyError(t('admin.common.copyFailed'))
  }
}
</script>

<template>
  <div class="flex min-w-0 flex-wrap items-center gap-x-1">
    <span class="min-w-0 break-all font-mono text-foreground">{{ number || '-' }}</span>
    <button v-if="number" type="button" class="inline-flex size-6 items-center justify-center rounded text-muted-foreground hover:bg-muted hover:text-foreground" :title="t('admin.common.copy')" :aria-label="t('admin.common.copy')" @click.stop="copy">
      <Copy class="size-3.5" />
    </button>
    <a v-if="link" :href="link" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-xs text-primary hover:underline" @click.stop>
      {{ t('procurement.openUpstream') }} <ExternalLink class="size-3.5" />
    </a>
  </div>
</template>
