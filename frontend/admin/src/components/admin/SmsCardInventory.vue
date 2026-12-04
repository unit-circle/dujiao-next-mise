<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Copy, Eye, EyeOff, LoaderCircle, Ban } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { smsReceiveAdminAPI, type SmsCard } from '@/api/smsReceive'
import { canVoidSmsCard, smsCardVoidReason } from '@/utils/smsReceive'
import { confirmAction } from '@/utils/confirm'
import { useAdminAuthStore } from '@/stores/auth'

const props = defineProps<{ cards: SmsCard[]; disabled?: boolean }>()
const emit = defineEmits<{ updated: [] }>()
const { t, locale } = useI18n()
const auth = useAdminAuthStore()
const canReveal = computed(() => auth.hasPermission('POST:/admin/sms-receive/cards/:id/reveal'))
const canVoid = computed(() => auth.hasPermission('POST:/admin/sms-receive/cards/:id/void'))
const revealed = ref<Record<number, string>>({})
const copied = ref<number | null>(null)
const busy = ref('')
const error = ref('')
const notice = ref('')
let revision = 0
function clearCodes() { revision++; revealed.value = {}; copied.value = null }
watch(() => props.cards, clearCodes)
onBeforeUnmount(clearCodes)
const count = (value?: number) => Number.isSafeInteger(value) && Number(value) >= 0 ? String(value) : '—'
const date = (value?: string | null) => value && Number.isFinite(Date.parse(value)) ? new Date(value).toLocaleString(locale.value) : '—'
const state = (value: string) => ['active', 'redeemed', 'disabled', 'expired'].includes(value) ? value : 'unknown'

async function run(action: string, task: (version: number) => Promise<void>) {
  if (busy.value || props.disabled) return
  const version = revision
  busy.value = action; error.value = ''; notice.value = ''
  try { await task(version) }
  catch (e: any) { if (version === revision) error.value = e?.message || t('smsReceive.failed') }
  finally { busy.value = '' }
}
async function fullCode(card: SmsCard, version: number): Promise<string | null> {
  if (!canReveal.value) return null
  if (revealed.value[card.id]) return revealed.value[card.id]!
  const { data } = await smsReceiveAdminAPI.revealCard(card.id)
  if (version !== revision) return null
  if (typeof data.data?.code !== 'string' || !data.data.code.trim()) throw new Error(t('smsReceive.failed'))
  return data.data.code
}
async function toggle(card: SmsCard) {
  if (revealed.value[card.id]) { delete revealed.value[card.id]; copied.value = null; return }
  await run(`reveal:${card.id}`, async version => {
    const code = await fullCode(card, version)
    if (code) revealed.value[card.id] = code
  })
}
async function copy(card: SmsCard) {
  await run(`copy:${card.id}`, async version => {
    const code = await fullCode(card, version)
    if (!code) return
    try { await navigator.clipboard.writeText(code) }
    catch { throw new Error(t('smsReceive.copyFailed')) }
    if (version === revision) copied.value = card.id
  })
}
async function voidCard(card: SmsCard) {
  if (!canVoid.value || !canVoidSmsCard(card)) return
  await run(`void:${card.id}`, async version => {
    const confirmed = await confirmAction({
      title: t('smsReceive.voidTitle'),
      description: t('smsReceive.voidConfirm', { id: card.id, code: card.code_masked, count: card.available_uses }),
      confirmText: t('smsReceive.voidAction'), variant: 'destructive',
    })
    if (!confirmed || version !== revision) return
    const { data } = await smsReceiveAdminAPI.voidCard(card.id)
    if (version !== revision) return
    if (data.data?.id !== card.id || data.data?.status !== 'disabled' || data.data?.available_uses !== 0) throw new Error(t('smsReceive.failed'))
    delete revealed.value[card.id]; copied.value = null
    notice.value = t('smsReceive.voided')
    emit('updated')
  })
}
</script>

<template>
  <div class="space-y-3">
    <p class="text-sm leading-6 text-muted-foreground">{{ t('smsReceive.cardInventoryHint') }}</p>
    <p v-if="error" role="alert" class="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm text-destructive">{{ error }}</p>
    <p v-if="notice" role="status" class="rounded-lg border border-emerald-200 bg-emerald-50 p-3 text-sm text-emerald-800">{{ notice }}</p>
    <div class="overflow-x-auto rounded-xl border bg-card">
      <table class="w-full text-left text-sm">
        <thead class="bg-muted/50 text-muted-foreground"><tr>
          <th class="p-4">{{ t('smsReceive.code') }}</th><th class="p-4">{{ t('smsReceive.cardBalance') }}</th><th class="p-4">{{ t('smsReceive.state') }}</th><th class="p-4">{{ t('smsReceive.redeemer') }}</th><th class="p-4">{{ t('smsReceive.actions') }}</th>
        </tr></thead>
        <tbody>
          <tr v-for="card in cards" :key="card.id" class="border-t" :data-card-id="card.id">
            <td class="min-w-60 max-w-sm p-4 align-top">
              <div class="break-all font-mono text-sm" :data-card-code="card.id">{{ revealed[card.id] || card.code_masked }}</div>
              <p class="mt-2 text-xs text-muted-foreground">#{{ card.id }} · {{ card.name || '—' }}</p>
              <p class="mt-1 text-xs text-muted-foreground">{{ t('smsReceive.expiry') }}: {{ date(card.expires_at) }}</p>
              <div v-if="canReveal" class="mt-3 flex flex-wrap gap-2">
                <Button type="button" size="sm" variant="outline" :disabled="Boolean(busy) || disabled" :data-card-reveal="card.id" @click="toggle(card)"><EyeOff v-if="revealed[card.id]" :size="14" /><Eye v-else :size="14" />{{ t(revealed[card.id] ? 'smsReceive.hideCode' : 'smsReceive.revealCode') }}</Button>
                <Button type="button" size="sm" variant="outline" :disabled="Boolean(busy) || disabled" :data-card-copy="card.id" @click="copy(card)"><Copy :size="14" />{{ t(copied === card.id ? 'smsReceive.copied' : 'smsReceive.copyCode') }}</Button>
              </div>
            </td>
            <td class="min-w-60 p-4 align-top">
              <p class="font-semibold">{{ t('smsReceive.cardAvailable', { count: count(card.available_uses) }) }}</p>
              <dl class="mt-2 grid grid-cols-2 gap-x-4 gap-y-1 text-xs text-muted-foreground">
                <div>{{ t('smsReceive.cardTotal', { count: count(card.total_uses) }) }}</div>
                <div>{{ t('smsReceive.cardCharged', { count: count(card.charged_uses) }) }}</div>
                <div>{{ t('smsReceive.cardReserved', { count: count(card.reserved_uses) }) }}</div>
                <div>{{ t('smsReceive.cardFrozen', { count: count(card.frozen_uses) }) }}</div>
                <div>{{ t('smsReceive.cardVoided', { count: count(card.voided_uses) }) }}</div>
                <div>{{ t('smsReceive.cardRefunded', { count: count(card.refunded_uses) }) }}</div>
              </dl>
            </td>
            <td class="whitespace-nowrap p-4 align-top">{{ t(`smsReceive.status.${state(card.status)}`) }}</td>
            <td class="p-4 align-top">{{ card.redeemed_user_id || '—' }}</td>
            <td class="min-w-52 max-w-xs p-4 align-top">
              <template v-if="card.order_id">
                <router-link :to="{ path: '/after-sales' }" class="font-medium text-primary underline">{{ t('smsReceive.openAftersales') }}</router-link>
                <p class="mt-2 text-xs leading-5 text-muted-foreground">{{ t('smsReceive.voidReasons.order_requires_aftersales') }}</p>
              </template>
              <template v-else>
                <Button v-if="canVoid" type="button" size="sm" variant="outline" class="text-destructive" :disabled="Boolean(busy) || disabled || !canVoidSmsCard(card)" :data-card-void="card.id" @click="voidCard(card)"><LoaderCircle v-if="busy === `void:${card.id}`" :size="14" class="animate-spin" /><Ban v-else :size="14" />{{ t('smsReceive.voidAction') }}</Button>
                <p v-if="!canVoidSmsCard(card)" class="mt-2 text-xs leading-5 text-muted-foreground">{{ t(`smsReceive.voidReasons.${smsCardVoidReason(card)}`) }}</p>
              </template>
            </td>
          </tr>
          <tr v-if="!cards.length"><td colspan="5" class="p-10 text-center text-muted-foreground">{{ t('smsReceive.empty') }}</td></tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
