<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
const { t } = useI18n()
const form = reactive({ enabled: false, rules_confirmed: false, currency: 'CNY', minimum_amount: '20.00', fee_fixed: '0.00', fee_percent: '1.00', fee_mode: 'deduct', allowed_sources: ['cash_recharge', 'cash_refund', 'settled_commission'], channels: ['alipay_qr', 'alipay_account', 'wechat_qr', 'wechat_group'], source_review_mode: 'verified_ledger' })
const busy = ref(false)
const loading = ref(true)
const loaded = ref(false)
const error = ref('')
const notice = ref('')
const channels = ['alipay_qr', 'alipay_account', 'wechat_qr', 'wechat_group']
async function load() {
  if (busy.value) return
  loading.value = true; loaded.value = false; error.value = ''
  try { const { data } = await api.get('/admin/wallet/withdrawal-settings'); Object.assign(form, data.data); loaded.value = true }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { loading.value = false }
}
onMounted(load)
async function save() {
  if (busy.value || loading.value || !loaded.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try { await api.put('/admin/wallet/withdrawal-settings', form); notice.value = t('walletWithdraw.settingsSaved') }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { busy.value = false }
}
</script>
<template>
  <div class="mx-auto max-w-3xl space-y-5 p-6"><h1 class="text-2xl font-bold">{{ t('walletWithdraw.settingsTitle') }}</h1><p class="text-sm leading-6 text-muted-foreground">{{ t('walletWithdraw.settingsDescription') }}</p>
    <p v-if="error" role="alert" class="text-sm text-destructive">{{ error }}</p><p v-if="notice" role="status" class="text-sm">{{ notice }}</p>
    <Button v-if="!loaded && !loading" type="button" variant="outline" @click="load">{{ t('walletWithdraw.refresh') }}</Button>
    <form v-if="loaded" class="space-y-5 rounded-xl border bg-card p-6" @submit.prevent="save">
      <label class="flex items-center gap-3 text-sm font-medium"><input v-model="form.enabled" type="checkbox" :disabled="busy || loading">{{ t('walletWithdraw.settingsEnabled') }}</label>
      <div class="grid gap-4 sm:grid-cols-3"><label class="grid gap-2 text-sm">{{ t('walletWithdraw.minimum') }}<Input v-model="form.minimum_amount" inputmode="decimal" :disabled="busy || loading" /></label><label class="grid gap-2 text-sm">{{ t('walletWithdraw.feePercent') }}<Input v-model="form.fee_percent" inputmode="decimal" :disabled="busy || loading" /></label><label class="grid gap-2 text-sm">{{ t('walletWithdraw.feeFixed') }}<Input v-model="form.fee_fixed" inputmode="decimal" :disabled="busy || loading" /></label></div>
      <p class="text-sm text-muted-foreground">{{ t('walletWithdraw.deductFee') }}</p>
      <fieldset class="space-y-3"><legend class="mb-3 text-sm font-semibold">{{ t('walletWithdraw.channel') }}</legend><label v-for="channel in channels" :key="channel" class="flex items-center gap-2 text-sm"><input v-model="form.channels" type="checkbox" :value="channel" :disabled="busy || loading">{{ t(`walletWithdraw.channels.${channel}`) }}</label></fieldset>
      <p class="rounded-lg bg-muted/50 p-4 text-sm leading-6">{{ t('walletWithdraw.sourceRules') }}</p>
      <label class="flex items-start gap-2 text-sm leading-6"><input v-model="form.rules_confirmed" type="checkbox" class="mt-1" :disabled="busy || loading">{{ t('walletWithdraw.rulesConfirmation') }}</label>
      <Button type="submit" :disabled="busy || loading || (form.enabled && !form.rules_confirmed)">{{ busy ? t('walletWithdraw.saving') : t('walletWithdraw.save') }}</Button>
    </form>
  </div>
</template>
