<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { BellRing } from 'lucide-vue-next'
import { withdrawalAPI } from '../../api/withdrawal'
import PanelHeading from '../shared/PanelHeading.vue'
import { Button } from '../ui/button'
import { Input } from '../ui/input'
const emit = defineEmits<{ updated: [] }>()
const { t } = useI18n()
const enabled = ref(false)
const threshold = ref('20.00')
const busy = ref(false)
const loading = ref(true)
const message = ref('')
const error = ref('')
onMounted(async () => {
  try { const { data } = await withdrawalAPI.alert(); enabled.value = !!data.data.enabled; threshold.value = data.data.threshold === '0.00' ? '20.00' : String(data.data.threshold) }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { loading.value = false }
})
async function save() {
  if (busy.value || loading.value) return
  busy.value = true; error.value = ''; message.value = ''
  try { await withdrawalAPI.setAlert(enabled.value, threshold.value); message.value = t('walletWithdraw.alertSaved'); emit('updated') }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { busy.value = false }
}
</script>
<template>
  <section class="rounded-2xl border bg-card p-6" data-balance-alert>
    <PanelHeading :title="t('walletWithdraw.alertTitle')" :description="t('walletWithdraw.alertDescription')" :icon="BellRing" />
    <p v-if="error" role="alert" class="mb-3 text-sm text-destructive">{{ error }}</p>
    <p v-if="message" role="status" class="mb-3 text-sm text-muted-foreground">{{ message }}</p>
    <form class="flex flex-wrap items-end gap-4" @submit.prevent="save">
      <label class="flex min-h-11 items-center gap-2 text-sm"><input v-model="enabled" type="checkbox" :disabled="loading || busy">{{ t('walletWithdraw.alertEnabled') }}</label>
      <label class="grid gap-2 text-sm">{{ t('walletWithdraw.alertThreshold') }}
        <Input v-model="threshold" type="text" inputmode="decimal" class="w-40" :disabled="!enabled || loading || busy" :required="enabled" />
      </label>
      <Button type="submit" :disabled="loading || busy">{{ busy ? t('walletWithdraw.saving') : t('walletWithdraw.save') }}</Button>
    </form>
  </section>
</template>
