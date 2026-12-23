<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowLeft, Check, Truck } from 'lucide-vue-next'
import { productAPI } from '../api'
import { directQuoteAPI, type QuoteField } from '../api/directQuote'
import { useCheckoutCopy } from '../composables/useCheckoutCopy'
import { useLocalized } from '../composables/useProduct'
import { buildSkuDisplayText } from '../utils/sku'
import { useAccountTeamStore } from '../stores/accountTeam'
import { useUserAuthStore } from '../stores/userAuth'
import TeamWorkspaceSelector from '../components/TeamWorkspaceSelector.vue'
import { useAppStore } from '../stores/app'
import { getImageUrl } from '../utils/image'
import SafeDescriptionLinks from '../components/SafeDescriptionLinks.vue'
import DeliveryNote from '../components/DeliveryNote.vue'
import MisePaymentPanel from '../components/MisePaymentPanel.vue'
import PaymentAmountBreakdown from '../components/payment/PaymentAmountBreakdown.vue'
import { isMerchantRechargeSku, isMiseCatalogSku, isMiseProduct, isMiseUpgrade, isMiseCodexProduct, MISE_CODEX_CUSTOM_SKU, MISE_CODEX_ANCHOR_SKU, miseCodexQuantity, miseCodexFixedSku, miseCodeSku, miseUpgradeSku, miseUpgradeTier, querySku } from '../utils/miseSelection'
import { directFieldDefaults, visibleDirectFields, directFieldSubmission, directErrorMessage } from '../utils/directFields'
import { submittedAccountEmail } from '../utils/submittedAccount'
import { queueList, queueAdd, queueRemove, queueClear, queueTickets, MISE_QUEUE_MAX, type QueuedQuote } from '../utils/miseQueue'

const { copy } = useCheckoutCopy()
const deliveryTopNote = computed(() => copy('deliveryTopNote', ''))
const route = useRoute()
const router = useRouter()
const app = useAppStore()
const team = useAccountTeamStore()
const auth = useUserAuthStore()
const { t } = useI18n()
const { getLocalizedText, formatPrice, siteCurrency } = useLocalized()
const product = ref<any>(null)
const selectedSku = ref<any>(null)
const fields = ref<QuoteField[]>([])
const inputs = reactive<Record<string, string>>({})
const consent = ref(false)
const couponCode = ref('')
const visibleFields = computed(() => visibleDirectFields(fields.value, inputs))
const loading = ref(true)
const available = ref(false)
const busy = ref(false)
const error = ref('')
const state = ref<'form' | 'pending' | 'quoted' | 'expired' | 'declined'>('form')
const ticket = ref('')
// Display-only data from this submission; never added to API bodies or storage.
const targetAccount = ref('')
const enteredAccount = computed(() => submittedAccountEmail(inputs.session))
const targetAccountOrderNo = ref('')
const targetAccountExpiresAt = ref(0)
const quotedCreditsQuantity = ref<number | null>(null)
type VerifiedQuote = {
  amount: string
  original_amount?: string
  discount_amount?: string
  currency: string
  expires_at: string
  account_mask?: string
  eligibility_summary?: string
  sku?: string
  codex_credits_quantity?: number
  preparation_only?: boolean
}
const quote = ref<VerifiedQuote | null>(null)
const declineCode = ref('')
const declineMessages = new Map([
  ['quote_session_expired', 'mise.quoteInputExpired'],
  ['quote_session_invalid', 'mise.quoteInputInvalid'],
  ['invalid_quote_inputs', 'mise.quoteInputInvalid'],
  ['quote_billing_name_invalid', 'mise.quoteInputInvalid'],
  ['quote_blocked_account_deactivated', 'mise.quoteAccountIneligible'],
  ['quote_blocked_account_ineligible', 'mise.quoteAccountIneligible'],
  ['quote_blocked_subscription_required', 'mise.quoteSubscriptionRequired'],
  ['quote_blocked_region', 'mise.quoteRegionUnavailable'],
  ['quote_blocked_offer', 'mise.quoteOfferUnavailable'],
  ['quote_blocked_product', 'mise.quoteProductUnavailable'],
  ['quote_expired', 'mise.expired'],
])
const declineMessage = computed(() => t(declineMessages.get(declineCode.value) || 'mise.declined'))
const now = ref(Date.now())
const orderNo = computed(() => querySku(route.query.order_no).trim())
const paymentSummary = ref<any>(null)
const queue = ref<QueuedQuote[]>(queueList())
const queueBusy = ref(false)
const queueError = ref('')
const currentStep = computed(() => paymentSummary.value?.paid ? 3 : orderNo.value ? 2 : 1)
const productImage = computed(() => {
  const images = product.value?.images
  const image = Array.isArray(images) ? images.find(value => typeof value === 'string' && value) : ''
  return image ? getImageUrl(image) : ''
})
const upgrade = computed(() => isMiseUpgrade(product.value))
const skuCode = computed(() => querySku(route.query.sku) || (upgrade.value ? miseUpgradeSku('plus') : ''))
const merchantRecharge = computed(() => isMerchantRechargeSku(skuCode.value))
const upgradeTier = computed(() => miseUpgradeTier(skuCode.value))
const customCredits = computed(() => skuCode.value === MISE_CODEX_CUSTOM_SKU && isMiseCodexProduct(product.value))
const creditsQuantity = computed(() => state.value === 'form' && !orderNo.value
  ? miseCodexQuantity(inputs.codex_credits_quantity)
  : quotedCreditsQuantity.value ?? miseCodexQuantity(inputs.codex_credits_quantity))
const fixedCreditsSku = computed(() => {
  const code = miseCodexFixedSku(creditsQuantity.value)
  return code ? product.value?.skus?.find((sku: any) => sku.is_active && sku.sku_code === code) : null
})
const productLink = computed(() => ({ path: `/products/${encodeURIComponent(String(route.params.slug || ''))}`, query: { sku: skuCode.value } }))
const secondsLeft = computed(() => quote.value ? Math.max(0, Math.floor((Date.parse(quote.value.expires_at) - now.value) / 1000)) : 0)
const selectionLabel = computed(() => customCredits.value
  ? creditsQuantity.value ? t('mise.codexCreditsAmount', { quantity: creditsQuantity.value }) : t('mise.codexCustomAmount')
  : upgrade.value
  ? upgradeTier.value === 'plus' ? t('mise.plusTier') : t('mise.upgradeProTier', { tier: upgradeTier.value })
  : buildSkuDisplayText({ skuCode: selectedSku.value?.sku_code, specValues: selectedSku.value?.spec_values, locale: app.locale, fallback: t('mise.direct') }))
const canQueue = computed(() => state.value === 'quoted' && quote.value && secondsLeft.value > 45 && queue.value.length < MISE_QUEUE_MAX)
const price = computed(() => quote.value ? formatPrice(quote.value.amount, quote.value.currency)
  : customCredits.value ? fixedCreditsSku.value ? formatPrice(fixedCreditsSku.value.price_amount, siteCurrency.value) : t('mise.accountQuote')
  : upgrade.value ? t('mise.accountQuote') : formatPrice(selectedSku.value?.price_amount || product.value?.price_amount, siteCurrency.value))
let generation = 0
let requestExpiry = 0
let pollTimer: ReturnType<typeof setTimeout> | undefined
const clockTimer = setInterval(() => { now.value = Date.now() }, 1000)

function clearInputs() {
  for (const key of Object.keys(inputs)) delete inputs[key]
  Object.assign(inputs, directFieldDefaults(fields.value))
}
function clearTargetAccount() {
  targetAccount.value = ''
  targetAccountOrderNo.value = ''
  targetAccountExpiresAt.value = 0
}
function refreshQueue() {
  queue.value = queueList()
  queueError.value = ''
}
function addToQueue() {
  if (!quote.value || !ticket.value) return
  const item: QueuedQuote = {
    ticket: ticket.value,
    label: selectionLabel.value,
    amount: quote.value.amount,
    currency: quote.value.currency,
    expiresAt: Date.parse(quote.value.expires_at) || 0,
    addedAt: Date.now(),
  }
  const result = queueAdd(item)
  refreshQueue()
  if (!result.ok) {
    queueError.value = result.reason === 'full'
      ? t('mise.queueFull', { max: MISE_QUEUE_MAX })
      : result.reason === 'duplicate' ? t('mise.queueDuplicate') : t('mise.queueExpired')
  }
}
async function payQueue() {
  const tickets = queueTickets()
  if (queueBusy.value || tickets.length === 0) return
  queueBusy.value = true
  queueError.value = ''
  try {
    const response = await directQuoteAPI.orderBatch(tickets)
    const createdOrderNo = String(response.data.data?.order_no || '').trim()
    if (!createdOrderNo) throw new Error('Missing order')
    queueClear()
    refreshQueue()
    await router.replace({ path: route.path, query: { sku: skuCode.value, order_no: createdOrderNo } })
  } catch (failure) {
    queueError.value = directErrorMessage(failure, t('mise.orderError'))
    refreshQueue()
  } finally {
    queueBusy.value = false
  }
}
function reset(preserveAccountForOrder = '') {
  generation++
  clearTimeout(pollTimer)
  clearInputs()
  consent.value = false
  couponCode.value = ''
  quote.value = null
  ticket.value = ''
  requestExpiry = 0
  declineCode.value = ''
  state.value = 'form'
  error.value = ''
  busy.value = false
  if (!preserveAccountForOrder || preserveAccountForOrder !== orderNo.value || preserveAccountForOrder !== targetAccountOrderNo.value) {
    clearTargetAccount()
    quotedCreditsQuantity.value = null
  }
}
function fieldLabel(field: QuoteField) {
  if (field.key === 'session') return t(merchantRecharge.value ? 'mise.rechargeSession' : 'mise.fieldSession')
  const billingLabels: Record<string, string> = { billing_name: 'fieldBillingName', billing_address: 'fieldBillingAddress', billing_line1: 'fieldBillingLine1', billing_line2: 'fieldBillingLine2', billing_city: 'fieldBillingCity', billing_state: 'fieldBillingState', billing_postal_code: 'fieldBillingPostalCode', billing_country: 'fieldBillingCountry' }
  if (billingLabels[field.key]) return t(`mise.${billingLabels[field.key]}`)
  if (field.key === 'codex_credits_quantity') return t('mise.codexCreditsQuantity')
  return field.label
}
function optionLabel(field: QuoteField, option: string, index: number) {
  if (field.key === 'billing_address' && (option === 'Default' || option === 'Custom')) return t(`mise.billing${option}`)
  return field.optionLabels?.[index] || option
}
async function load() {
  reset()
  const stamp = generation
  loading.value = true
  available.value = false
  fields.value = []
  product.value = null
  selectedSku.value = null
  try {
    const response = await productAPI.detail(String(route.params.slug || ''))
    if (stamp !== generation) return
    const item = response.data.data
    if (!isMiseProduct(item)) throw new Error('Unavailable product')
    product.value = item
    const selectedCode = customCredits.value ? MISE_CODEX_ANCHOR_SKU : miseCodeSku(skuCode.value)
    const selected = item.skus?.find((sku: any) => sku.is_active && sku.sku_code === selectedCode)
    if (upgrade.value ? !upgradeTier.value : !selected || !skuCode.value.endsWith('-direct') || (!customCredits.value && !isMiseCatalogSku(skuCode.value))) throw new Error('Unavailable selection')
    selectedSku.value = selected || null
    const options = await directQuoteAPI.options(upgrade.value ? '' : customCredits.value ? MISE_CODEX_CUSTOM_SKU : String(selected.sku_code), upgrade.value ? upgradeTier.value! : '')
    if (stamp !== generation) return
    if (!options.data.data?.available || !Array.isArray(options.data.data.fields) || !options.data.data.fields.length) throw new Error('Unavailable delivery')
    if (customCredits.value && !options.data.data.fields.some((field: QuoteField) => field.key === 'codex_credits_quantity' && field.type === 'integer_step')) throw new Error('Unavailable custom credits')
    fields.value = options.data.data.fields
    clearInputs()
    available.value = true
  } catch { if (stamp === generation && !orderNo.value) error.value = t('mise.unavailable') }
  finally { if (stamp === generation) loading.value = false }
}
function requestExpired() {
  return requestExpiry > 0 && Date.now() >= requestExpiry
}
async function poll(stamp: number) {
  if (stamp !== generation) return
  if (requestExpired()) {
    clearTargetAccount()
    state.value = 'expired'
    return
  }
  try {
    const response = await directQuoteAPI.status(ticket.value)
    if (stamp !== generation) return
    const data = response.data.data
    state.value = data.status
    if (data.status === 'quoted') {
      quote.value = data
      if (customCredits.value) quotedCreditsQuantity.value = miseCodexQuantity(data.codex_credits_quantity) ?? quotedCreditsQuantity.value
      targetAccountExpiresAt.value = Date.parse(data.expires_at || '') || 0
      now.value = Date.now()
    } else if (data.status === 'declined') {
      clearTargetAccount()
      declineCode.value = typeof data.decline_code === 'string' ? data.decline_code : ''
    } else if (data.status === 'pending') {
      pollTimer = setTimeout(() => void poll(stamp), 3000)
    } else {
      clearTargetAccount()
    }
  } catch (failure) {
    if (stamp !== generation) return
    clearTargetAccount()
    if (requestExpired()) {
      state.value = 'expired'
    } else {
      error.value = directErrorMessage(failure, t('mise.quoteError'))
      state.value = 'form'
    }
  }
}
async function requestQuote() {
  if (orderNo.value || busy.value || !consent.value || !available.value || !fields.value.length) return
  const submittedCredits = customCredits.value ? miseCodexQuantity(inputs.codex_credits_quantity) : null
  if (customCredits.value && submittedCredits === null) { error.value = t('mise.codexCreditsRange'); return }
  busy.value = true
  error.value = ''
  clearTargetAccount()
  quotedCreditsQuantity.value = null
  const submittedEmail = submittedAccountEmail(inputs.session)
  const stamp = ++generation
  try {
    const response = await directQuoteAPI.create({
      ...(upgrade.value ? { upgrade_tier: upgradeTier.value! } : { sku_code: customCredits.value ? MISE_CODEX_CUSTOM_SKU : String(selectedSku.value.sku_code) }),
      inputs: directFieldSubmission(fields.value, inputs), consent: consent.value,
      coupon_code: couponCode.value.trim() || undefined,
      account_team_id: team.purchaseTeamID || undefined,
    })
    if (stamp !== generation) return
    ticket.value = response.data.data.ticket
    requestExpiry = Date.parse(response.data.data.expires_at || '')
    targetAccount.value = submittedEmail
    targetAccountExpiresAt.value = requestExpiry || 0
    if (customCredits.value) quotedCreditsQuantity.value = miseCodexQuantity(response.data.data.codex_credits_quantity) ?? submittedCredits
    state.value = 'pending'
    void poll(stamp)
  } catch (failure) { if (stamp === generation) error.value = directErrorMessage(failure, t('mise.quoteError')) }
  finally { if (stamp === generation) { clearInputs(); busy.value = false } }
}
async function confirmOrder() {
  if (orderNo.value || busy.value || !quote.value || secondsLeft.value <= 45) return
  busy.value = true
  const stamp = generation
  try {
    const response = await directQuoteAPI.order(ticket.value)
    if (stamp !== generation) return
    const createdOrderNo = String(response.data.data?.order_no || '').trim()
    if (!createdOrderNo) throw new Error('Missing order')
    clearInputs()
    targetAccountOrderNo.value = createdOrderNo
    const orderExpiry = Date.parse(response.data.data?.expires_at || '')
    if (Number.isFinite(orderExpiry)) targetAccountExpiresAt.value = orderExpiry
    await router.replace({ path: route.path, query: { sku: skuCode.value, order_no: createdOrderNo } })
    if (stamp !== generation) return
    reset(createdOrderNo)
  } catch (failure) { if (stamp === generation) { targetAccountOrderNo.value = ''; error.value = directErrorMessage(failure, t('mise.orderError')) } }
  finally { if (stamp === generation) busy.value = false }
}
watch([() => route.params.slug, () => querySku(route.query.sku)], () => {
  if (route.name === 'direct-checkout') void load()
}, { immediate: true })
watch([() => team.purchaseTeamID, () => auth.token], () => { if (!orderNo.value) reset() }, { flush: 'sync' })
watch(orderNo, value => {
  if (targetAccountOrderNo.value && value !== targetAccountOrderNo.value) clearTargetAccount()
})
watch(now, () => { queue.value = queueList() })
watch([now, secondsLeft], ([timestamp, seconds]) => {
  if ((targetAccountExpiresAt.value > 0 && timestamp >= targetAccountExpiresAt.value) || (!orderNo.value && quote.value && seconds <= 45)) clearTargetAccount()
})
onBeforeRouteLeave(() => { reset() })
onUnmounted(() => { reset(); clearInterval(clockTimer) })
</script>

<template>
  <main class="mise-checkout">
    <RouterLink class="mise-back" :to="productLink"><ArrowLeft :size="18" />{{ copy('backToProduct') }}</RouterLink>
    <h1>{{ copy('title', 'checkout.title') }}</h1>
    <TeamWorkspaceSelector v-if="!orderNo" />
    <p class="mise-intro whitespace-pre-wrap">{{ merchantRecharge ? t('mise.rechargeIntro') : copy('intro', 'mise.quoteIntro') }}</p>
    <ol class="mise-steps" :aria-label="t('mise.direct')">
      <li v-for="(key, index) in ['stepInfo', 'stepPayment', 'stepComplete']" :key="key" :class="{ active: currentStep === index + 1, completed: currentStep > index + 1 }" :aria-current="currentStep === index + 1 ? 'step' : undefined"><span><Check v-if="currentStep > index + 1" :size="16" /><template v-else>{{ index + 1 }}</template></span>{{ copy(key) }}</li>
    </ol>
    <div class="mise-checkout-grid">
      <div class="mise-checkout-left">
        <section class="mise-form-card" :aria-busy="loading || busy">
          <h2>{{ copy('deliveryInfo') }}</h2>
          <DeliveryNote v-if="deliveryTopNote" class="mb-5" :text="deliveryTopNote" />
          <p v-if="orderNo || state !== 'form'" class="mise-submitted"><Check :size="18" />{{ t('mise.infoSubmitted') }}</p>
          <p v-if="loading" class="mise-loading" role="status">{{ t('mise.loadingOptions') }}</p>
          <p v-if="error && !orderNo" class="mise-error" role="alert">{{ error }}</p>
          <button v-if="!loading && !available && !orderNo" type="button" class="mise-secondary" @click="load">{{ t('mise.retryOptions') }}</button>
          <form v-if="!loading && available" @submit.prevent="requestQuote" autocomplete="off">
            <fieldset :disabled="Boolean(orderNo) || state !== 'form' || busy">
              <div v-for="(field, index) in visibleFields" :key="field.key" class="mise-field">
                <label :for="`mise-input-${field.key}`" :id="`mise-label-${field.key}`">{{ fieldLabel(field) }} <small v-if="field.optional">{{ t('mise.optional') }}</small></label>
                <small v-if="field.description" :id="`mise-field-description-${index}`"><SafeDescriptionLinks :text="field.description" /></small>
                <small v-if="merchantRecharge && field.key === 'session'">{{ t('mise.rechargeCredentialHint') }}</small>
                <small v-if="field.key === 'codex_credits_quantity'">{{ t('mise.codexCreditsRange') }}</small>
                <div v-if="field.type === 'select' && field.control === 'segmented'" class="mise-segmented" role="group" :aria-labelledby="`mise-label-${field.key}`">
                  <label v-for="(option, optionIndex) in field.options" :key="option" :class="{ selected: inputs[field.key] === option }">
                    <input v-model="inputs[field.key]" type="radio" :name="`mise-${field.key}`" :value="option" :required="!field.optional" :aria-label="optionLabel(field, option, optionIndex)" />
                    <span>{{ optionLabel(field, option, optionIndex) }}</span>
                  </label>
                </div>
                <select v-else-if="field.type === 'select'" :id="`mise-input-${field.key}`" v-model="inputs[field.key]" :aria-label="fieldLabel(field)" :aria-describedby="field.description ? `mise-field-description-${index}` : undefined" :required="!field.optional"><option value="" disabled>{{ t('mise.choose') }}</option><option v-for="(option, optionIndex) in field.options" :key="option" :value="option">{{ optionLabel(field, option, optionIndex) }}</option></select>
                <textarea :id="`mise-input-${field.key}`" v-else-if="field.control === 'textarea' || field.type === 'credential'" v-model="inputs[field.key]" :aria-label="fieldLabel(field)" :aria-describedby="field.description ? `mise-field-description-${index}` : undefined" :required="!field.optional" :maxlength="Math.min(field.maxLength || 131072, 131072)" rows="7" autocomplete="off" autocapitalize="off" spellcheck="false"></textarea>
                <input v-else :id="`mise-input-${field.key}`" :value="inputs[field.key] || ''" @input="inputs[field.key] = ($event.target as HTMLInputElement).value" :aria-label="fieldLabel(field)" :aria-describedby="field.description ? `mise-field-description-${index}` : undefined" :type="field.type === 'integer_step' ? 'number' : 'text'" :required="!field.optional" :min="field.min" :max="field.max" :step="field.step" :maxlength="field.maxLength" autocomplete="off" />
              </div>
              <div class="mise-field">
                <label for="mise-coupon">{{ t('mise.couponCode') }}</label>
                <input id="mise-coupon" v-model="couponCode" maxlength="128" autocomplete="off" />
                <small>{{ t('mise.couponHint') }}</small>
              </div>
            </fieldset>
            <template v-if="!orderNo && state === 'form'">
              <label class="mise-consent"><input v-model="consent" type="checkbox" required :disabled="busy" />{{ t('mise.consent') }}</label>
              <div class="mise-verify-row"><button type="submit" class="mise-primary mise-verify" :disabled="busy || !consent">{{ busy ? t('common.loading') : merchantRecharge ? t('mise.rechargePrepare') : copy('requestQuote', 'mise.verify') }}</button></div>
            </template>
          </form>
          <template v-if="!orderNo">
            <p v-if="state === 'pending'" class="mise-loading" role="status">{{ t('mise.quoting') }}</p>
            <div v-else-if="state === 'quoted' && quote" class="mise-quote-actions">
              <p v-if="secondsLeft > 45" class="mise-submitted" role="status"><Check :size="18" aria-hidden="true" />{{ t(quote.preparation_only ? 'mise.rechargePendingVerification' : 'mise.quoteVerified') }}</p>
              <dl v-if="quote.account_mask || quote.eligibility_summary" class="mise-review">
                <div v-if="quote.account_mask"><dt>{{ t('mise.quoteAccount') }}</dt><dd>{{ quote.account_mask }}</dd></div>
                <div v-if="quote.eligibility_summary"><dt>{{ t('mise.quoteEligibility') }}</dt><dd>{{ quote.eligibility_summary }}</dd></div>
              </dl>
              <dl v-if="Number(quote.discount_amount) > 0" class="mise-review">
                <div><dt>{{ t('mise.originalAmount') }}</dt><dd>{{ formatPrice(quote.original_amount!, quote.currency) }}</dd></div>
                <div><dt>{{ t('mise.couponDiscount') }}</dt><dd>−{{ formatPrice(quote.discount_amount!, quote.currency) }}</dd></div>
              </dl>
              <strong class="mise-price">{{ formatPrice(quote.amount, quote.currency) }}</strong>
              <p>{{ secondsLeft > 45 ? t('mise.validFor', { seconds: secondsLeft }) : t('mise.expired') }}</p>
              <div class="mise-order-actions">
                <button type="button" class="mise-primary" :disabled="busy || secondsLeft <= 45" @click="confirmOrder">{{ busy ? t('common.loading') : copy('confirmPay') }}</button>
                <button type="button" class="mise-secondary" :disabled="!canQueue || busy" @click="addToQueue">{{ t('mise.queueAdd') }}</button>
              </div>
              <button v-if="secondsLeft <= 45" type="button" class="mise-secondary" @click="reset()">{{ t('mise.retry') }}</button>
              <button v-else type="button" class="mise-secondary" :disabled="busy" @click="reset()">{{ t('mise.changeAccount') }}</button>
            </div>
            <div v-else-if="state === 'declined' || state === 'expired'" class="mise-quote-actions"><div role="alert"><strong v-if="state === 'declined'">{{ t('mise.quoteRejected') }}</strong><p>{{ state === 'declined' ? declineMessage : t('mise.expired') }}</p></div><button type="button" class="mise-secondary" @click="reset()">{{ t('mise.retry') }}</button></div>
          </template>
          <section v-if="!orderNo && queue.length" class="mise-queue" :aria-label="t('mise.queueTitle')">
            <header class="mise-queue-head">
              <h3>{{ t('mise.queueTitle', { count: queue.length, max: MISE_QUEUE_MAX }) }}</h3>
              <button type="button" class="mise-secondary mise-queue-pay" :disabled="queueBusy || queue.length === 0" @click="payQueue">{{ queueBusy ? t('common.loading') : t('mise.queuePay', { count: queue.length }) }}</button>
            </header>
            <ul class="mise-queue-list">
              <li v-for="item in queue" :key="item.ticket" class="mise-queue-item">
                <span class="mise-queue-label">{{ item.label }}</span>
                <span class="mise-queue-amount">{{ formatPrice(item.amount, item.currency) }}</span>
                <span class="mise-queue-time">{{ t('mise.validFor', { seconds: Math.max(0, Math.floor((item.expiresAt - now) / 1000)) }) }}</span>
                <button type="button" class="mise-queue-remove" :aria-label="t('mise.queueRemove')" @click="queueRemove(item.ticket); refreshQueue()">×</button>
              </li>
            </ul>
            <p v-if="queueError" class="mise-error" role="alert">{{ queueError }}</p>
          </section>
        </section>
        <div v-if="orderNo" class="mise-form-card">
          <MisePaymentPanel :key="orderNo" @summary="paymentSummary = $event" />
        </div>
      </div>
      <aside v-if="product || paymentSummary?.order" class="mise-summary">
        <h2>{{ copy('orderSummary') }}</h2>
        <div class="mise-summary-product">
          <img v-if="productImage" class="mise-summary-image" :src="productImage" :alt="getLocalizedText(product?.title)" />
          <div><h3>{{ getLocalizedText(product?.title) }}</h3><p>{{ selectionLabel }}</p></div>
        </div>
        <p class="mise-supplier"><Truck :size="18" />{{ copy('deliveryAfterPayment') }}</p>
        <div v-if="targetAccount || enteredAccount" class="mise-target-account" aria-live="polite">
          <span>{{ t('mise.targetAccount') }}</span>
          <strong>{{ targetAccount || enteredAccount }}</strong>
          <small>{{ targetAccount ? t('mise.targetAccountSource') : t('mise.quoteAccount') }}</small>
        </div>
        <template v-if="paymentSummary?.order">
          <p class="mise-order-number">{{ t('payment.orderNo') }}：{{ paymentSummary.order.order_no }}</p>
          <PaymentAmountBreakdown class="mise-payment-breakdown"
            :order="paymentSummary.order" :payment-result="paymentSummary.paymentResult"
            :customer-fee-applied="paymentSummary.customerFeeApplied" :customer-fee-amount-display="paymentSummary.customerFeeAmountDisplay"
            :payable-amount-display="paymentSummary.payableAmountDisplay" :wallet-paid-display="paymentSummary.walletPaidDisplay"
            :online-pay-display="paymentSummary.onlinePayDisplay" :show-countdown="paymentSummary.showCountdown"
            :countdown-text="paymentSummary.countdownText" :polling-active="paymentSummary.pollingActive"
            :format-money="paymentSummary.formatMoney" :format-discount-money="paymentSummary.formatDiscountMoney"
            :has-discount-amount="paymentSummary.hasDiscountAmount" />
        </template>
        <template v-else>
          <div class="mise-summary-price"><span>{{ copy('quantity') }}: 1</span><strong>{{ price }}</strong></div>
          <p v-if="quote" class="mise-summary-countdown">{{ t('mise.validFor', { seconds: secondsLeft }) }}</p>
        </template>
      </aside>
    </div>
  </main>
</template>

<style scoped>
.mise-delivery-top-note{display:block;white-space:pre-wrap;overflow-wrap:anywhere;font-weight:400;line-height:1.6;color:var(--ui-text-muted);margin:0 0 22px}
.mise-delivery-top-note a{color:#1971c2;text-decoration:underline;text-underline-offset:2px}
.mise-target-account{display:flex;flex-direction:column;gap:7px;margin-top:22px;padding:16px;border:1px solid #b2dfcf;border-radius:8px;background:color-mix(in srgb,var(--ui-bg-elevated) 93%,#087f5b 7%);overflow-wrap:anywhere}.mise-target-account>span{font-size:13px;color:var(--ui-text-muted)}.mise-target-account>strong{font-size:18px;line-height:1.5}.mise-target-account>small{font-size:12px;line-height:1.6;color:var(--ui-text-muted)}
.mise-review{display:grid;gap:12px;border:1px solid var(--color-border);border-radius:8px;padding:14px;overflow-wrap:anywhere}.mise-review>div{display:grid;gap:4px}.mise-review dt{font-weight:600}.mise-review dd{color:var(--ui-text-muted)}
.mise-checkout-left{display:flex;flex-direction:column;gap:24px;min-width:0}.mise-steps{display:flex;gap:24px;list-style:none;padding:0 0 28px;margin:0 0 28px;border-bottom:1px solid #dee2e6}.mise-steps li{display:flex;align-items:center;gap:10px;color:var(--ui-text-muted);font-weight:600;font-size:14px}.mise-steps li>span{display:grid;place-items:center;width:28px;height:28px;border-radius:50%;background:var(--ui-bg-page);border:1px solid #dee2e6}.mise-steps .active{color:#1971c2}.mise-steps .active>span{background:#1971c2;border-color:#1971c2;color:white}.mise-steps .completed{color:#087f5b}.mise-steps .completed>span{background:#c3fae8;border-color:#c3fae8}.mise-submitted{display:flex;align-items:center;gap:9px;color:#087f5b;font-size:14px;line-height:1.6;margin:14px 0}.mise-summary{position:sticky;top:89px}.mise-summary-product{display:flex;gap:16px;align-items:center;margin-bottom:22px}.mise-summary-product>div{min-width:0}.mise-summary-product h3{font-size:18px!important;margin-bottom:8px!important;line-height:1.35}.mise-summary-product p{font-size:14px;color:var(--ui-text-muted)}.mise-summary-image{width:72px;height:72px;flex-shrink:0;object-fit:cover;border-radius:8px;border:1px solid #dee2e6}.mise-order-number{overflow-wrap:anywhere;font-size:13px}.mise-payment-breakdown{margin-top:24px;background:transparent!important;border:0!important;border-top:1px solid #dee2e6!important;border-radius:0!important;padding:22px 0 0!important}.mise-summary-countdown{font-size:13px;font-variant-numeric:tabular-nums}.mise-field :disabled{background:var(--ui-bg-page);opacity:.7}fieldset{min-width:0}@media(max-width:760px){.mise-summary{position:static}.mise-steps{gap:14px;justify-content:space-between}.mise-steps li{font-size:12px;gap:6px}.mise-steps li>span{width:25px;height:25px}}
.mise-checkout{max-width:1140px;margin:0 auto;padding:89px 16px 64px;color:var(--ui-text-primary);font-size:16px}.mise-back{display:inline-flex;align-items:center;gap:9px;color:#1971c2;margin-bottom:26px}.mise-checkout h1{font-size:36px;line-height:1.2;font-weight:750;letter-spacing:-.025em}.mise-intro{color:var(--ui-text-muted);line-height:1.7;margin:18px 0 30px}.mise-checkout-grid{display:grid;grid-template-columns:7fr 5fr;gap:32px;align-items:start}.mise-checkout-grid>*{min-width:0}.mise-form-card,.mise-summary{border:1px solid #dee2e6;border-radius:10px;background:var(--ui-bg-elevated);padding:30px}.mise-checkout h2{font-size:20px;font-weight:700;margin-bottom:22px}.mise-summary h3{font-size:22px;font-weight:700;margin-bottom:12px}.mise-summary>p{margin-top:14px;color:var(--ui-text-muted)}.mise-supplier{display:flex;gap:10px;align-items:center}.mise-summary-price{border-top:1px solid #dee2e6;margin-top:24px;padding-top:22px;display:flex;justify-content:space-between;gap:20px;align-items:center;flex-wrap:wrap}.mise-summary-price strong,.mise-price{font-size:24px;font-weight:700}.mise-field{display:flex;flex-direction:column;gap:8px;margin:20px 0}.mise-field>label{font-weight:600}.mise-field small{color:var(--ui-text-muted);font-weight:400;line-height:1.6;overflow-wrap:anywhere}.mise-field input,.mise-field textarea,.mise-field select{border:1px solid #ced4da;background:var(--ui-bg-page);border-radius:8px;padding:12px;width:100%;min-width:0}.mise-field textarea{resize:vertical;min-height:160px}.mise-consent{display:flex;align-items:flex-start;gap:10px;font-size:14px;line-height:1.7;margin:24px 0}.mise-consent input{margin-top:5px;flex-shrink:0}.mise-primary,.mise-secondary{min-height:44px;border-radius:9px;padding:11px 20px;font-weight:600;cursor:pointer}.mise-primary{width:100%;background:#1971c2;color:#fff;border:1px solid #1971c2}.mise-primary:hover:not(:disabled){background:#1864ab}.mise-secondary{background:var(--ui-bg-elevated);border:1px solid #ced4da}.mise-primary:disabled{opacity:.5;cursor:not-allowed}.mise-error{color:#c92a2a;margin:18px 0}.mise-loading{padding:24px 0;color:var(--ui-text-muted)}.mise-quote-actions{display:flex;flex-direction:column;gap:20px}@media(max-width:760px){.mise-checkout{padding:89px 16px 40px}.mise-checkout h1{font-size:28px}.mise-checkout-grid{grid-template-columns:1fr;gap:20px}.mise-form-card,.mise-summary{padding:22px}.mise-summary{grid-row:1}.mise-intro{font-size:15px}.mise-summary-price strong{font-size:21px}}
.mise-segmented{display:flex;gap:4px;background:var(--ui-bg-page,#f1f3f5);border-radius:9px;padding:5px}.mise-segmented label{position:relative;flex:1;cursor:pointer;text-align:center;border-radius:7px;padding:10px;font-weight:600}.mise-segmented label.selected{background:var(--ui-bg-elevated,#fff);box-shadow:0 2px 4px #0002}.mise-field .mise-segmented input{position:absolute;width:1px;height:1px;opacity:0;padding:0}.mise-segmented label:focus-within{outline:2px solid #1971c2;outline-offset:1px}.mise-verify-row{display:flex;justify-content:flex-end}.mise-primary.mise-verify{width:auto;min-width:108px}
.mise-order-actions{display:flex;gap:10px}.mise-order-actions .mise-primary{flex:1}.mise-order-actions .mise-secondary{width:auto;white-space:nowrap}
.mise-queue{margin-top:26px;border-top:1px solid #dee2e6;padding-top:20px}.mise-queue-head{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-bottom:14px}.mise-queue-head h3{font-size:16px;font-weight:700;margin:0}.mise-queue-pay{width:auto;white-space:nowrap;padding:9px 16px;font-size:14px}.mise-queue-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:8px}.mise-queue-item{display:flex;align-items:center;gap:10px;padding:10px 12px;border:1px solid #dee2e6;border-radius:8px;font-size:14px}.mise-queue-label{flex:1;min-width:0;overflow-wrap:anywhere}.mise-queue-amount{font-weight:600;white-space:nowrap}.mise-queue-time{color:var(--ui-text-muted);font-size:12px;white-space:nowrap;font-variant-numeric:tabular-nums}.mise-queue-remove{border:0;background:transparent;color:var(--ui-text-muted);font-size:20px;line-height:1;cursor:pointer;padding:0 4px}.mise-queue-remove:hover{color:#c92a2a}
</style>
