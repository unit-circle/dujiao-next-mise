<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'

const props = defineProps<{ connectionId: number }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const tr = (key: string) => t('funding.' + key)
const base = '/admin/upstream-funding/' + props.connectionId
const settings = reactive({ enabled: false, threshold: '', target: '', auto_limit: '', address: '', revision: 0 })
const keys = reactive({ key: '', secret: '', passphrase: '' })
interface Order { id: string; state: string; usd: string; net: string; fee: string; chain: string; address: string; automatic: boolean; issue: string; expires: string; created_at: string }
type Source = 'supplier' | 'okx'
interface Reading { value: string; at: string | null }
const sources: Source[] = ['supplier', 'okx']
const balances = reactive<Record<Source, Reading>>({supplier:{value:'',at:null},okx:{value:'',at:null}})
const stale = reactive({supplier:false,okx:false})
const history = ref<Order[]>([])
const active = computed(() => history.value.find(o => !['credited','cancelled','failed'].includes(o.state)))
const ready = ref(false)
const configured = ref(false)
const busy = ref(false)
const refreshing = ref(false)
const amount = ref('')
const message = ref('')
let timer: ReturnType<typeof setInterval> | undefined
function issue(value: string) {
  if (value.startsWith('short:')) return t('funding.short', { amount: value.slice(6) })
  return tr(value)
}
async function load(initial = false) {
  const {data} = await api.get(base)
  const result = data.data
  history.value = result.orders || []
  configured.value = result.configured
  if (initial) Object.assign(settings, result.settings)
  ready.value = true
}
async function refresh() {
  if (refreshing.value) return
  refreshing.value = true
  try {
    const [{data}] = await Promise.all([api.get(base + '/balances'), load(!ready.value)])
    for (const k of sources) {
      const r = data.data[k] as Reading
      stale[k] = !r.at
      if (r.at) balances[k] = r
    }
  } catch { stale.okx = stale.supplier = true }
  finally { refreshing.value = false }
}
async function act(action: 'save' | 'preview' | 'confirm' | 'cancel') {
  if (busy.value) return
  busy.value = true
  message.value = ''
  try {
    if (action === 'save') {
      await api.put(base, { ...settings, ...keys })
      Object.assign(keys, {key:'',secret:'',passphrase:''})
      await load(true)
      message.value = tr('saved')
    } else if (action === 'preview') {
      await api.post(base+'/preview', {id:crypto.randomUUID(),usd:amount.value})
    } else if (active.value) {
      await api.post(base+'/'+action, {id:active.value.id})
    }
  } catch (err) { message.value = err instanceof Error ? err.message : tr('refreshFailed') }
  finally { await refresh(); busy.value = false }
}
onMounted(() => { void refresh(); timer = setInterval(() => void refresh(), 30000) })
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <section class="space-y-5 rounded-xl border bg-card p-5" :aria-label="tr('title')">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 class="text-xl font-semibold">{{ tr('title') }}</h2>
      <div class="flex gap-2"><Button variant="outline" :disabled="refreshing" @click="refresh">{{ tr('refresh') }}</Button><Button variant="ghost" @click="emit('close')">{{ tr('close') }}</Button></div>
    </div>
    <div class="grid gap-3 sm:grid-cols-2">
      <div v-for="k in sources" :key="k" class="rounded-lg border p-4">
        <div class="text-sm">{{ tr(k) }}</div><strong class="block text-2xl">{{ balances[k].value || '—' }} {{ k === 'okx' ? 'USDT' : 'USD' }}</strong>
        <small v-if="balances[k].at">{{ tr('updated') }} {{ new Date(balances[k].at!).toLocaleTimeString() }}</small>
        <span v-if="stale[k]" class="block text-sm text-amber-700">{{ k==='okx' && !configured ? tr('unconfigured') : tr('refreshFailed') }}</span>
      </div>
    </div>
    <form class="space-y-3" @submit.prevent="act('save')">
      <h3 class="font-semibold">{{ tr('connection') }}</h3>
      <div class="grid gap-3 md:grid-cols-3">
        <label v-for="field in (['key','secret','passphrase'] as const)" :key="field" class="text-sm">{{ tr(field) }}
          <Input v-model="keys[field]" type="password" autocomplete="new-password" :placeholder="configured ? '••••••••' : ''" />
        </label>
      </div>
      <label class="block text-sm">{{ tr('address') }}<Input v-model.trim="settings.address" placeholder="0x…" /></label>
      <div class="flex items-center gap-2"><Switch id="upstream-auto-funding" v-model="settings.enabled" /><label for="upstream-auto-funding" class="font-semibold">{{ tr('auto') }}</label></div>
      <div class="grid gap-3 md:grid-cols-3">
        <label v-for="field in (['threshold','target','auto_limit'] as const)" :key="field" class="text-sm">{{ tr(field) }}<Input v-model="settings[field]" inputmode="decimal" :required="settings.enabled" /></label>
      </div>
      <Button type="submit" variant="outline" :disabled="!ready || busy">{{ tr('save') }}</Button>
    </form>
    <div class="space-y-3 border-t pt-4">
      <h3 class="font-semibold">{{ tr('manual') }}</h3>
      <form v-if="!active" class="flex flex-wrap items-end gap-2" @submit.prevent="act('preview')">
        <label class="text-sm">{{ tr('amount') }}<Input v-model="amount" inputmode="decimal" required /></label>
        <Button type="submit" :disabled="!configured || busy">{{ tr('preview') }}</Button>
      </form>
      <div v-if="active" class="space-y-2 rounded-lg border p-4" aria-live="polite">
        <strong>{{ tr(active.state) }} · {{ active.usd }} USD</strong>
        <p v-if="active.net">{{ tr('net') }} {{ active.net }} USDT · {{ tr('fee') }} {{ active.fee }} USDT</p>
        <p v-if="active.chain" class="break-all text-sm">{{ active.chain }} · {{ active.address }}</p>
        <p v-if="active.state==='ready'">{{ tr('expires') }} {{ new Date(active.expires).toLocaleString() }}</p>
        <p v-if="['submitting', 'sent'].includes(active.state)" class="text-sm">{{ tr('reference') }} <code>{{ active.id }}</code></p>
        <p v-if="active.issue" role="alert">{{ issue(active.issue) }}</p>
        <Button v-if="active.state==='ready' && !active.automatic" :disabled="busy" @click="act('confirm')">{{ tr('confirm') }}</Button>
        <Button v-if="['preparing','ready','blocked'].includes(active.state)" variant="outline" :disabled="busy" @click="act('cancel')">{{ tr('cancel') }}</Button>
      </div>
      <p role="status">{{ message }}</p>
    </div>
    <div v-if="history.length" class="space-y-2 border-t pt-4"><h3 class="font-semibold">{{ tr('history') }}</h3>
      <div v-for="o in history" :key="o.id" class="flex flex-wrap justify-between gap-2 border-b py-2 text-sm">
        <span>{{ new Date(o.created_at).toLocaleString() }} · {{ tr(o.automatic ? 'auto' : 'manual') }}</span>
        <span>{{ o.usd }} USD · {{ tr(o.state) }}</span>
      </div>
    </div>
  </section>
</template>
