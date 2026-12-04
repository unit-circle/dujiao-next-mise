<template>
  <div>
    <PanelHeading :title="t('personalCenter.wallet.title')" :description="t('personalCenter.wallet.subtitle')" :icon="Wallet">
      <template #actions>
        <Badge variant="accent" size="sm">{{ t('personalCenter.tabs.wallet') }}</Badge>
      </template>
    </PanelHeading>

    <Alert v-if="alert" class="mb-5" :variant="pageAlertVariant(alert.level)" :class="pageAlertToneClass(alert.level)">
      <AlertDescription>{{ alert.message }}</AlertDescription>
    </Alert>

    <div class="account-wallet-balance">
      <div class="account-wallet-amount"><span>{{ t('personalCenter.wallet.balanceLabel') }}</span><strong>{{ balanceDisplay }}</strong></div>
      <dl><div><dt>{{ t('personalCenter.wallet.transactionsLabel') }}</dt><dd>{{ totalTransactions }}</dd></div><div><dt>{{ t('personalCenter.wallet.currentPageLabel') }}</dt><dd>{{ t('orders.pageInfo', { page: currentPage, total: totalPages }) }}</dd></div></dl>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Wallet } from 'lucide-vue-next'
import { pageAlertVariant, pageAlertToneClass, type PageAlert } from '../../utils/alerts'
import PanelHeading from '../shared/PanelHeading.vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'

defineProps<{
  alert: PageAlert | null
  balanceDisplay: string
  totalTransactions: number
  currentPage: number
  totalPages: number
}>()

const { t } = useI18n()
</script>

<style scoped>
.account-wallet-balance{display:flex;align-items:center;justify-content:space-between;gap:24px;padding:24px;border:1px solid var(--ui-border);border-radius:12px;background:var(--ui-bg-elevated)}.account-wallet-amount{display:grid;gap:8px}.account-wallet-amount>span,.account-wallet-balance dt{font-size:13px;color:var(--ui-text-muted)}.account-wallet-amount strong{font-size:32px;line-height:1.2;letter-spacing:-.03em;font-variant-numeric:tabular-nums}.account-wallet-balance dl{display:flex;gap:28px}.account-wallet-balance dl>div{display:grid;gap:8px}.account-wallet-balance dd{font-size:14px;font-weight:600}
@media(max-width:600px){.account-wallet-balance{align-items:stretch;flex-direction:column;padding:20px;gap:20px}.account-wallet-balance dl{border-top:1px solid var(--ui-border);padding-top:16px;justify-content:space-between;gap:16px}.account-wallet-amount strong{font-size:28px}}
</style>
