<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { ArrowDownToLine, RefreshCw } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { userApi } from '../api/client'
import { useUserAuthStore } from '../stores/userAuth'

const emit = defineEmits<{ transferred: [] }>()
const { t } = useI18n()
const auth = useUserAuthStore()
const route = useRoute()
const available = ref('0.00')
const loading = ref(false)
const busy = ref(false)
const all = ref(true)
const amount = ref('')
const error = ref('')
const success = ref('')
const needsReauth = ref(false)
let requestID = ''
let requestAmount = ''
let alive = true
let sequence = 0
const current = (token: string) => alive && auth.token === token && localStorage.getItem('user_token') === token

async function refresh() {
  const token = auth.token
  const call = ++sequence
  if (!token) { available.value = '0.00'; return }
  loading.value = true
  try {
    const response = await userApi.get('/me/wallet/commission-transfer', { headers: { Authorization: `Bearer ${token}` }, silentBusinessError: true })
    if (!current(token) || call !== sequence) return
    available.value = response.data.data?.available_amount || '0.00'
  } catch (cause: unknown) {
    if (current(token) && call === sequence) error.value = cause instanceof Error ? cause.message : t('commissionTransfer.loadFailed')
  } finally {
    if (alive && call === sequence) loading.value = false
  }
}

async function transfer() {
  if (busy.value || loading.value) return
  const token = auth.token
  if (!current(token)) return
  const value = all.value ? '' : amount.value.trim()
  if (!all.value && (!/^(0|[1-9]\d{0,11})(\.\d{1,2})?$/.test(value) || Number(value) <= 0)) {
    error.value = t('commissionTransfer.invalidAmount'); return
  }
  error.value = ''; success.value = ''; needsReauth.value = false
  // Keep the same request id after a network failure; retrying cannot credit twice.
  if (!requestID || requestAmount !== value) { requestID = crypto.randomUUID(); requestAmount = value }
  busy.value = true
  try {
    const response = await userApi.post('/me/wallet/commission-transfer', { request_id: requestID, ...(value ? { amount: value } : {}) }, {
      headers: { Authorization: `Bearer ${token}` }, silentBusinessError: true,
    })
    if (!current(token)) return
    const credited = response.data.data?.amount || '0.00'
    success.value = t('commissionTransfer.success', { amount: credited })
    requestID = ''; requestAmount = ''; amount.value = ''
    emit('transferred')
    await refresh()
  } catch (cause: unknown) {
    if (!current(token)) return
    error.value = cause instanceof Error ? cause.message : t('commissionTransfer.failed')
    needsReauth.value = (cause as { statusCode?: number })?.statusCode === 403
  } finally {
    if (alive && auth.token === token) busy.value = false
  }
}

function reauthenticate() { void auth.logout(`/auth/login?redirect=${encodeURIComponent(route.fullPath)}`) }
watch(() => auth.token, () => {
  sequence++; requestID = ''; requestAmount = ''; error.value = ''; success.value = ''; needsReauth.value = false; busy.value = false; available.value = '0.00'
  void refresh()
}, { immediate: true })
onUnmounted(() => { alive = false; sequence++ })
defineExpose({ refresh })
</script>

<template>
  <section class="commission-card" data-testid="commission-transfer-card" :aria-busy="busy || loading">
    <div class="commission-heading"><h2>{{ t('commissionTransfer.title') }}</h2><button type="button" :disabled="busy || loading" :aria-label="t('commissionTransfer.refresh')" @click="refresh"><RefreshCw :size="15" /></button></div>
    <p class="commission-available"><span>{{ t('commissionTransfer.available') }}</span><strong>{{ loading ? '—' : available }} CNY</strong></p>
    <p class="commission-description">{{ t('commissionTransfer.description') }}</p>
    <form class="commission-form" @submit.prevent="transfer">
      <label class="commission-check"><input v-model="all" type="checkbox" :disabled="busy" />{{ t('commissionTransfer.all') }}</label>
      <label v-if="!all" class="commission-amount"><span>{{ t('commissionTransfer.amount') }}</span><input v-model="amount" type="text" inputmode="decimal" autocomplete="off" :disabled="busy" :placeholder="t('commissionTransfer.placeholder')" /></label>
      <p v-if="error" class="commission-error" role="alert">{{ error }}</p>
      <p v-if="success" class="commission-success" role="status">{{ success }}</p>
      <Button v-if="needsReauth" type="button" variant="outline" :disabled="busy" @click="reauthenticate">{{ t('commissionTransfer.reauthenticate') }}</Button>
      <Button v-else type="submit" :disabled="busy || loading || Number(available) <= 0"><ArrowDownToLine :size="16" aria-hidden="true" />{{ busy ? t('commissionTransfer.submitting') : t('commissionTransfer.submit') }}</Button>
    </form>
    <p class="commission-note">{{ t('commissionTransfer.note') }}</p>
  </section>
</template>

<style scoped>
.commission-card{width:100%;max-width:520px;border:1px solid var(--ui-border);border-radius:8px;padding:20px;background:var(--ui-bg-elevated)}.commission-heading{display:flex;align-items:center;justify-content:space-between;gap:12px}.commission-heading h2{font-size:15px;font-weight:650}.commission-heading button{padding:6px;border-radius:5px;color:var(--ui-text-muted)}.commission-heading button:disabled{opacity:.4}.commission-available{display:flex;justify-content:space-between;align-items:center;gap:16px;margin:16px 0 10px;font-size:13px}.commission-available strong{font-size:19px;font-variant-numeric:tabular-nums}.commission-description,.commission-note{font-size:12px;line-height:1.7;color:var(--ui-text-muted)}.commission-form{display:grid;gap:12px;margin-top:17px}.commission-check{display:flex;gap:8px;align-items:center;font-size:13px}.commission-check input{accent-color:var(--ui-primary);width:15px;height:15px}.commission-amount{display:grid;gap:7px;font-size:13px}.commission-amount input{border:1px solid var(--ui-border);border-radius:6px;padding:9px 11px;background:var(--ui-bg);color:var(--ui-text)}.commission-form button{justify-self:start;min-height:36px}.commission-error{font-size:13px;color:var(--ui-danger);line-height:1.6}.commission-success{font-size:13px;color:var(--ui-success,#14804a);line-height:1.6}.commission-note{border-top:1px solid var(--ui-border);padding-top:12px;margin-top:15px}@media(max-width:600px){.commission-card{max-width:none;padding:18px}.commission-available{align-items:start;flex-direction:column;gap:6px}}
</style>
