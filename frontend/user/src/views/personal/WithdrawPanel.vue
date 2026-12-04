<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { ArrowUpRight } from 'lucide-vue-next'
import { withdrawalAPI, type Withdrawal, type WithdrawalSummary } from '../../api/withdrawal'
import PanelHeading from '../../components/shared/PanelHeading.vue'
import VerificationCodeField from '../../components/VerificationCodeField.vue'
import { Button } from '../../components/ui/button'
import { Input } from '../../components/ui/input'
import { DialogRoot, DialogPortal, DialogOverlay, DialogContent, DialogTitle, DialogClose } from 'reka-ui'
const { t } = useI18n()
const summary = ref<WithdrawalSummary | null>(null)
const items = ref<Withdrawal[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(true)
const busy = ref(false)
const sending = ref(false)
const error = ref('')
const notice = ref('')
const amount = ref('20.00')
const channel = ref('alipay_account')
const recipient = ref('')
const receiptId = ref(0)
const draft = ref<Withdrawal | null>(null)
const code = ref('')
const countdown = ref(0)
const previewURL = ref('')
let requestId = crypto.randomUUID()
let countdownTimer: ReturnType<typeof setInterval> | undefined
let disposed = false
const qr = computed(() => channel.value === 'alipay_qr' || channel.value === 'wechat_qr')
const canApply = computed(() => !!summary.value?.policy.enabled && summary.value.sources_verified && !busy.value && !loading.value && !draft.value)
watch([amount, channel, recipient, receiptId], () => { if (!draft.value) requestId = crypto.randomUUID() })
watch(channel, () => { receiptId.value = 0; recipient.value = '' })
function fail(e: any) { error.value = e?.message || t('walletWithdraw.failed') }
async function load() {
  loading.value = true
  try { const { data } = await withdrawalAPI.list(page.value); if (disposed) return; items.value = data.data.items; total.value = data.data.total; summary.value = data.data.summary }
  catch (e) { fail(e) }
  finally { loading.value = false }
}
async function upload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]; if (!file || busy.value) return
  if (!['image/png', 'image/jpeg'].includes(file.type) || file.size > 2 * 1024 * 1024) { error.value = t('walletWithdraw.imageLimit'); input.value = ''; return }
  busy.value = true; error.value = ''
  try { const { data } = await withdrawalAPI.upload(file); receiptId.value = data.data.id }
  catch (e) { fail(e) }
  finally { busy.value = false; input.value = '' }
}
async function apply() {
  if (!canApply.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try { const { data } = await withdrawalAPI.apply({ request_id: requestId, amount: amount.value, channel: channel.value, recipient: recipient.value, receipt_id: qr.value ? receiptId.value : 0 }); draft.value = data.data; code.value = ''; await load() }
  catch (e) { fail(e) }
  finally { busy.value = false }
}
function openDraft(row: Withdrawal) { if (busy.value || row.status !== 'awaiting_email') return; draft.value = row; code.value = ''; error.value = '' }
async function sendCode() {
  if (!draft.value || sending.value || countdown.value > 0) return
  sending.value = true; error.value = ''
  try { await withdrawalAPI.sendCode(draft.value.id); countdown.value = 60; if (countdownTimer) clearInterval(countdownTimer); countdownTimer = setInterval(() => { countdown.value = Math.max(0, countdown.value - 1); if (!countdown.value && countdownTimer) clearInterval(countdownTimer) }, 1000) }
  catch (e) { fail(e) }
  finally { sending.value = false }
}
async function confirm() {
  if (!draft.value || busy.value) return
  busy.value = true; error.value = ''
  try { await withdrawalAPI.confirm(draft.value.id, code.value); draft.value = null; notice.value = t('walletWithdraw.confirmed'); requestId = crypto.randomUUID(); await load() }
  catch (e) { fail(e) }
  finally { code.value = ''; busy.value = false }
}
async function cancel(row: Withdrawal) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { await withdrawalAPI.cancel(row.id); if (draft.value?.id === row.id) { draft.value = null; code.value = '' }; notice.value = t('walletWithdraw.canceled'); requestId = crypto.randomUUID(); await load() }
  catch (e) { fail(e) }
  finally { busy.value = false }
}
async function viewReceipt(id: number) {
  try { const { data } = await withdrawalAPI.receipt(id); closePreview(); previewURL.value = URL.createObjectURL(data) }
  catch (e) { fail(e) }
}
function closePreview() { if (previewURL.value) URL.revokeObjectURL(previewURL.value); previewURL.value = '' }
async function changePage(delta: number) { page.value += delta; await load() }
onMounted(load)
onUnmounted(() => { disposed = true; closePreview(); if (countdownTimer) clearInterval(countdownTimer); code.value = '' })
</script>
<template>
  <section class="space-y-5" data-withdraw-panel>
    <PanelHeading :title="t('walletWithdraw.title')" :description="t('walletWithdraw.description')" :icon="ArrowUpRight" />
    <p v-if="error" role="alert" class="rounded-xl border border-destructive/30 bg-destructive/5 p-4 text-sm text-destructive">{{ error }}</p>
    <p v-if="notice" role="status" class="rounded-xl border bg-muted/30 p-4 text-sm">{{ notice }}</p>
    <div v-if="summary" class="grid gap-3 sm:grid-cols-3">
      <div v-for="field in (['available_balance', 'frozen_balance', 'withdrawable_balance'] as const)" :key="field" class="rounded-xl border bg-card p-5">
        <p class="text-sm text-muted-foreground">{{ t(`walletWithdraw.${field}`) }}</p><p class="mt-2 text-2xl font-bold tabular-nums">¥{{ summary[field] }}</p>
      </div>
    </div>
    <p class="text-sm leading-6 text-muted-foreground">{{ t('walletWithdraw.sourceRules') }}</p>
    <p v-if="summary && !summary.policy.enabled" class="rounded-xl border bg-muted/40 p-4 text-sm">{{ t('walletWithdraw.disabled') }}</p>
    <p v-else-if="summary && !summary.sources_verified" class="rounded-xl border p-4 text-sm" role="alert">{{ t('walletWithdraw.unverifiedSources') }}</p>
    <form v-if="!draft && summary?.policy.enabled" class="grid gap-4 rounded-2xl border bg-card p-6 sm:grid-cols-2" @submit.prevent="apply">
      <label class="grid gap-2 text-sm">{{ t('walletWithdraw.amount') }}<Input v-model="amount" inputmode="decimal" required :disabled="busy" /></label>
      <label class="grid gap-2 text-sm">{{ t('walletWithdraw.channel') }}
        <select v-model="channel" class="h-10 rounded-md border bg-background px-3" :disabled="busy"><option v-for="item in summary.policy.channels" :key="item" :value="item">{{ t(`walletWithdraw.channels.${item}`) }}</option></select>
      </label>
      <label v-if="!qr" class="grid gap-2 text-sm sm:col-span-2">{{ t(channel === 'wechat_group' ? 'walletWithdraw.groupContact' : 'walletWithdraw.recipient') }}<Input v-model="recipient" maxlength="200" required :disabled="busy" /></label>
      <label v-else class="grid gap-2 text-sm sm:col-span-2">{{ t('walletWithdraw.receipt') }}<input type="file" accept="image/png,image/jpeg" :disabled="busy" @change="upload"><span class="text-xs text-muted-foreground">{{ receiptId ? t('walletWithdraw.uploaded') : t('walletWithdraw.imageLimit') }}</span></label>
      <p class="text-sm text-muted-foreground sm:col-span-2">{{ t('walletWithdraw.feeRule', { minimum: summary.policy.minimum_amount, percent: summary.policy.fee_percent, fixed: summary.policy.fee_fixed }) }}</p>
      <Button type="submit" class="sm:col-span-2" :disabled="!canApply || (qr && !receiptId)">{{ busy ? t('walletWithdraw.working') : t('walletWithdraw.reviewApplication') }}</Button>
    </form>
    <form v-if="draft" class="space-y-4 rounded-2xl border bg-card p-6" @submit.prevent="confirm">
      <h3 class="text-lg font-bold">{{ t('walletWithdraw.confirmTitle') }}</h3>
      <dl class="grid gap-3 sm:grid-cols-3"><div><dt class="text-sm text-muted-foreground">{{ t('walletWithdraw.amount') }}</dt><dd>¥{{ draft.debit }}</dd></div><div><dt class="text-sm text-muted-foreground">{{ t('walletWithdraw.fee') }}</dt><dd>¥{{ draft.fee }}</dd></div><div><dt class="text-sm text-muted-foreground">{{ t('walletWithdraw.payout') }}</dt><dd class="text-xl font-bold">¥{{ draft.payout }}</dd></div></dl>
      <p class="text-sm">{{ t(`walletWithdraw.channels.${draft.channel}`) }} · {{ draft.recipient }}</p>
      <Button v-if="draft.receipt_id" type="button" variant="outline" @click="viewReceipt(draft.receipt_id)">{{ t('walletWithdraw.viewReceipt') }}</Button>
      <VerificationCodeField v-model="code" :label="t('walletWithdraw.emailCode')" :sending="sending" :send-disabled="busy" :countdown="countdown" required @send="sendCode" />
      <p class="text-sm text-muted-foreground">{{ t('walletWithdraw.freezeNotice') }}</p>
      <div class="flex flex-wrap gap-3"><Button type="submit" :disabled="busy || sending || !/^\d{6}$/.test(code)">{{ t('walletWithdraw.confirmAndFreeze') }}</Button><Button type="button" variant="outline" :disabled="busy || sending" @click="cancel(draft)">{{ t('walletWithdraw.cancel') }}</Button></div>
    </form>
    <div class="space-y-3 rounded-2xl border bg-card p-6">
      <h3 class="text-lg font-semibold">{{ t('walletWithdraw.history') }}</h3>
      <p v-if="!loading && !items.length" class="text-sm text-muted-foreground">{{ t('walletWithdraw.empty') }}</p>
      <article v-for="row in items" :key="row.id" class="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
        <div><p class="font-semibold">#{{ row.id }} · ¥{{ row.amount }} <span class="ml-2 text-sm font-normal">{{ t(`walletWithdraw.status.${row.status}`) }}</span></p><p class="mt-1 text-sm text-muted-foreground">{{ t(`walletWithdraw.channels.${row.channel}`) }} · {{ t('walletWithdraw.payout') }} ¥{{ row.payout }}</p><p v-if="row.admin_note" class="mt-1 text-sm">{{ row.admin_note }}</p></div>
        <div class="flex gap-2"><Button v-if="row.status === 'awaiting_email'" size="sm" variant="outline" :disabled="busy" @click="openDraft(row)">{{ t('walletWithdraw.continue') }}</Button><Button v-if="['awaiting_email','pending'].includes(row.status)" size="sm" variant="outline" :disabled="busy || sending" @click="cancel(row)">{{ t('walletWithdraw.cancel') }}</Button></div>
      </article>
      <div v-if="total > 20" class="flex justify-between pt-3"><Button variant="outline" :disabled="page === 1 || loading" @click="changePage(-1)">{{ t('walletWithdraw.previous') }}</Button><span>{{ page }}</span><Button variant="outline" :disabled="page * 20 >= total || loading" @click="changePage(1)">{{ t('walletWithdraw.next') }}</Button></div>
    </div>
    <DialogRoot :open="!!previewURL" @update:open="(value: boolean) => { if (!value) closePreview() }"><DialogPortal><DialogOverlay class="fixed inset-0 z-50 bg-black/60" /><DialogContent :aria-describedby="undefined" class="fixed left-1/2 top-1/2 z-50 w-[calc(100%-2rem)] max-w-lg -translate-x-1/2 -translate-y-1/2 rounded-xl border bg-card p-5"><DialogTitle class="mb-3 font-semibold">{{ t('walletWithdraw.receipt') }}</DialogTitle><img :src="previewURL" :alt="t('walletWithdraw.receipt')" class="mx-auto max-h-[70vh] w-auto max-w-full object-contain"><DialogClose as-child><Button class="mt-3 w-full">{{ t('walletWithdraw.close') }}</Button></DialogClose></DialogContent></DialogPortal></DialogRoot>
  </section>
</template>
