<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { notifyError, notifySuccess } from '@/utils/notify'
const { t } = useI18n()
const submitting = ref(false), loading = ref(true), failed = ref(false)
const form = reactive({ enabled: false, provider: '', sender: '', template_id: '', region: '' })
async function load() {
  loading.value = true; failed.value = false
  try { const res = await adminAPI.getSettings({ key: 'sms_verification_config' }); Object.assign(form, res.data.data, { enabled: false }) }
  catch { failed.value = true; notifyError(t('admin.accountConsole.sms.loadFailed')) }
  finally { loading.value = false }
}
async function save() {
  if (submitting.value || loading.value || failed.value) return
  submitting.value = true
  try { await adminAPI.updateSettings({ key: 'sms_verification_config', value: { ...form, enabled: false } }); notifySuccess(t('admin.accountConsole.sms.saved')) }
  catch { notifyError(t('admin.accountConsole.sms.saveFailed')) }
  finally { submitting.value = false }
}
onMounted(load)
defineExpose({ save, submitting })
</script>
<template>
  <section class="rounded-xl border bg-card p-6 space-y-6">
    <div><h2 class="font-semibold text-xl">{{ t('admin.accountConsole.sms.title') }}</h2><p class="text-muted-foreground mt-2">{{ t('admin.accountConsole.sms.description') }}</p></div>
    <div class="rounded-lg bg-secondary p-4 text-sm">{{ t('admin.accountConsole.sms.disabled') }}</div>
    <p v-if="loading" role="status">{{ t('admin.common.loading') }}</p>
    <Button v-else-if="failed" variant="outline" @click="load">{{ t('admin.accountConsole.sms.retry') }}</Button>
    <div v-else class="grid gap-5 md:grid-cols-2">
      <div v-for="field in (['provider', 'sender', 'template_id', 'region'] as const)" :key="field" class="space-y-2"><Label :for="`sms-${field}`">{{ t(`admin.accountConsole.sms.${field}`) }}</Label><Input :id="`sms-${field}`" v-model="form[field]" :disabled="submitting" maxlength="128" /></div>
    </div>
  </section>
</template>
