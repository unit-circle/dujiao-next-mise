<script setup lang="ts">
import { computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CheckCircle2, ExternalLink } from 'lucide-vue-next'
import { usePayment } from '../composables/usePayment'
import PaymentChannelSelector from './payment/PaymentChannelSelector.vue'
import DirectClosureNotice from './DirectClosureNotice.vue'
import { useDirectClosureRefresh } from '../composables/useDirectClosureRefresh'

const props = defineProps<{ preferredChannelType?: string; orderNo?: string }>()
const emit = defineEmits<{ (e: 'summary', summary: any): void }>()
const { t } = useI18n()
const {
  loading, submitting, order, paymentResult, selectedChannelId, copied, walletAddressCopied,
  openedPayWindow, cachedPayment, walletLoading, useBalance, walletOnlyPayment, showBalanceOption,
  configReady, channels, cachedChannelName, resultChannelName, paymentGuideTitle, paymentGuideTip,
  showPayLink, showTelegramPayHint, payLinkOpenedTip, cryptoWalletAddress, cryptoPaymentDetails,
  hasCryptoPaymentDetails, qrUsingPayLinkFallback, showQRCode, qrImageUrl, orderExpired, orderCanceled,
  paymentAlert, countdownText, showCountdown, showResultView, pollingActive, customerFeeApplied,
  customerFeeAmountDisplay, payableAmountDisplay, walletBalanceDisplay, expectedWalletPaidDisplay,
  expectedOnlinePayDisplay, expectedOnlinePayCents, requiresOnlineChannel, paymentWalletPaidDisplay,
  paymentOnlinePayDisplay, isChannelDisabledForAmount, channelAmountLimitHint, canSubmitPayment,
  statusLabel, formatMoney, hasDiscountAmount, formatDiscountMoney, handleCopyPayLink,
  handleCopyWalletAddress, handleOpenPayLink, restoreCachedPayment, handleChangePaymentMethod,
  handlePayment, handleRefresh,
} = usePayment({ inline: true, preferredChannelType: props.preferredChannelType, orderNo: props.orderNo })
useDirectClosureRefresh(order)
const paid = computed(() => !order.value?.direct_closure && ['paid', 'fulfilling', 'partially_delivered', 'delivered', 'completed'].includes(String(order.value?.status || '')))
const orderLink = computed(() => `/orders/${encodeURIComponent(String(order.value?.order_no || ''))}`)
watch(() => ({
  order: order.value,
  paid: paid.value,
  paymentResult: paymentResult.value || {},
  customerFeeApplied: customerFeeApplied.value,
  customerFeeAmountDisplay: customerFeeAmountDisplay.value,
  payableAmountDisplay: payableAmountDisplay.value,
  walletPaidDisplay: paymentWalletPaidDisplay.value,
  onlinePayDisplay: paymentOnlinePayDisplay.value,
  showCountdown: showCountdown.value,
  countdownText: countdownText.value,
  pollingActive: pollingActive.value,
  formatMoney, formatDiscountMoney, hasDiscountAmount,
}), summary => emit('summary', summary), { immediate: true })
</script>

<template>
  <section class="mise-payment-panel" :aria-busy="loading || submitting">
    <h2>{{ t('mise.stepPayment') }}</h2>
    <p v-if="order?.account_team_id" class="mise-payment-muted">{{ t('accountConsole.teamPurchaseHint') }}</p>
    <p v-if="loading" class="mise-payment-muted" role="status">{{ t('common.loading') }}</p>
    <div v-else-if="!order" class="mise-payment-message" role="alert">
      <p>{{ t('payment.orderNotFound') }}</p>
      <button type="button" class="mise-payment-secondary" @click="handleRefresh">{{ t('payment.refreshStatus') }}</button>
    </div>
    <div v-else-if="order.direct_closure" class="mise-payment-message">
      <DirectClosureNotice :closure="order.direct_closure" />
      <RouterLink class="mise-payment-secondary" :to="orderLink">{{ t('mise.viewOrder') }}</RouterLink>
    </div>
    <div v-else-if="paid" class="mise-payment-complete" role="status">
      <CheckCircle2 :size="38" />
      <h3>{{ t('mise.paymentComplete') }}</h3>
      <p>{{ t('mise.paymentCompleteHint') }}</p>
      <RouterLink class="mise-payment-primary" :to="orderLink">{{ t('mise.viewOrder') }}</RouterLink>
    </div>
    <div v-else-if="orderExpired || orderCanceled || order.status !== 'pending_payment'" class="mise-payment-message">
      <p>{{ orderCanceled ? t('payment.orderCanceled') : orderExpired ? t('payment.orderExpired') : statusLabel(order.status) }}</p>
      <RouterLink class="mise-payment-secondary" :to="orderLink">{{ t('mise.viewOrder') }}</RouterLink>
    </div>
    <template v-else>
      <p v-if="paymentAlert" class="mise-payment-error" role="alert">{{ paymentAlert.message }}</p>
      <div v-if="showResultView" class="mise-payment-result">
        <p>{{ t('payment.methodLabel') }}：{{ resultChannelName }}</p>
        <p class="mise-payment-muted">{{ paymentGuideTip }}</p>
        <div v-if="showQRCode" class="mise-payment-qr">
          <p>{{ paymentGuideTitle }}</p>
          <img v-if="qrImageUrl" :src="qrImageUrl" alt="QR Code" />
          <p v-if="qrUsingPayLinkFallback" class="mise-payment-muted">{{ t('payment.qrFallbackHint') }}</p>
          <div v-if="hasCryptoPaymentDetails" class="mise-payment-crypto">
            <div v-for="item in cryptoPaymentDetails" :key="item.key"><span>{{ item.label }}</span><strong>{{ item.value }} <small v-if="item.detail">({{ item.detail }})</small></strong></div>
            <button v-if="cryptoWalletAddress" type="button" class="mise-payment-secondary" @click="handleCopyWalletAddress">{{ t('payment.copyWalletAddress') }}</button>
            <span v-if="walletAddressCopied">{{ t('payment.copied') }}</span>
          </div>
        </div>
        <div v-else-if="showPayLink" class="mise-payment-gateway">
          <button type="button" class="mise-payment-primary" @click="handleOpenPayLink"><ExternalLink :size="18" />{{ t('payment.openPayLink') }}</button>
          <p v-if="openedPayWindow" class="mise-payment-muted">{{ payLinkOpenedTip }}</p>
          <p v-if="showTelegramPayHint" class="mise-payment-muted">{{ t('payment.telegramExternalHint') }}</p>
          <button type="button" class="mise-payment-secondary" @click="handleCopyPayLink">{{ t('payment.copyPayLink') }}</button>
          <span v-if="copied">{{ t('payment.copied') }}</span>
        </div>
        <div class="mise-payment-actions">
          <button type="button" class="mise-payment-secondary" :disabled="loading" @click="handleRefresh">{{ t('payment.refreshStatus') }}</button>
          <button type="button" class="mise-payment-secondary" @click="handleChangePaymentMethod">{{ t('payment.changeMethod') }}</button>
        </div>
      </div>
      <template v-else>
        <h3>{{ t('payment.channelTitle') }}</h3>
        <p v-if="!configReady" class="mise-payment-muted">{{ t('common.loading') }}</p>
        <template v-else>
          <div v-if="showBalanceOption" class="mise-payment-wallet">
            <div class="mise-payment-wallet-row"><div><span>{{ t('payment.walletBalanceLabel') }}</span><strong>{{ walletLoading ? t('common.loading') : walletBalanceDisplay }}</strong></div><label><input v-model="useBalance" type="checkbox" :disabled="walletOnlyPayment || walletLoading" />{{ t('payment.useBalance') }}</label></div>
            <p v-if="walletOnlyPayment" class="mise-payment-muted">{{ t('payment.walletOnlyHint') }}</p>
            <template v-if="useBalance"><p>{{ t('payment.walletDeductLabel') }}：{{ expectedWalletPaidDisplay }}</p><p v-if="!walletOnlyPayment">{{ t('payment.onlinePayLabel') }}：{{ expectedOnlinePayDisplay }}</p><p v-if="walletOnlyPayment && expectedOnlinePayCents > 0" class="mise-payment-error">{{ t('payment.walletInsufficientHint') }}</p></template>
          </div>
          <div v-if="cachedPayment" class="mise-payment-cached"><p>{{ t('payment.cachedHint', { channel: cachedChannelName }) }}</p><button type="button" class="mise-payment-secondary" @click="restoreCachedPayment">{{ t('payment.useCached') }}</button></div>
          <PaymentChannelSelector v-if="!walletOnlyPayment && requiresOnlineChannel" :channels="channels" v-model="selectedChannelId" :show-balance-option="showBalanceOption" :is-channel-disabled-for-amount="isChannelDisabledForAmount" :channel-amount-limit-hint="channelAmountLimitHint" />
          <p v-if="!requiresOnlineChannel" class="mise-payment-muted">{{ t('payment.walletPayOnly') }}</p>
        </template>
        <button type="button" class="mise-payment-primary mise-payment-submit" :disabled="!canSubmitPayment || !configReady || walletLoading" @click="handlePayment">{{ submitting ? t('payment.submitting') : t('payment.submitButton') }}</button>
        <button type="button" class="mise-payment-secondary" :disabled="loading" @click="handleRefresh">{{ t('payment.refreshStatus') }}</button>
      </template>
    </template>
  </section>
</template>

<style scoped>
.mise-payment-panel{display:flex;flex-direction:column;gap:20px}.mise-payment-panel h2{font-size:20px;font-weight:700}.mise-payment-panel h3{font-size:17px;font-weight:600}.mise-payment-muted{color:var(--ui-text-muted);font-size:14px;line-height:1.7}.mise-payment-error{color:#c92a2a;font-size:14px;line-height:1.6}.mise-payment-message,.mise-payment-result,.mise-payment-gateway{display:flex;flex-direction:column;gap:18px}.mise-payment-complete{display:flex;flex-direction:column;align-items:flex-start;gap:18px;line-height:1.7}.mise-payment-complete>svg{color:#087f5b}.mise-payment-complete h3{font-size:24px}.mise-payment-primary,.mise-payment-secondary{display:inline-flex;align-items:center;justify-content:center;gap:9px;border-radius:8px;padding:11px 18px;min-height:44px;font-weight:600;cursor:pointer}.mise-payment-primary{border:1px solid #1971c2;background:#1971c2;color:#fff}.mise-payment-secondary{border:1px solid #ced4da;background:var(--ui-bg-elevated)}button:disabled{opacity:.5;cursor:not-allowed}.mise-payment-submit{width:100%}.mise-payment-wallet,.mise-payment-cached{display:flex;flex-direction:column;gap:12px;border:1px solid #dee2e6;border-radius:8px;padding:18px;font-size:14px}.mise-payment-wallet-row{display:flex;justify-content:space-between;gap:20px;align-items:center}.mise-payment-wallet-row>div{display:flex;flex-direction:column;gap:5px}.mise-payment-wallet label{display:flex;align-items:center;gap:9px;cursor:pointer}.mise-payment-actions{display:flex;flex-wrap:wrap;gap:12px}.mise-payment-qr{display:flex;flex-direction:column;align-items:center;gap:18px;padding:22px;border-radius:8px;background:var(--ui-bg-page)}.mise-payment-qr>img{background:white;padding:10px;width:240px;max-width:100%;aspect-ratio:1}.mise-payment-crypto{width:100%;display:flex;flex-direction:column;gap:16px}.mise-payment-crypto>div{display:flex;gap:12px;justify-content:space-between;font-size:14px}.mise-payment-crypto strong{word-break:break-all;text-align:right;min-width:0}.mise-payment-crypto small{font-weight:400}@media(max-width:600px){.mise-payment-wallet-row{flex-direction:column;align-items:flex-start}}
</style>
