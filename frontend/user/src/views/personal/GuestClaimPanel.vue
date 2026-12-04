<template>
  <section class="guest-claim" aria-labelledby="guest-claim-title">
    <div class="guest-claim-heading"><h2 id="guest-claim-title"><Download :size="22" />{{ t('accountConsole.guest.title') }}</h2><button type="button" @click="useOtherEmail">{{ t('accountConsole.guest.otherEmail') }}</button></div>
    <p>{{ t('accountConsole.guest.description') }}</p>
    <p v-if="loading" role="status">{{ t('common.loading') }}</p>
    <p v-else-if="showSummary">{{ t('accountConsole.guest.available', { count: summary?.claimable_orders || 0 }) }}</p>
    <p v-if="showSummary && summary?.guest_wallet_supported">{{ t('accountConsole.guest.balance', { amount: summary.claimable_balance || '0.00', currency: summary.currency || 'CNY' }) }}</p>
    <form @submit.prevent="claim" class="guest-claim-form">
      <label>{{ t('accountConsole.guest.email') }}<Input v-model="email" type="email" autocomplete="email" :disabled="busy" required maxlength="254" /></label>
      <div class="guest-code"><label>{{ t('accountConsole.guest.code') }}<Input v-model="code" autocomplete="one-time-code" inputmode="numeric" maxlength="6" :disabled="busy" /></label><Button type="button" variant="outline" :disabled="busy || cooldown > 0 || !email" @click="sendCode">{{ cooldown > 0 ? t('accountConsole.guest.retry', { seconds: cooldown }) : t('accountConsole.guest.sendCode') }}</Button></div>
      <p class="guest-claim-note">{{ t('accountConsole.guest.proofNote') }}</p>
      <p v-if="error" role="alert" class="text-destructive">{{ error }}</p><p v-if="message" role="status" class="text-emerald-700">{{ message }}</p>
      <Button :disabled="busy || code.length !== 6 || !email" type="submit">{{ busy ? t('common.loading') : t('accountConsole.guest.claim') }}</Button>
    </form>
  </section>
</template>
<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Download } from 'lucide-vue-next'
import { Input } from '@/components/ui/input'
import { Button } from '@/components/ui/button'
import { userApi } from '@/api/client'
const { t } = useI18n()
const emit = defineEmits<{ claimed: [] }>()
const summary = ref<{email: string; claimable_orders: number; guest_wallet_supported?: boolean; claimable_balance?: string; currency?: string} | null>(null)
const email = ref(''), code = ref(''), error = ref(''), message = ref('')
const loading = ref(true), busy = ref(false), editing = ref(false), cooldown = ref(0)
const showSummary = computed(() => !editing.value && email.value.trim().toLowerCase() === summary.value?.email.toLowerCase())
let timer: ReturnType<typeof setInterval> | undefined
let disposed = false
const currentToken = () => localStorage.getItem('user_token') || ''
async function load() {
  const token = currentToken()
  try {
    const res = await userApi.get('/me/guest-orders')
    if (disposed || token !== currentToken()) return
    summary.value = res.data.data
    if (!email.value) email.value = summary.value?.email || ''
  } catch { if (!disposed && token === currentToken()) error.value = t('accountConsole.guest.loadFailed') }
  finally { if (!disposed && token === currentToken()) loading.value = false }
}
function useOtherEmail() { if (busy.value) return; editing.value = true; email.value = ''; code.value = ''; message.value = ''; error.value = '' }
async function sendCode() {
  if (busy.value || cooldown.value) return
  busy.value = true; error.value = ''; message.value = ''
  const token = currentToken()
  try {
    await userApi.post('/me/guest-orders/send-code', { email: email.value.trim() })
    if (disposed || token !== currentToken()) return
    cooldown.value = 60; message.value = t('accountConsole.guest.sent')
    if (timer) clearInterval(timer)
    timer = setInterval(() => { if (cooldown.value > 0) cooldown.value--; else if (timer) clearInterval(timer) }, 1000)
  } catch (e: any) { if (!disposed && token === currentToken()) error.value = e.message || t('accountConsole.guest.failed') }
  finally { if (!disposed) busy.value = false }
}
async function claim() {
  if (busy.value || code.value.length !== 6) return
  busy.value = true; error.value = ''; message.value = ''
  const token = currentToken()
  try {
    const res = await userApi.post('/me/guest-orders/claim', {email: email.value.trim(), code: code.value})
    if (disposed || token !== currentToken()) return
    code.value = ''; message.value = t('accountConsole.guest.success', {count: res.data.data.claimed_orders})
    if (Number(res.data.data.transferred_amount) > 0) message.value += ' ' + t('accountConsole.guest.transferred', { amount: res.data.data.transferred_amount, currency: res.data.data.currency || 'CNY' })
    emit('claimed'); await load()
  } catch (e: any) { if (!disposed && token === currentToken()) error.value = e.message || t('accountConsole.guest.failed') }
  finally { if (!disposed) busy.value = false }
}
onMounted(load)
onUnmounted(() => { disposed = true; if (timer) clearInterval(timer) })
</script>
<style scoped>
.guest-claim{border:1px solid var(--ui-border);border-radius:10px;padding:24px;background:var(--ui-bg-elevated);color:var(--ui-text-primary)}.guest-claim-heading{display:flex;justify-content:space-between;align-items:center;gap:16px;flex-wrap:wrap}.guest-claim-heading h2{display:flex;align-items:center;gap:12px;font-size:20px;font-weight:700}.guest-claim-heading button{color:var(--ui-accent);font-weight:600}.guest-claim>p{margin-top:14px;color:var(--ui-text-muted)}.guest-claim-form{display:grid;gap:16px;margin-top:18px;max-width:640px}.guest-claim-form label{display:grid;gap:7px;font-weight:600}.guest-code{display:flex;align-items:end;gap:12px}.guest-code label{flex:1;min-width:0}.guest-claim-note{font-size:13px;color:var(--ui-text-muted)}.guest-claim-form>button{justify-self:start}@media(max-width:480px){.guest-claim{padding:18px}.guest-code{align-items:stretch;flex-direction:column}}
</style>
