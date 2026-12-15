<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { smsReceiveAdminAPI } from '@/api/smsReceive'

interface Settings { enabled?: boolean; api_key_set: boolean; exchange_rate: string; markup_cny: string; configured: boolean }
interface Quote { country_id: number; country_name: string; country_code: string; pool_id: number; cost_usd: string; price_cny: string }
const { t } = useI18n()
const settings = ref<Settings | null>(null)
const form = reactive({ enabled: false, api_key: '', exchange_rate: '', markup_cny: '' })
const busy = ref('')
const error = ref('')
const notice = ref('')
const balance = ref<string | null>(null)
const quotes = ref<Quote[]>([])
const search = ref('')
const queried = ref(false)
const dirty = computed(() => Boolean(form.api_key) || form.enabled !== !!settings.value?.enabled || form.exchange_rate !== settings.value?.exchange_rate || form.markup_cny !== settings.value?.markup_cny)
const visibleQuotes = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return quotes.value.filter(row => !needle || `${row.country_name} ${row.country_code}`.toLowerCase().includes(needle))
})
async function run(name: string, fn: () => Promise<void>) {
  if (busy.value) return
  busy.value = name; error.value = ''; notice.value = ''
  try { await fn() } catch (e: any) { error.value = e?.message || t('smsReceive.failed') }
  finally { busy.value = '' }
}
async function load() {
  const { data } = await smsReceiveAdminAPI.poolSettings()
  settings.value = data.data
  form.exchange_rate = data.data.exchange_rate
  form.markup_cny = data.data.markup_cny
  form.api_key = ''
  form.enabled = !!data.data.enabled
}
async function save() {
  await run('save', async () => {
    try {
      await smsReceiveAdminAPI.savePoolSettings({ ...form })
      await load(); quotes.value = []; queried.value = false; balance.value = null
      notice.value = t('smsReceive.saved')
    } finally { form.api_key = '' }
  })
}
async function test() {
  await run('balance', async () => {
    const { data } = await smsReceiveAdminAPI.poolBalance()
    balance.value = data.data.balance_usd
  })
}
async function refreshPrices() {
  await run('prices', async () => {
    const { data } = await smsReceiveAdminAPI.poolPrices()
    quotes.value = data.data.items
    queried.value = true
  })
}
onMounted(() => run('load', load))
</script>

<template>
  <section class="col-span-full space-y-5 rounded-xl border bg-card p-6">
    <header><h2 class="font-semibold">{{ t('smsReceive.pool.title') }}</h2><p class="mt-2 text-sm text-muted-foreground">{{ t('smsReceive.pool.description') }}</p></header>
    <p v-if="error" role="alert" class="text-sm text-destructive">{{ error }}</p>
    <p v-if="notice" role="status" class="text-sm">{{ notice }}</p>
    <p v-if="busy === 'load'" class="text-sm">{{ t('smsReceive.loading') }}</p>
    <Button v-if="!settings && !busy" variant="outline" @click="run('load', load)">{{ t('smsReceive.refresh') }}</Button>
    <template v-if="settings">
      <form class="space-y-4" autocomplete="off" @submit.prevent="save">
        <label class="grid gap-2 text-sm">{{ t('smsReceive.apiKey') }}
          <Input v-model="form.api_key" type="password" autocomplete="new-password" spellcheck="false" :disabled="Boolean(busy)" :placeholder="settings.api_key_set ? t('smsReceive.keyConfigured') : t('smsReceive.keyPlaceholder')" />
        </label>
        <div class="grid gap-4 md:grid-cols-2">
          <label class="grid gap-2 text-sm">{{ t('smsReceive.pool.exchangeRate') }}<Input v-model="form.exchange_rate" inputmode="decimal" :disabled="Boolean(busy)" /></label>
          <label class="grid gap-2 text-sm">{{ t('smsReceive.pool.markup') }}<Input v-model="form.markup_cny" inputmode="decimal" :disabled="Boolean(busy)" /></label>
        </div>
        <p class="text-xs text-muted-foreground">{{ t('smsReceive.pool.formula') }}</p>
 <label class="flex items-center gap-2 text-sm"><input v-model="form.enabled" type="checkbox" :disabled="Boolean(busy)" />{{ t('smsReceive.pool.enabled') }}</label>
        <div class="flex flex-wrap gap-3">
          <Button type="submit" :disabled="Boolean(busy)">{{ t(busy === 'save' ? 'smsReceive.working' : 'smsReceive.save') }}</Button>
          <Button type="button" variant="outline" :disabled="Boolean(busy) || !settings.api_key_set || dirty" @click="test">{{ t('smsReceive.pool.balanceAction') }}</Button>
          <Button type="button" variant="outline" :disabled="Boolean(busy) || !settings.api_key_set || dirty" @click="refreshPrices">{{ t('smsReceive.pool.pricesAction') }}</Button>
        </div>
      </form>
      <p v-if="balance !== null" role="status" class="text-sm">{{ t('smsReceive.pool.balance', { amount: balance }) }}</p>
      <p v-if="!settings.configured" class="text-sm text-muted-foreground">{{ t('smsReceive.pool.unconfigured') }}</p>
      <template v-if="queried">
        <p class="text-xs text-muted-foreground">{{ t('smsReceive.pool.previewHint') }}</p>
        <Input v-model="search" :aria-label="t('smsReceive.pool.search')" :placeholder="t('smsReceive.pool.search')" />
        <div class="max-h-96 overflow-auto rounded-lg border">
          <table class="w-full text-left text-sm"><thead class="sticky top-0 bg-card"><tr>
            <th class="p-3">{{ t('smsReceive.pool.country') }}</th><th class="p-3">{{ t('smsReceive.pool.pool') }}</th><th class="p-3">{{ t('smsReceive.pool.cost') }}</th><th class="p-3">{{ t('smsReceive.pool.price') }}</th>
          </tr></thead><tbody>
            <tr v-for="row in visibleQuotes" :key="`${row.country_id}-${row.pool_id}`" class="border-t">
              <td class="p-3">{{ row.country_name }} ({{ row.country_code }})</td><td class="p-3">{{ row.pool_id }}</td><td class="p-3">${{ row.cost_usd }}</td><td class="p-3">{{ row.price_cny ? `¥${row.price_cny}` : '—' }}</td>
            </tr>
            <tr v-if="!visibleQuotes.length"><td colspan="4" class="p-5 text-center">{{ t('smsReceive.empty') }}</td></tr>
          </tbody></table>
        </div>
      </template>
    </template>
  </section>
</template>
