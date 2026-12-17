<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import WithdrawalBook, { type Recipient } from './WithdrawalBook.vue'

type Source = 'okx' | 'bitget' | 'binance'
const props = defineProps<{base:string; revision:number; configured:boolean; okx:boolean; bitget:boolean; binance:boolean}>()
const emit = defineEmits<{ saved:[revision:number]; transfer:[source:Source, row?:Recipient] }>()
const {t} = useI18n()
const tr = (key:string) => t('funding.'+key)
const sources = {okx:'okxTab',bitget:'exchange',binance:'bnTab'} as const
const source = ref<Source>(props.binance ? 'binance' : 'okx')
const book = computed(() => props.base + (source.value==='okx' ? '/evm' : '/books/'+source.value))
const keys = reactive({key:'',secret:''})
const balance = ref('')
const checked = ref('')
const error = ref('')
const busy = ref(false)
const settings = ref<HTMLDetailsElement>()
async function read(save=false) {
  if (busy.value || (!save && !props.configured)) return
  const revision=props.revision
  busy.value=true
  error.value=balance.value=checked.value=''
  try {
    const {data}=save ? await api.put(props.base+'/anysh/credentials',{...keys,revision}) : await api.get(props.base+'/anysh/wallet')
    balance.value=data.data.balance+' '+data.data.currency
    checked.value=new Date().toLocaleTimeString()
    if(save){
      if(settings.value)settings.value.open=false
      emit('saved',revision)
    }
  }catch(e){error.value=e instanceof Error ? e.message : tr('refreshFailed')}
  finally{
    if(save) Object.assign(keys,{key:'',secret:''})
    busy.value=false
  }
}
type Deposit = {
  id:string; source:Source; label:string; address:string; chain:string; asset:string; amount:string
  baseline:string; balance:string; currency:string; change:string; tx_id:string; outcome:string
  evidence:string; overlap:boolean; started_at:string; checked_at?:string; closed_at?:string; balance_at?:string
}
const deposits = ref<Deposit[]>([])
const checkError = ref(false)
const loading = ref(false)
const checking = ref('')
const date = (at?:string) => at ? new Date(at).toLocaleString() : '—'
const change = (v:string) => !v ? '—' : (v==='0'||v.startsWith('-') ? v : '+'+v)
async function history(id=''){
  if(loading.value)return
  loading.value=true
  checking.value=id
  try {
    const url=props.base+'/anysh/deposits'
    if(id)await api.post(url+'/'+encodeURIComponent(id)+'/check',{})
    const {data}=await api.get(url)
    if(!Array.isArray(data.data))throw new Error()
    deposits.value=data.data
    checkError.value=false
  } catch { checkError.value=true }
  finally { loading.value=false; checking.value='' }
}
let timer:ReturnType<typeof setInterval>
function refresh(){
  void read()
  void history()
}
onMounted(()=>{
  refresh()
  timer=setInterval(()=>{if(!document.hidden)void history()},30000)
})
onUnmounted(()=>clearInterval(timer))
</script>

<template>
  <section class="min-w-0 space-y-4 text-sm" :aria-label="tr('anyshTab')">
    <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-muted/50 p-4">
      <div>
        <h3 class="text-muted-foreground">{{ tr('anyshBalance') }}</h3>
        <strong class="text-2xl tabular-nums">{{ balance || '—' }}</strong>
        <span v-if="checked" class="ml-3 text-xs text-muted-foreground">{{ tr('updated') }} {{ checked }}</span>
      </div>
      <Button v-if="configured" variant="outline" :disabled="busy" @click="refresh()">{{ tr('refresh') }}</Button>
      <Button v-else variant="outline" @click="settings && (settings.open=!settings.open)">{{ tr('anyshConnect') }}</Button>
    </div>
    <details ref="settings" class="rounded-lg border p-3">
      <summary class="cursor-pointer font-medium">{{ tr('anyshSetup') }}</summary>
      <p class="mt-2 text-muted-foreground">{{ tr('anyshScope') }}</p>
      <form class="mt-3 grid items-end gap-3 md:grid-cols-[1fr_1fr_auto]" @submit.prevent="read(true)">
        <label v-for="k in (['key','secret'] as const)" :key="k" class="min-w-0">{{ tr(k==='key'?'anyshID':'anyshSecret') }}
          <Input v-model="keys[k]" type="password" class="mt-1" autocomplete="new-password" required :disabled="busy" maxlength="512" />
        </label>
        <Button type="submit" :disabled="busy || !keys.key || !keys.secret">{{ tr('save') }}</Button>
      </form>
    </details>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
    <div class="flex flex-wrap items-center gap-2">
      <h3 class="w-full font-semibold sm:mr-2 sm:w-auto">{{ tr('sendFrom') }}</h3>
      <Button v-for="(key,id) in sources" size="sm" :key="id" :aria-pressed="source===id" :variant="source===id?'default':'outline'" @click="source=id">{{ tr(key) }}</Button>
    </div>
    <p class="text-muted-foreground">{{ tr('anyshNote') }}</p>
    <WithdrawalBook v-if="props[source]" :key="book" :base="book" :okx="source==='okx'" anysh @use="emit('transfer',source,$event)" />
    <Button v-else variant="outline" @click="emit('transfer',source)">{{ tr('setupSource') }} · {{ tr(sources[source]) }}</Button>
    <section class="overflow-hidden rounded-lg border" :aria-label="tr('depTitle')">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
        <h3 class="font-semibold">{{ tr('depTitle') }}</h3>
        <Button size="sm" variant="outline" :disabled="loading" @click="history()">{{ tr('depRefresh') }}</Button>
      </div>
      <p class="px-4 py-3 text-xs leading-5 text-muted-foreground">{{ tr('depHint') }}</p>
      <p v-if="checkError" class="px-4 pb-3 text-destructive" role="alert">{{ tr('refreshFailed') }}</p>
      <p v-else-if="!deposits.length" class="px-4 pb-4 text-muted-foreground">{{ loading ? '…' : tr('depEmpty') }}</p>
      <article v-for="row in deposits" :key="row.id" class="space-y-3 border-t p-4">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
          <strong class="tabular-nums">{{ row.amount }} {{ row.asset }}</strong>
          <span>{{ tr(sources[row.source]) }} → {{ row.label }} · {{ row.chain === 'BSC' ? 'BSC (BEP20)' : row.chain }}</span>
          <span class="rounded-md bg-muted px-2 py-1 text-xs font-medium"
            :class="row.outcome==='likely' ? 'text-emerald-700 dark:text-emerald-400' : row.closed_at ? 'text-amber-800 dark:text-amber-300' : ''">
            {{ tr('dep_'+row.outcome) }}
          </span>
          <Button v-if="!row.closed_at" class="ml-auto" size="sm" variant="outline" :disabled="loading" @click="history(row.id)">
            {{ checking===row.id ? '…' : tr('depCheck') }}
          </Button>
        </div>
        <dl class="grid grid-cols-2 gap-3 rounded-md bg-muted/40 p-3 tabular-nums sm:grid-cols-4">
          <div><dt class="mb-1 text-xs text-muted-foreground">{{ tr('depChain') }}</dt><dd>{{ tr('proof_'+row.evidence) }}</dd></div>
          <div><dt class="mb-1 text-xs text-muted-foreground">{{ tr('depBefore') }}</dt><dd>{{ row.baseline || '—' }} {{ row.currency }}</dd></div>
          <div><dt class="mb-1 text-xs text-muted-foreground">{{ tr('depAfter') }}</dt><dd>{{ row.balance || '—' }} {{ row.balance ? row.currency : '' }}</dd></div>
          <div><dt class="mb-1 text-xs text-muted-foreground">{{ tr('depChange') }}</dt><dd>{{ change(row.change) }} {{ row.change ? row.currency : '' }}</dd></div>
        </dl>
        <p v-if="row.overlap" class="text-xs text-muted-foreground">{{ tr('depOverlap') }}</p>
        <details class="break-all text-xs text-muted-foreground">
          <summary class="cursor-pointer">{{ date(row.started_at) }} · {{ tr('depDetails') }}</summary>
          <p class="mt-2">{{ row.address }}</p>
          <p>TxID · {{ row.tx_id || '—' }}</p>
          <p>{{ tr('updated') }} {{ date(row.checked_at) }} · {{ tr('depAfter') }} {{ date(row.balance_at) }}</p>
        </details>
      </article>
    </section>
  </section>
</template>
