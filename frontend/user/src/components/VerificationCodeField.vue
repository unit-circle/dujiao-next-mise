<script setup lang="ts">
import { computed, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { CheckCircle2, LoaderCircle, Mail, Send } from 'lucide-vue-next'

const props = withDefaults(defineProps<{
  modelValue: string
  label: string
  placeholder?: string
  sendLabel?: string
  sending?: boolean
  sendDisabled?: boolean
  countdown?: number
  errorMessage?: string
  required?: boolean
}>(), { sending: false, sendDisabled: false, countdown: 0, errorMessage: '', required: false })
const emit = defineEmits<{ 'update:modelValue': [value: string]; send: [] }>()
const { t } = useI18n()
const id = useId()
const messageId = `${id}-message`
const statusText = computed(() => props.sending
  ? t('auth.codeDelivery.sending')
  : props.countdown > 0 ? t('auth.codeDelivery.sent') : t('auth.codeDelivery.hint'))
</script>

<template>
  <div class="verification-code-field" :class="{ 'has-error': errorMessage }">
    <label :for="id" class="verification-code-label"><Mail :size="17" aria-hidden="true" />{{ label }}</label>
    <div class="verification-code-controls">
      <input
        :id="id" :value="modelValue" type="text" inputmode="numeric" autocomplete="one-time-code"
        :required="required" :placeholder="placeholder" :aria-describedby="messageId"
        :aria-invalid="errorMessage ? 'true' : undefined" spellcheck="false"
        @input="emit('update:modelValue', ($event.target as HTMLInputElement).value)"
      />
      <button type="button" :disabled="sendDisabled || sending || countdown > 0" :aria-busy="sending" @click="emit('send')">
        <LoaderCircle v-if="sending" :size="17" class="animate-spin" aria-hidden="true" />
        <CheckCircle2 v-else-if="countdown > 0" :size="17" aria-hidden="true" />
        <Send v-else :size="16" aria-hidden="true" />
        <span>{{ sending ? t('auth.codeDelivery.sending') : countdown > 0 ? t('auth.common.countdown', { seconds: countdown }) : (sendLabel || t('auth.common.sendCode')) }}</span>
      </button>
    </div>
    <p :id="messageId" class="verification-code-message" :role="errorMessage ? 'alert' : 'status'" aria-live="polite">
      {{ errorMessage || statusText }}
    </p>
  </div>
</template>

<style scoped>
.verification-code-field{padding:18px;border:1px solid color-mix(in srgb,var(--ui-border,#dce5ef) 65%,#1971c2);border-radius:12px;background:color-mix(in srgb,var(--ui-bg-elevated,#fff) 95%,#1971c2);min-width:0}
.verification-code-label{display:flex;align-items:center;gap:8px;font-size:14px;font-weight:700;margin-bottom:12px;color:var(--ui-text-primary,#212529)}
.verification-code-label svg{color:#1971c2}.verification-code-controls{display:flex;gap:10px;min-width:0;flex-wrap:wrap}
.verification-code-controls input{width:0;min-width:150px;flex:1 1 150px;height:52px;background:var(--ui-bg-elevated,#fff);border:1px solid var(--ui-border,#adb5bd);border-radius:8px;padding:0 14px;font:700 26px/1.3 ui-monospace,SFMono-Regular,Consolas,monospace;letter-spacing:.22em;color:var(--ui-text-primary,#212529)}
.verification-code-controls input::placeholder{font-family:inherit;font-size:13px;font-weight:400;letter-spacing:0;color:var(--ui-text-muted,#868e96)}
.verification-code-controls input:focus{outline:3px solid #a5d8ff;outline-offset:1px;border-color:#1971c2}
.verification-code-controls button{display:flex;align-items:center;justify-content:center;gap:8px;min-height:52px;flex:0 1 auto;padding:0 16px;border:1px solid #1971c2;border-radius:8px;background:#1971c2;color:#fff;font-size:14px;font-weight:700;white-space:nowrap;cursor:pointer;font-variant-numeric:tabular-nums}
.verification-code-controls button:disabled{cursor:default;background:var(--ui-bg-elevated,#fff);color:var(--ui-text-secondary,#495057);border-color:var(--ui-border,#ced4da)}
.verification-code-controls button:focus-visible{outline:3px solid #a5d8ff;outline-offset:2px}.verification-code-message{margin:10px 0 0;font-size:12px;line-height:1.65;color:var(--ui-text-muted,#495057)}
.has-error{border-color:#f3a6a6}.has-error input{border-color:#e03131}.has-error .verification-code-message{color:var(--ui-danger,#c92a2a)}
@media(max-width:420px){.verification-code-field{padding:14px}.verification-code-controls button{flex:1 1 100%;min-height:44px}.verification-code-controls input{flex-basis:100%;width:100%}}
</style>
