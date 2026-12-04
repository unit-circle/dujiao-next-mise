<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { LogOut, Monitor, RefreshCw } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import SecuritySectionCard from './SecuritySectionCard.vue'
import { userSessionsAPI, type UserSession } from '../../api/userSessions'
import { useUserAuthStore } from '../../stores/userAuth'
import { useConfirmDialog } from '../../composables/useConfirmDialog'

const { t, locale } = useI18n()
const auth = useUserAuthStore()
const { confirm } = useConfirmDialog()
const items = ref<UserSession[]>([])
const loading = ref(false)
const loaded = ref(false)
const busy = ref('')
const error = ref('')
const notice = ref('')
let alive = true
let loadSequence = 0
const matchesSession = (token: string) => auth.token === token && localStorage.getItem('user_token') === token
const isCurrent = (token: string) => alive && matchesSession(token)
const authMethodLabel = (method: string) => {
  const labels: Record<string, string> = {
    password: 'accountConsole.authMethods.password',
    passkey: 'accountConsole.authMethods.passkey',
    google: 'accountConsole.authMethods.google',
    telegram: 'accountConsole.authMethods.telegram',
    email_otp: 'accountConsole.authMethods.emailCode',
  }
  return labels[method] ? t(labels[method]) : ''
}
const date = (value: string) => {
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? '—' : parsed.toLocaleString(locale.value)
}

async function load() {
  const token = auth.token
  const sequence = ++loadSequence
  loading.value = true
  error.value = ''
  try {
    const response = await userSessionsAPI.list()
    if (!isCurrent(token) || sequence !== loadSequence) return
    const rows = response.data.data?.items
    if (!Array.isArray(rows)) throw new Error('invalid_session_response')
    items.value = rows
    loaded.value = true
  } catch {
    if (isCurrent(token) && sequence === loadSequence) error.value = t('accountConsole.sessionsLoadFailed')
  } finally {
    if (alive && sequence === loadSequence) loading.value = false
  }
}

async function revoke(item?: UserSession) {
  if (busy.value || loading.value) return
  const token = auth.token
  busy.value = item?.id || 'all'
  error.value = ''
  notice.value = ''
  try {
    const accepted = await confirm({
      title: t(item ? 'accountConsole.revokeSessionTitle' : 'accountConsole.revokeAllTitle'),
      message: t(item ? 'accountConsole.revokeSessionConfirm' : 'accountConsole.revokeAllConfirm'),
      confirmText: t(item ? 'accountConsole.revokeSession' : 'accountConsole.revokeAll'),
    })
    if (!accepted || !isCurrent(token)) return
    const response = item ? await userSessionsAPI.revoke(item.id) : await userSessionsAPI.revokeAll()
    if (!matchesSession(token)) return
    if (response.data.data?.revoked !== true) throw new Error('session_not_revoked')
    if (!item || item.current || response.data.data.current === true) {
      auth.clearAuthForToken(token, '/auth/login')
      return
    }
    if (!alive) return
    notice.value = t('accountConsole.sessionRevoked')
    await load()
  } catch {
    if (isCurrent(token)) error.value = t('accountConsole.sessionsActionFailed')
  } finally {
    if (alive) busy.value = ''
  }
}

watch(() => auth.token, token => {
  items.value = []
  loaded.value = false
  notice.value = ''
  error.value = ''
  loadSequence++
  if (token) void load()
}, { immediate: true })
onUnmounted(() => { alive = false; loadSequence++ })
</script>

<template>
  <SecuritySectionCard section="sessions" :title="t('accountConsole.sessionsTitle')" :description="t('accountConsole.sessionsDescription')" :status="loaded ? String(items.length) : undefined" :icon="Monitor">
    <template #actions><Button type="button" variant="outline" size="icon" class="sessions-refresh" :disabled="loading || !!busy" :aria-label="t('accountConsole.refresh')" @click="load"><RefreshCw :size="17" :class="{ 'animate-spin': loading }" aria-hidden="true" /></Button></template>
    <Alert v-if="error" variant="destructive" class="mb-4" role="alert"><AlertDescription>{{ error }}</AlertDescription></Alert>
    <p v-if="notice" class="sessions-notice" role="status">{{ notice }}</p>
    <p v-if="loading && !loaded" class="sessions-empty" aria-live="polite">{{ t('common.loading') }}</p>
    <p v-else-if="loaded && !items.length" class="sessions-empty">{{ t('accountConsole.sessionsEmpty') }}</p>
    <ul v-if="items.length" class="sessions-list" :aria-busy="loading" data-testid="active-session-list">
      <li v-for="item in items" :key="item.id" :data-session-id="item.id">
        <div class="session-device-icon" :class="{ current: item.current }"><Monitor :size="20" aria-hidden="true" /></div>
        <div class="session-content">
          <div class="session-title"><strong>{{ item.device_label || t('accountConsole.unknownDevice') }}</strong><span v-if="item.current" class="session-current">{{ t('accountConsole.currentDevice') }}</span><span v-if="authMethodLabel(item.auth_method)" class="session-method">{{ authMethodLabel(item.auth_method) }}</span></div>
          <p v-if="item.ip_address">{{ t('accountConsole.ipAddress') }}: {{ item.ip_address }}</p>
          <div class="session-dates"><p>{{ t('accountConsole.loginTime') }}: {{ date(item.created_at) }}</p><p>{{ t('accountConsole.lastActive') }}: {{ date(item.last_seen_at) }}</p><p>{{ t('accountConsole.expiresAt') }}: {{ date(item.expires_at) }}</p></div>
        </div>
        <Button type="button" variant="ghost" size="sm" class="session-revoke" :disabled="!!busy || loading" @click="revoke(item)"><LogOut :size="15" aria-hidden="true" />{{ busy === item.id ? t('common.loading') : t('accountConsole.revokeSession') }}</Button>
      </li>
    </ul>
    <div class="sessions-footer"><Button type="button" variant="ghost" class="session-revoke" :disabled="!!busy || loading || !loaded" data-testid="revoke-all-sessions" @click="revoke()">{{ busy === 'all' ? t('common.loading') : t('accountConsole.revokeAll') }}</Button></div>
  </SecuritySectionCard>
</template>

<style scoped>
:deep(.security-section-heading){position:relative;padding-right:46px}.sessions-refresh{position:absolute;right:0;top:0}.sessions-list{display:grid;gap:12px}.sessions-list>li{display:flex;align-items:flex-start;gap:12px;padding:14px;border:1px solid var(--ui-border);border-radius:5px;min-width:0}.session-device-icon{display:grid;place-items:center;flex-shrink:0;width:34px;height:34px;border-radius:7px;background:var(--ui-bg-soft);color:var(--ui-text-muted)}.session-device-icon.current{background:var(--ui-success-soft);color:var(--ui-success)}.session-content{flex:1;min-width:0}.session-title{display:flex;gap:8px;align-items:center;flex-wrap:wrap}.session-title strong{font-size:14px;overflow-wrap:anywhere}.session-method{font-size:10px;padding:1px 7px;border:1px solid var(--ui-border);border-radius:10px}.session-current{font-size:10px;padding:2px 7px;border-radius:10px;background:var(--ui-success-soft);color:var(--ui-success)}.session-content p{font-size:12px;line-height:1.6;color:var(--ui-text-muted);overflow-wrap:anywhere;margin-top:4px}.session-dates{display:flex;flex-wrap:wrap;gap:0 14px}.session-revoke{color:var(--ui-danger,#e03131)}.sessions-footer{display:flex;justify-content:flex-end;margin-top:16px}.sessions-empty{font-size:13px;color:var(--ui-text-muted);padding:8px 0}.sessions-notice{color:var(--ui-success);font-size:13px;margin-bottom:12px}
@media(max-width:600px){.sessions-list>li{flex-wrap:wrap}.session-content{flex-basis:calc(100% - 46px)}.session-revoke{margin-left:auto}.session-dates{display:block}}
</style>
