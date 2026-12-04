<template>
  <SecuritySectionCard v-if="enabled" section="passkey" data-testid="passkey-section" :title="t('passkey.title')" :description="t('passkey.description')" :icon="Fingerprint"
    :status="loading ? t('common.loading') : !loaded ? t('passkey.loadFailed') : t(items.length ? 'personalCenter.security.twofa.statusEnabled' : 'personalCenter.security.twofa.statusDisabled')"
    :tone="loaded && items.length ? 'success' : 'neutral'">
    <Alert v-if="message" class="mb-4" :variant="failed ? 'destructive' : 'default'" aria-live="polite">
      <AlertDescription>{{ message }}</AlertDescription>
    </Alert>
    <p v-if="!supported" class="mb-4 text-sm text-muted-foreground">{{ t('passkey.unsupported') }}</p>
    <div v-if="requiresReauth" class="mb-4 rounded-xl border bg-muted p-4">
      <p class="mb-3 text-sm">{{ t('passkey.reauthHint') }}</p>
      <Button type="button" variant="outline" @click="reauthenticate">{{ t('passkey.reauth') }}</Button>
    </div>
    <p v-if="loading" class="text-sm text-muted-foreground">{{ t('common.loading') }}</p>
    <template v-else>
      <p v-if="!items.length && loaded" class="mb-4 text-sm text-muted-foreground">{{ t('passkey.empty') }}</p>
      <ul v-if="items.length" class="mb-5 divide-y rounded-xl border px-4">
        <li v-for="item in items" :key="item.id" class="flex flex-wrap items-center justify-between gap-3 py-4">
          <div class="min-w-0 flex-1">
            <form v-if="editing === item.id" class="flex flex-wrap gap-2" @submit.prevent="rename(item)">
              <Input v-model="editName" :aria-label="t('passkey.name')" maxlength="60" class="max-w-xs" :disabled="busy" />
              <Button type="submit" size="sm" :disabled="busy || !editName.trim()">{{ t('passkey.save') }}</Button>
              <Button type="button" size="sm" variant="ghost" :disabled="busy" @click="editing = ''">{{ t('passkey.cancel') }}</Button>
            </form>
            <p v-else class="break-all font-semibold">{{ item.name }}</p>
            <p class="mt-1 text-xs text-muted-foreground">{{ t('passkey.created') }} {{ date(item.created_at) }}</p>
            <p class="mt-1 text-xs text-muted-foreground">{{ t('passkey.lastUsed') }} {{ item.last_used_at ? date(item.last_used_at) : t('passkey.never') }}</p>
          </div>
          <div class="flex shrink-0 gap-2">
            <Button type="button" size="sm" variant="outline" :disabled="busy || requiresReauth" @click="editing = item.id; editName = item.name">{{ t('passkey.rename') }}</Button>
            <Button type="button" size="sm" variant="outline" :disabled="busy || requiresReauth" @click="remove(item)">{{ t('passkey.remove') }}</Button>
          </div>
        </li>
      </ul>
      <form v-if="supported && !requiresReauth && loaded" class="flex flex-wrap items-end gap-3" @submit.prevent="add">
        <div class="min-w-0 flex-1 sm:max-w-sm">
          <label for="passkey-name" class="mb-2 block text-sm font-medium">{{ t('passkey.name') }}</label>
          <Input id="passkey-name" v-model="name" maxlength="60" :placeholder="t('passkey.namePlaceholder')" :disabled="busy" required />
        </div>
        <Button type="submit" :disabled="busy || !name.trim()">{{ busy ? t('common.loading') : t('passkey.add') }}</Button>
      </form>
      <Button v-if="!loaded" type="button" variant="outline" @click="load">{{ t('passkey.retry') }}</Button>
    </template>
  </SecuritySectionCard>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Fingerprint } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Alert, AlertDescription } from '@/components/ui/alert'
import SecuritySectionCard from './SecuritySectionCard.vue'
import { useAppStore } from '../../stores/app'
import { useUserAuthStore } from '../../stores/userAuth'
import { useConfirmDialog } from '../../composables/useConfirmDialog'
import { passkeyAPI } from '../../api/passkey'
import { createPasskey, passkeySupported, passkeyErrorKey } from '../../utils/passkey'

interface PasskeyItem { id: string; name: string; created_at: string; last_used_at?: string }
const { t, locale } = useI18n()
const app = useAppStore()
const auth = useUserAuthStore()
const { confirm } = useConfirmDialog()
const enabled = computed(() => app.config?.passkey_enabled === true)
const supported = passkeySupported()
const items = ref<PasskeyItem[]>([])
const loading = ref(false)
const loaded = ref(false)
const busy = ref(false)
const requiresReauth = ref(true)
const message = ref('')
const failed = ref(false)
const name = ref('')
const editing = ref('')
const editName = ref('')
let alive = true
let loadSequence = 0
let controller: AbortController | null = null
const date = (value: string) => {
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? '—' : parsed.toLocaleString(locale.value)
}
const reauthenticate = () => auth.logout('/auth/login?redirect=/me/security')

async function load() {
  if (!enabled.value || !auth.token || !alive) return
  const sequence = ++loadSequence
  const activeToken = auth.token
  loading.value = true
  try {
    const { data: response } = await passkeyAPI.list()
    if (!alive || sequence !== loadSequence || auth.token !== activeToken) return
    items.value = (response.data.items || []).map((item: PasskeyItem) => ({ ...item, id: String(item.id) }))
    requiresReauth.value = response.data.requires_reauth !== false
    loaded.value = true
  } catch {
    if (alive && sequence === loadSequence && auth.token === activeToken) {
      message.value = t('passkey.loadFailed')
      failed.value = true
    }
  } finally {
    if (sequence === loadSequence) loading.value = false
  }
}

async function mutate(action: (signal: AbortSignal, check: () => void) => Promise<any>, success: string, rotates = false) {
  if (busy.value || requiresReauth.value || !auth.token) return
  busy.value = true
  message.value = ''
  failed.value = false
  const activeToken = auth.token
  const operation = new AbortController()
  controller = operation
  const check = () => {
    operation.signal.throwIfAborted()
    if (!alive || auth.token !== activeToken) throw new DOMException('Session changed', 'AbortError')
  }
  try {
    const response = await action(operation.signal, check)
    // The server may already have revoked the old session. Accept its replacement
    // with a session CAS even if this panel was closed while the request was running.
    if (rotates) {
      if (!auth.replaceSessionToken(activeToken, response.data.data.token)) return
      if (!alive || operation.signal.aborted) return
    } else {
      check()
    }
    editing.value = ''
    name.value = ''
    message.value = t(success)
    await load()
  } catch (error) {
    if (alive && !operation.signal.aborted && auth.token === activeToken) {
      message.value = t(passkeyErrorKey(error))
      failed.value = true
      await load()
    }
  } finally {
    if (controller === operation) controller = null
    busy.value = false
  }
}

async function add() {
  const label = name.value.trim()
  if (!label || !supported) return
  await mutate(async (signal, check) => {
    const response = await passkeyAPI.registerOptions(label)
    check()
    const { ceremony_id, public_key } = response.data.data
    const credential = await createPasskey(public_key, signal)
    check()
    return passkeyAPI.registerVerify(ceremony_id, credential)
  }, 'passkey.added', true)
}

async function rename(item: PasskeyItem) {
  const label = editName.value.trim()
  if (!label) return
  await mutate(async (_signal, check) => { check(); return passkeyAPI.rename(item.id, label) }, 'passkey.renamed')
}

async function remove(item: PasskeyItem) {
  if (busy.value || requiresReauth.value) return
  const activeToken = auth.token
  if (!await confirm({ title: t('passkey.remove'), message: t('passkey.removeConfirm', { name: item.name }), confirmText: t('passkey.remove'), variant: 'danger' })) return
  if (!alive || auth.token !== activeToken) return
  await mutate(async (_signal, check) => { check(); return passkeyAPI.remove(item.id) }, 'passkey.removed', true)
}

watch([enabled, () => auth.token], () => {
  controller?.abort()
  items.value = []
  loaded.value = false
  editing.value = ''
  requiresReauth.value = true
  void load()
}, { immediate: true })
onUnmounted(() => { alive = false; ++loadSequence; controller?.abort() })
</script>
