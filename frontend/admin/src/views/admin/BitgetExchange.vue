<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

import WithdrawalBook, { type Recipient } from './WithdrawalBook.vue'

const props = defineProps<{ base:string; book:string; configured:boolean; revision:number; wallet:string; exchange:string }>()
const emit = defineEmits<{ saved:[revision:number] }>()
const { t } = useI18n()
const tr = (key:string) => t('funding.' + key)
interface Route { chain:string; contract:string; deposit:boolean; withdraw:boolean; minimum:string; deposit_min:string; fee:string }
interface Report { available:string; asset:string; routes:Route[]; address?:string; matches?:boolean }
interface Draft { chain:string; address:string; asset:string; fee:string; amount:string; contract:string; preview_only:boolean }
const keys = reactive({key:'', secret:'', passphrase:''})
const asset = ref('USDT')
const symbol = computed(() => asset.value.trim().toUpperCase())
const report = ref<Report>()
const draft = ref<Draft>()
const chain = ref('')
const amount = ref('')
const outgoing = ref(false)
const busy = ref(false)
const error = ref('')
const choices = computed(() => report.value?.routes.filter(r => outgoing.value ? r.withdraw : r.deposit) || [])
const selected = computed(() => choices.value.find(r => r.chain === chain.value))
const entries = ref<Recipient[]>([])
const binding = ref('')
const recipients = computed(() => entries.value.filter(r => r.asset === symbol.value && r.chain === chain.value && r.contract === selected.value?.contract))
const target = computed(() => binding.value ? recipients.value.find(r => r.id === binding.value)?.address : props.wallet)
watch([symbol,chain,outgoing], () => { binding.value = '' }, {flush:'sync'})
watch([binding,target], clear, {flush:'sync'})
function clear() {
  draft.value = undefined
  error.value = ''
  if (report.value) report.value.address = undefined
}
function chooseDefault() {
  clear()
  amount.value = ''
  const preferred = outgoing.value ? 'Polygon' : 'Plasma'
  chain.value = choices.value.find(r => r.chain.toLowerCase() === preferred.toLowerCase())?.chain || ''
}
watch([symbol, () => props.revision, () => props.exchange, () => props.wallet], () => {
  report.value = undefined
  chooseDefault()
}, {flush:'sync'})
watch(outgoing, chooseDefault, {flush:'sync'})
watch([amount, chain], clear, {flush:'sync'})
async function run(mode:'save'|'load'|'address'|'preview') {
  if (busy.value) return
  clear()
  const revision = props.revision
  busy.value = true
  try {
    if (mode === 'save') {
      await api.put(props.base + '/credentials', {...keys, revision})
      emit('saved', revision)
      return
    }
    if (mode === 'preview') {
      if (!outgoing.value || !selected.value || !target.value) return
      const {data} = await api.post(props.base + '/preview', {asset:symbol.value, chain:chain.value, amount:amount.value.trim(), address:target.value, binding:binding.value, revision})
      if (props.revision === revision && data.data.preview_only) draft.value = data.data
      return
    }
    const q = new URLSearchParams({asset:symbol.value})
    if (mode === 'address') q.set('chain',chain.value)
    else report.value = undefined
    const {data} = await api.get(props.base + '?' + q.toString())
    if (props.revision !== revision) return
    report.value = data.data
    if (mode === 'load') chooseDefault()
  } catch (e) {
    error.value = e instanceof Error ? e.message : tr('refreshFailed')
  } finally {
    if (mode === 'save') Object.assign(keys,{key:'',secret:'',passphrase:''})
    busy.value = false
  }
}
</script>

<template>
  <section class="space-y-4 text-sm">
    <template v-if="configured">
      <div class="flex flex-wrap gap-2">
        <Button v-for="out in [false,true]" :key="String(out)" :variant="outgoing===out?'default':'outline'" :disabled="busy" @click="outgoing=out">{{ tr(out?'exchangeOut':'exchangeIn') }}</Button>
      </div>
      <p v-if="outgoing" class="rounded-lg border p-3">{{ tr('draftOnly') }}</p>
      <form class="flex flex-wrap items-end gap-3" @submit.prevent="run('load')">
        <label>{{ tr('evmAsset') }}<Input v-model="asset" class="uppercase" required maxlength="24" :disabled="busy" /></label>
        <Button type="submit" variant="outline" :disabled="busy">{{ tr('exchangeFetch') }}</Button>
        <strong v-if="report" class="py-2">{{ tr('exchangeAvailable') }} · {{ report.available }} {{ report.asset }}</strong>
      </form>
      <div v-if="report" class="space-y-3">
        <label>{{ tr('evmNetwork') }}
          <select v-model="chain" :disabled="busy" class="ml-2 rounded-md border bg-background p-2">
            <option disabled value="">{{ tr('evmChoose') }}</option>
            <option v-for="r in choices" :key="r.chain" :value="r.chain">{{ r.chain }}</option>
          </select>
        </label>
        <p v-if="selected?.contract" class="break-all">{{ tr('evmContract') }} · {{ selected.contract }}</p>
        <template v-if="outgoing">
          <label class="block max-w-xl">{{ tr('evmAddress') }}
            <select v-model="binding" :disabled="busy" class="mt-1 block h-9 w-full rounded-md border bg-background px-2">
              <option value="" :disabled="!wallet">{{ wallet ? 'Bitget Wallet' : tr('evmChoose') }}</option>
              <option v-for="r in recipients" :key="r.id" :value="r.id">{{ r.label }} · {{ r.address }}</option>
            </select>
          </label>
          <code class="block break-all">{{ target || '—' }}</code>
          <p v-if="selected">{{ tr('exchangeMin') }} {{ selected.minimum }} {{ symbol }} · {{ tr('networkFee') }} {{ selected.fee }} {{ symbol }}</p>
          <form class="flex flex-wrap items-end gap-3" @submit.prevent="run('preview')">
            <label>{{ tr('exchangeAmount') }}<Input v-model="amount" inputmode="decimal" :disabled="busy" required /></label>
            <Button type="submit" :disabled="busy || !target || !selected || !amount">{{ tr('exchangeOut') }}</Button>
          </form>
          <div v-if="draft" class="space-y-1 rounded-lg border p-4" role="status">
            <strong>Bitget · {{ draft.amount }} {{ draft.asset }} · {{ draft.chain }}</strong>
            <p class="break-all">{{ draft.address }}</p>
            <p v-if="draft.contract" class="break-all">{{ tr('evmContract') }} · {{ draft.contract }}</p>
            <p>{{ tr('networkFee') }} {{ draft.fee }} {{ draft.asset }} · {{ tr('draftOnly') }}</p>
          </div>
        </template>
        <template v-else>
          <p v-if="selected">{{ tr('exchangeMin') }} {{ selected.deposit_min }} {{ symbol }}</p>
          <Button :disabled="busy || !selected" @click="run('address')">{{ tr('exchangeVerify') }}</Button>
          <p v-if="report.address" class="break-all" :class="{'text-destructive':!report.matches}" role="status">
            {{ tr(report.matches?'addressMatch':'addressMismatch') }} · {{ report.address }}
          </p>
        </template>
      </div>
    </template>
    <WithdrawalBook :base="book" :locked="busy" @loaded="entries = $event" />
    <details :open="!configured" class="rounded-lg border p-3">
      <summary class="cursor-pointer">{{ tr(configured ? 'exchangeReplace' : 'exchangeKeys') }}</summary>
      <p class="mt-2 text-muted-foreground">{{ tr('exchangeRead') }}</p>
      <form class="mt-3 grid gap-3 md:grid-cols-3" @submit.prevent="run('save')">
        <label v-for="k in (['key','secret','passphrase'] as const)" :key="k">{{ tr(k) }}
          <Input v-model="keys[k]" type="password" autocomplete="new-password" required :disabled="busy" />
        </label>
        <Button class="justify-self-start" :disabled="busy || !keys.key || !keys.secret || !keys.passphrase" type="submit">{{ tr('save') }}</Button>
      </form>
    </details>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
  </section>
</template>
