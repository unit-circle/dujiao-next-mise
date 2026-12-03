<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { directQuoteAPI } from '../api/directQuote'
const props = defineProps<{ orderNo: string }>()
const { t } = useI18n()
const delivery = ref<any>(null)
const value = ref(''), consent = ref(false), busy = ref(false), error = ref(''), saved = ref(false)
const field = computed(() => delivery.value?.needsInput || delivery.value?.inputUpdate)
let timer: ReturnType<typeof setTimeout> | undefined
let generation = 0
async function refresh(stamp: number) {
  if (stamp !== generation) return
  try {
    const response = await directQuoteAPI.delivery(props.orderNo)
    if (stamp !== generation) return
    delivery.value = response.data.data
    if (!['DELIVERED', 'RELEASED', 'REFUNDED'].includes(delivery.value?.status)) timer = setTimeout(() => void refresh(stamp), 10000)
  } catch { if (stamp === generation) error.value = t('mise.deliveryReadError') }
}
watch(() => props.orderNo, no => {
  generation++; clearTimeout(timer); delivery.value = null; value.value = ''; error.value = ''; consent.value = false
  if (/^MQ[0-9a-f]{32}$/.test(no)) void refresh(generation)
}, { immediate: true })
onUnmounted(() => { generation++; clearTimeout(timer); value.value = '' })
function retry() { error.value = ''; clearTimeout(timer); void refresh(generation) }
async function submit() {
  if (busy.value || !field.value || !value.value.trim() || !consent.value) return
  busy.value = true; error.value = ''; saved.value = false
  const stamp = generation
  try {
    const response = await directQuoteAPI.updateInput(props.orderNo, field.value.fieldKey, value.value, consent.value)
    if (stamp !== generation) return
    delivery.value = response.data.data; saved.value = true
  } catch { if (stamp === generation) error.value = t('mise.inputUpdateError') }
  finally { value.value = ''; consent.value = false; if (stamp === generation) busy.value = false }
}
</script>
<template>
  <section v-if="delivery?.available || error" class="mb-5 rounded-xl border bg-card p-5 space-y-3">
    <h2 class="font-semibold">{{ t('mise.direct') }}</h2>
    <RouterLink class="inline-block text-sm text-primary underline underline-offset-4" to="/blog/direct-delivery-guide">{{ t('mise.usageGuide') }}</RouterLink>
    <p v-if="delivery?.available">{{ t(`mise.deliveryStatus.${delivery.status}`) }}</p>
    <p v-if="error" role="alert" class="text-destructive">{{ error }} <button type="button" class="underline" @click="retry">{{ t('mise.retry') }}</button></p>
    <p v-if="saved" role="status">{{ t('mise.inputUpdated') }}</p>
    <form v-if="field" autocomplete="off" class="space-y-3" @submit.prevent="submit">
      <p>{{ delivery.needsInput ? t('mise.inputRequired') : t('mise.inputOptional') }}</p>
      <label class="block space-y-2"><span>{{ field.label || t('mise.deliveryInput') }}</span><textarea v-model="value" required rows="4" maxlength="131072" autocomplete="off" spellcheck="false" class="w-full rounded-lg border bg-background p-3"></textarea></label>
      <p v-if="field.hint" class="text-sm text-muted-foreground whitespace-pre-line">{{ field.hint }}</p>
      <label class="flex gap-2 text-sm"><input v-model="consent" type="checkbox" required />{{ t('mise.consent') }}</label>
      <button type="submit" :disabled="busy || !consent" class="rounded-lg bg-primary px-5 py-2 text-primary-foreground disabled:opacity-50">{{ busy ? t('common.loading') : t('mise.updateInput') }}</button>
    </form>
  </section>
</template>
