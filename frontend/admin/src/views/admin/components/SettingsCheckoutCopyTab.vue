<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import DeliveryNoteEditor from '@/components/DeliveryNoteEditor.vue'
import { Textarea } from '@/components/ui/textarea'
import { Button } from '@/components/ui/button'
import { notifyError, notifySuccess } from '@/utils/notify'
import { checkoutCopyFields } from '@/i18n/checkoutCopy'

const { t } = useI18n()
const locales = ['zh-CN', 'zh-TW', 'en-US'] as const
type Locale = typeof locales[number]
const props = defineProps<{ currentLang: Locale }>()
const form = reactive<Record<Locale, Record<string, string>>>({ 'zh-CN': {}, 'zh-TW': {}, 'en-US': {} })
const loaded = ref(false)
const loading = ref(false)
const submitting = ref(false)
const load = async () => {
  if (loading.value) return
  loading.value = true
  loaded.value = false
  try {
    const response = await adminAPI.getSettings({ key: 'direct_checkout_copy' })
    const data = response.data?.data || {}
    for (const locale of locales) {
      for (const field of checkoutCopyFields) {
        form[locale][field] = typeof data[locale]?.[field] === 'string' ? data[locale][field] : ''
      }
    }
    loaded.value = true
  } catch {
    notifyError(t('checkoutCopy.loadFailed'))
  } finally {
    loading.value = false
  }
}
const save = async () => {
  if (!loaded.value || submitting.value) return
  if (locales.some(lang => Array.from(form[lang].deliveryTopNote || '').length > 1000)) {
    notifyError(t('checkoutCopy.tooLong'))
    return
  }
  submitting.value = true
  try {
    const value = Object.fromEntries(locales.map(locale => [locale, { ...form[locale] }]))
    await adminAPI.updateSettings({ key: 'direct_checkout_copy', value })
    notifySuccess(t('checkoutCopy.saved'))
  } catch {
    notifyError(t('admin.settings.alerts.saveFailed'))
  } finally {
    submitting.value = false
  }
}
onMounted(load)
defineExpose({ save, submitting })
</script>

<template>
  <section class="rounded-xl border bg-card p-6 space-y-6">
    <div>
      <h2 class="text-lg font-semibold">{{ t('checkoutCopy.title') }}</h2>
      <p class="mt-2 text-sm text-muted-foreground">{{ t('checkoutCopy.description') }}</p>
    </div>
    <Button v-if="!loaded" :disabled="loading" variant="outline" @click="load">{{ t(loading ? 'admin.common.loading' : 'checkoutCopy.reload') }}</Button>
    <fieldset :disabled="!loaded || submitting" class="grid gap-5 md:grid-cols-2">
      <template v-for="field in checkoutCopyFields" :key="field">
        <div v-if="field === 'deliveryTopNote'" class="min-w-0 space-y-2 md:col-span-2">
          <span class="font-medium">{{ t('checkoutCopy.fields.deliveryTopNote') }}</span>
          <DeliveryNoteEditor v-if="loaded" :key="props.currentLang" v-model="form[props.currentLang][field]" :disabled="submitting" />
        </div>
        <label v-else class="block space-y-2" :class="{ 'md:col-span-2': field === 'intro' }">
          <span class="font-medium">{{ t(`checkoutCopy.fields.${field}`) }}</span>
          <Textarea v-model="form[props.currentLang][field]" :rows="field === 'intro' ? 3 : 2"
            :maxlength="field === 'intro' ? 1000 : field === 'deliveryAfterPayment' ? 300 : 100"
            :placeholder="t('checkoutCopy.placeholder')" />
        </label>
      </template>
    </fieldset>
  </section>
</template>
