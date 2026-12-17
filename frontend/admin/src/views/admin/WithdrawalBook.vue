<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus } from 'lucide-vue-next'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'

export interface Recipient { anysh?:boolean; id:string; address:string; asset:string; label:string; chain:string; contract:string }
interface Network { chain:string; contract:string }
const props = defineProps<{ base:string; locked?:boolean; anysh?:boolean; okx?:boolean; coin?:string }>()
const emit = defineEmits<{ loaded:[items:Recipient[]]; use:[item:Recipient] }>()
const { t } = useI18n()
const tr = (k:string) => t('funding.' + k)
const list = ref<Recipient[]>([])
const nets = ref<Network[]>([])
const opened = ref(false)
const expanded = ref(false)
const busy = ref(false)
const error = ref('')
const removing = ref('')
const asset = ref(props.coin || 'USDT')
const symbol = computed(() => asset.value.trim().toUpperCase())
const blank = () => ({ address:'', label:'', chain:'', acknowledged:false })
const form = reactive(blank())
const selected = computed(() => nets.value.find(n => n.chain === form.chain))
watch(symbol, () => { nets.value = []; form.chain = '' }, { flush:'sync' })
watch([symbol, () => form.chain, () => form.address, () => form.label], () => { form.acknowledged = false }, { flush:'sync' })
function toggle() {
  opened.value = !opened.value
  Object.assign(form,blank())
  asset.value = props.coin || 'USDT'
  if (props.anysh) form.label = 'Anysh'
  nets.value = []
  error.value = removing.value = ''
}
async function run(action:'list'|'networks'|'save'|'remove') {
  if (busy.value || (props.locked && action !== 'list')) return
  busy.value = true
  error.value = ''
  try {
    if (action === 'networks') {
      nets.value = []
      form.chain = ''
      const { data } = await api.get(props.base + '/networks?asset=' + encodeURIComponent(symbol.value))
      nets.value = data.data.networks || []
      return
    }
    if (action === 'save') {
      if (!form.acknowledged || !selected.value) return
      const dest = { label:form.label, address:form.address, asset:symbol.value, acknowledged:form.acknowledged, ...(props.anysh ? {anysh:true} : {}) }
      const route = {chain:form.chain,contract:selected.value.contract}
      if (props.okx) await api.post(props.base+'/bindings',{...dest,networks:[route]})
      else await api.post(props.base,{...dest,...route})
      toggle()
    } else if (action === 'remove' && removing.value) {
      await api.delete(props.base + (props.okx ? '/bindings/' : '/') + encodeURIComponent(removing.value))
      removing.value = ''
    }
    list.value = []
    emit('loaded', [])
    const { data } = await api.get(props.base)
    const rows = props.okx ? data.data.bindings : data.data
    if (!Array.isArray(rows) && rows != null) throw Error(tr('refreshFailed'))
    list.value = (rows || []).filter((r:Recipient) => !props.anysh || r.anysh)
    emit('loaded', list.value)
  } catch(e) {
    error.value = e instanceof Error ? e.message : tr('refreshFailed')
  } finally { busy.value = false }
}
onMounted(() => void run('list'))
</script>

<template>
  <div class="min-w-0 space-y-3 border-t pt-4 text-sm">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-semibold">{{ tr(anysh ? 'anyshBook' : 'savedBook') }} · {{ list.length }}</h3>
      <Button v-if="list.length>3 && !anysh" class="ml-auto" size="sm" variant="ghost" @click="expanded=!expanded">{{ tr(expanded?'hideAddresses':'viewAddresses') }}</Button>
      <Button size="sm" variant="outline" :disabled="busy || locked" @click="toggle">
        <Plus v-if="!opened" class="size-4" />{{ tr(opened ? 'close' : 'newAddr') }}
      </Button>
    </div>
    <form v-if="opened" class="space-y-3 rounded-lg border bg-muted/20 p-4" @submit.prevent="run('save')">
      <p class="text-muted-foreground">{{ tr(anysh ? 'anyshHelp' : 'addrHelp') }}</p>
      <fieldset :disabled="locked || busy" class="grid min-w-0 gap-3 md:grid-cols-2">
        <div class="flex flex-wrap items-end gap-2">
          <label class="min-w-0 flex-1">{{ tr('evmAsset') }}<Input v-model="asset" required maxlength="24" class="mt-1 uppercase" /></label>
          <Button type="button" variant="outline" :disabled="!/^[A-Z0-9]{1,24}$/.test(symbol)" @click="run('networks')">{{ tr('loadRoutes') }}</Button>
        </div>
        <label class="min-w-0">{{ tr('evmNetwork') }}
          <select v-model="form.chain" class="mt-1 block h-9 w-full rounded-md border bg-background px-2" required :disabled="!nets.length">
            <option value="" disabled>{{ tr('evmChoose') }}</option>
            <option v-for="n in nets" :key="n.chain" :value="n.chain">{{ n.chain === 'BSC' ? 'BSC (BEP20)' : n.chain }}</option>
          </select>
        </label>
        <label>{{ tr('evmLabel') }}<Input v-model.trim="form.label" class="mt-1" maxlength="48" required /></label>
        <label>{{ tr('evmAddress') }}<Input v-model.trim="form.address" class="mt-1" autocomplete="off" spellcheck="false" placeholder="0x…" required /></label>
        <p v-if="selected?.contract" class="break-all text-muted-foreground md:col-span-2">{{ tr('evmContract') }} · {{ selected.contract }}</p>
        <label class="flex items-center gap-2"><input v-model="form.acknowledged" type="checkbox" required />{{ tr(anysh?'anyshMarked':'addrAck') }}</label>
        <Button class="justify-self-start md:justify-self-end" type="submit" :disabled="!selected || !form.acknowledged || !form.label || !/^0x[a-fA-F0-9]{40}$/.test(form.address)">{{ tr('addrSave') }}</Button>
      </fieldset>
    </form>
    <div v-if="error" role="alert" class="flex flex-wrap items-center gap-2 text-destructive">
      {{ error }}
      <Button v-if="!opened" variant="outline" size="sm" :disabled="busy" @click="run('list')">{{ tr('bitgetReload') }}</Button>
    </div>
    <p v-else-if="!opened && !busy && !list.length" class="text-muted-foreground">{{ tr('addrEmpty') }}</p>
    <div v-for="r in opened ? [] : anysh || expanded ? list : list.slice(0,3)" :key="r.id" class="flex flex-wrap items-center justify-between gap-2 border-t py-2">
      <div class="min-w-0 max-w-full break-all"><strong>{{ r.anysh && !anysh ? 'Anysh / ' : '' }}{{ r.label }}</strong> · {{ r.asset }} / {{ r.chain === 'BSC' ? 'BSC (BEP20)' : r.chain }}
        <code class="mt-1 block text-xs text-muted-foreground">{{ r.address }}</code>
      </div>
      <Button v-if="anysh && removing !== r.id" size="sm" class="ml-auto" :disabled="locked || busy" @click="emit('use',r)">{{ tr('useAddress') }}</Button>
      <div v-if="removing === r.id" class="flex flex-wrap gap-2">
        <Button variant="outline" :disabled="busy" @click="removing = ''">{{ tr('evmKeep') }}</Button>
        <Button variant="destructive" :disabled="busy || locked" @click="run('remove')">{{ tr('evmRemoveConfirm') }}</Button>
      </div>
      <Button v-else size="sm" variant="ghost" :disabled="busy || locked" @click="removing = r.id">{{ tr('evmRemove') }}</Button>
    </div>
  </div>
</template>
