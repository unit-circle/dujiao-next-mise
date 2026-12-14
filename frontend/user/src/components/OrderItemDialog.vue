<script setup lang="ts">
import { orderDisplayStatus } from '@/utils/status'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogRoot, DialogPortal, DialogOverlay, DialogContent, DialogTitle, DialogDescription, DialogClose } from 'reka-ui'
import { X, Eye, EyeOff, Copy, RefreshCw, ShieldCheck } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { userOrderAPI } from '../api/order'
import { afterSalesAPI, type AfterSaleEligibility } from '../api/afterSales'
import { afterSaleStatus, canRequestRefund } from '../utils/afterSales'
import { useOrderDisplayHelpers } from '../composables/useOrderDisplayHelpers'
import { copyText } from '../utils/clipboard'
import SmsOrderAccess from './SmsOrderAccess.vue'
import DirectClosureNotice from './DirectClosureNotice.vue'
import { useDirectClosureRefresh } from '../composables/useDirectClosureRefresh'

const props = defineProps<{ orderNo: string }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const { t } = useI18n()
const order = ref<any>(null)
useDirectClosureRefresh(order, () => emit('changed'))
const eligibility = ref<AfterSaleEligibility | null>(null)
const loading = ref(false)
const checking = ref(false)
const busy = ref(false)
const error = ref('')
const eligibilityError = ref('')
const revealed = ref(false)
const copied = ref(false)
const reason = ref('')
const accepted = ref(false)
const requesting = ref(false)
let generation = 0
let requestId = ''
const { getLocalizedText, formatMoney, formatDate, statusLabel, statusVariant, fulfillmentDeliveryLines, instructionBlocks, isFulfillmentTruncated } = useOrderDisplayHelpers(order)
const title = computed(() => order.value?.items?.map((item: any) => getLocalizedText(item.title)).join(' · ') || t('afterSales.itemTitle'))
const quantity = computed(() => (order.value?.items || []).reduce((sum: number, item: any) => sum + Number(item.quantity || 0), 0))
const delivery = computed(() => {
  const lines = fulfillmentDeliveryLines(order.value?.fulfillment)
  return lines.length ? lines.join('\n') : String(order.value?.fulfillment?.payload || '')
})
const canRequest = computed(() => !order.value?.direct_closure && canRequestRefund(eligibility.value, props.orderNo, busy.value || checking.value))
const eligibilityReason = computed(() => { const value = eligibility.value?.reason || ''; return ['not_paid_leaf', 'request_pending', 'expired', 'already_refunded', 'sms_unavailable', 'unsupported', 'ineligible', 'manual_review', 'no_refundable_amount'].includes(value) ? t(`afterSales.reasons.${value}`) : t('afterSales.unavailable') })
const caseStatus = computed(() => afterSaleStatus(eligibility.value?.request?.status))

async function check(seq = generation) {
  if (!props.orderNo) return
  checking.value = true
  eligibilityError.value = ''
  try {
    const { data } = await afterSalesAPI.eligibility(props.orderNo)
    if (seq === generation) eligibility.value = data.data
  } catch (e: any) {
    if (seq === generation) { eligibility.value = null; eligibilityError.value = e.message || t('afterSales.checkFailed') }
  } finally { if (seq === generation) checking.value = false }
}
async function load() {
  const seq = ++generation
  order.value = null; eligibility.value = null; error.value = ''; eligibilityError.value = ''; revealed.value = false; copied.value = false; reason.value = ''; accepted.value = false; requesting.value = false; requestId = ''
  if (!props.orderNo) return
  loading.value = true
  const no = props.orderNo
  try {
    const { data } = await userOrderAPI.detail(no)
    if (seq !== generation) return
    order.value = data.data
    if (!order.value?.direct_closure) void check(seq)
  } catch (e: any) { if (seq === generation) error.value = e.message || t('afterSales.loadFailed') }
  finally { if (seq === generation) loading.value = false }
}
async function submit() {
  if (!canRequest.value || !reason.value.trim() || !accepted.value) return
  busy.value = true; eligibilityError.value = ''
  requestId ||= crypto.randomUUID()
  try {
    await afterSalesAPI.request(props.orderNo, reason.value.trim(), requestId)
    requesting.value = false
    await check()
    emit('changed')
  } catch (e: any) {
    const message = e.message || t('afterSales.requestFailed')
    // Keep the same request id after an ambiguous response; refresh cannot charge again.
    await check()
    if (!eligibility.value?.request) eligibilityError.value = message
  } finally { busy.value = false }
}
async function copy() {
  try { await copyText(delivery.value); copied.value = true }
  catch { error.value = t('afterSales.copyFailed') }
}
function close(open: boolean) { if (!open && !busy.value) emit('close') }
watch(() => props.orderNo, load, { immediate: true })
</script>

<template>
  <DialogRoot :open="!!orderNo" @update:open="close"><DialogPortal>
    <DialogOverlay class="fixed inset-0 z-[80] bg-black/45 backdrop-blur-sm" />
    <DialogContent class="order-item-dialog" @escape-key-down="(event) => { if (busy) event.preventDefault() }" @interact-outside="(event) => { if (busy) event.preventDefault() }">
      <div class="flex items-start justify-between gap-4"><div><DialogTitle class="text-xl font-bold leading-snug">{{ title }}</DialogTitle><DialogDescription class="mt-2 break-all text-xs text-muted-foreground">{{ t('orders.orderNo') }}: {{ orderNo }}</DialogDescription></div><DialogClose :disabled="busy" :aria-label="t('afterSales.close')" class="rounded-lg p-2 hover:bg-muted"><X :size="21" /></DialogClose></div>
      <p v-if="loading" class="py-8 text-center text-sm text-muted-foreground">{{ t('afterSales.loading') }}</p>
      <p v-if="error" class="mt-4 text-sm text-destructive" role="alert">{{ error }}</p>
      <template v-if="order">
        <dl class="order-item-facts"><div><dt>{{ t('afterSales.state') }}</dt><dd><Badge :variant="statusVariant(orderDisplayStatus(order))">{{ statusLabel(orderDisplayStatus(order)) }}</Badge></dd></div><div><dt>{{ t('afterSales.amount') }}</dt><dd>{{ formatMoney(order.total_amount, order.currency) }}</dd></div><div><dt>{{ t('afterSales.quantity') }}</dt><dd>{{ quantity }}</dd></div><div v-if="!order.direct_closure"><dt>{{ t('afterSales.deadline') }}</dt><dd>{{ checking ? t('afterSales.loading') : eligibility?.deadline ? formatDate(eligibility.deadline) : t('afterSales.deadlinePending') }}</dd></div></dl>
        <section v-if="order.fulfillment" class="mt-5 rounded-xl border p-4"><div class="flex flex-wrap items-center justify-between gap-3"><h3 class="font-semibold">{{ t('afterSales.delivery') }}</h3><div v-if="delivery" class="flex gap-2"><Button size="sm" variant="outline" @click="revealed = !revealed"><component :is="revealed ? EyeOff : Eye" class="h-4 w-4" />{{ t(revealed ? 'afterSales.hide' : 'afterSales.reveal') }}</Button><Button size="sm" variant="outline" :disabled="!revealed || isFulfillmentTruncated(order.fulfillment)" @click="copy"><Copy class="h-4 w-4" />{{ t(copied ? 'afterSales.copied' : 'afterSales.copy') }}</Button></div></div><p v-if="!delivery" class="mt-3 text-sm text-muted-foreground">{{ t('afterSales.deliveryPending') }}</p><pre v-else-if="revealed" class="mt-3 max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-lg bg-muted p-3 text-sm">{{ delivery }}</pre><p v-else class="mt-3 text-sm text-muted-foreground">{{ t('afterSales.hidden') }}</p><p v-if="isFulfillmentTruncated(order.fulfillment)" class="mt-3 text-xs text-muted-foreground">{{ t('afterSales.truncated') }}</p><div v-if="revealed && order.fulfillment.status === 'delivered'" class="mt-3 space-y-3"><div v-for="(block, index) in instructionBlocks(order.items)" :key="index" class="prose prose-sm max-w-none dark:prose-invert" v-html="block.html" /></div></section>
        <SmsOrderAccess :order="order" class="mt-5" />
        <DirectClosureNotice v-if="order.direct_closure" :closure="order.direct_closure" class="mt-5" />
        <section v-else class="mt-5 rounded-xl border p-4" data-testid="after-sale-panel"><div class="flex items-center justify-between gap-3"><h3 class="flex items-center gap-2 font-semibold"><ShieldCheck class="h-4 w-4" />{{ t('afterSales.title') }}</h3><Button size="sm" variant="ghost" :disabled="checking || busy" :aria-label="t('afterSales.refresh')" @click="check()"><RefreshCw class="h-4 w-4" /></Button></div>
          <p v-if="eligibilityError" class="mt-3 text-sm text-destructive" role="alert">{{ eligibilityError }}</p>
          <template v-if="eligibility"><p v-if="eligibility.kind !== 'unsupported'" class="mt-3 text-sm leading-6 text-muted-foreground">{{ t(`afterSales.policy.${eligibility.kind}`) }}</p>
            <div v-if="eligibility.request" class="mt-4 rounded-lg bg-muted p-3 text-sm"><div class="flex flex-wrap items-center justify-between gap-2"><strong>{{ t(`afterSales.status.${caseStatus}`) }}</strong><span>{{ formatMoney(['approved', 'confirming', 'settling', 'refunded'].includes(eligibility.request.status) ? eligibility.request.approved_amount : eligibility.request.requested_amount, eligibility.request.currency) }}</span></div><p class="mt-2 text-muted-foreground">{{ formatDate(eligibility.request.updated_at) }}</p><p v-if="eligibility.request.cash_status && eligibility.request.cash_status !== 'none'" class="mt-2">{{ t(`afterSales.cash.${['frozen', 'paid', 'canceled'].includes(eligibility.request.cash_status) ? eligibility.request.cash_status : 'unknown'}`) }}</p><p v-if="caseStatus === 'refunded'" class="mt-3 leading-6">{{ t('afterSales.policy.cash') }}</p></div>
            <p v-else-if="!eligibility.eligible" class="mt-3 text-sm text-muted-foreground">{{ eligibilityReason }}</p>
            <p v-if="eligibility.kind === 'sms'" class="mt-3 text-sm text-muted-foreground">{{ t('afterSales.uses', { unused: eligibility.unused_uses, total: eligibility.total_uses }) }}</p>
            <template v-if="canRequest"><p class="mt-3 text-sm">{{ t('afterSales.estimated') }} <strong>{{ formatMoney(eligibility.refundable_amount, eligibility.currency) }}</strong></p><Button v-if="!requesting" variant="outline" class="mt-4" @click="requesting = true">{{ t('afterSales.apply') }}</Button><form v-else class="mt-4 space-y-3" @submit.prevent="submit"><label class="grid gap-2 text-sm">{{ t('afterSales.reason') }}<textarea v-model="reason" maxlength="500" required rows="3" class="w-full rounded-lg border bg-background p-3" /></label><label class="flex items-start gap-2 text-sm leading-6"><input v-model="accepted" type="checkbox" class="mt-1" />{{ t('afterSales.confirm') }}</label><div class="flex gap-2"><Button type="submit" :disabled="busy || !reason.trim() || !accepted">{{ t(busy ? 'afterSales.working' : 'afterSales.submit') }}</Button><Button type="button" variant="ghost" :disabled="busy" @click="requesting = false">{{ t('afterSales.cancel') }}</Button></div></form></template>
          </template><p class="mt-4 text-xs leading-6 text-muted-foreground">{{ t('afterSales.policy.review') }}</p>
        </section>
        <div class="mt-5 flex flex-wrap justify-end gap-2"><Button as-child variant="outline"><RouterLink :to="`/orders/${encodeURIComponent(orderNo)}`">{{ t('afterSales.fullOrder') }}</RouterLink></Button></div>
      </template>
    </DialogContent>
  </DialogPortal></DialogRoot>
</template>

<style scoped>
.order-item-dialog{position:fixed;z-index:81;top:50%;left:50%;transform:translate(-50%,-50%);width:calc(100vw - 28px);max-width:660px;max-height:90dvh;overflow:auto;padding:26px;background:var(--ui-bg-elevated,#fff);color:var(--ui-text-primary,#111827);border:1px solid var(--ui-border,#e2e8f0);border-radius:18px;box-shadow:0 20px 70px #0003}.order-item-facts{margin-top:24px}.order-item-facts>div{display:flex;justify-content:space-between;gap:20px;padding:13px 0;border-bottom:1px solid var(--ui-border,#e2e8f0);font-size:14px}.order-item-facts dt{color:var(--ui-text-muted,#64748b);flex-shrink:0}.order-item-facts dd{text-align:right;font-weight:550}@media(max-width:540px){.order-item-dialog{padding:20px 18px}.order-item-facts>div{font-size:13px}}
</style>
