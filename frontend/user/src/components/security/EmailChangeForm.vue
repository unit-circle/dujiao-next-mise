<template>
  <form class="space-y-6" @submit.prevent="$emit('submit')">
    <div>
      <Label class="mb-2 block">{{ t('personalCenter.security.currentEmailLabel') }}</Label>
      <Input :model-value="currentEmailDisplay" disabled class="h-11" />
      <p v-if="!requiresOldEmailCode" class="mt-2 text-xs text-muted-foreground">
        {{ t('personalCenter.security.bindOnlyTip') }}
      </p>
    </div>

    <div>
      <Label class="mb-2 block">{{ t('personalCenter.security.newEmailLabel') }}</Label>
      <Input
        :model-value="newEmail"
        @update:model-value="(v) => $emit('update:newEmail', String(v))"
        type="email"
        :placeholder="t('personalCenter.security.newEmailPlaceholder')"
        class="h-11"
      />
    </div>

    <div class="grid grid-cols-1 gap-4" :class="requiresOldEmailCode ? 'lg:grid-cols-2' : ''">
      <VerificationCodeField v-if="requiresOldEmailCode" :model-value="oldCode"
        :label="t('personalCenter.security.oldCodeLabel')" :placeholder="t('personalCenter.security.codePlaceholder')"
        :send-label="t('personalCenter.security.sendOldCode')" :sending="sendingCode && sendTarget === 'old'" :send-disabled="sendingCode" :countdown="oldCodeCooldown"
        :error-message="oldCodeError" @update:model-value="$emit('update:oldCode', $event)" @send="sendCode('old')" />
      <VerificationCodeField :model-value="newCode"
        :label="t('personalCenter.security.newCodeLabel')" :placeholder="t('personalCenter.security.codePlaceholder')"
        :send-label="t('personalCenter.security.sendNewCode')" :sending="sendingCode && sendTarget === 'new'" :send-disabled="sendingCode" :countdown="newCodeCooldown"
        :error-message="newCodeError" @update:model-value="$emit('update:newCode', $event)" @send="sendCode('new')" />
    </div>

    <div class="border-t pt-5">
      <Button type="submit" :disabled="changingEmail" class="h-11 font-bold">
        {{
          changingEmail
            ? t('personalCenter.security.submitting')
            : (requiresOldEmailCode ? t('personalCenter.security.submit') : t('personalCenter.security.bindSubmit'))
        }}
      </Button>
    </div>
  </form>
</template>

<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import VerificationCodeField from '../VerificationCodeField.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const { t } = useI18n()

const props = defineProps<{
  currentEmailDisplay: string
  requiresOldEmailCode: boolean
  newEmail: string
  oldCode: string
  newCode: string
  sendingCode: boolean
  oldCodeCooldown: number
  newCodeCooldown: number
  changingEmail: boolean
  oldCodeError?: string
  newCodeError?: string
}>()

const emit = defineEmits<{
  submit: []
  sendOldCode: []
  sendNewCode: []
  'update:newEmail': [value: string]
  'update:oldCode': [value: string]
  'update:newCode': [value: string]
}>()

const sendTarget = ref<'old' | 'new' | null>(null)
function sendCode(target: 'old' | 'new') {
  if (props.sendingCode || sendTarget.value) return
  if ((target === 'old' ? props.oldCodeCooldown : props.newCodeCooldown) > 0) return
  sendTarget.value = target
  if (target === 'old') emit('sendOldCode')
  else emit('sendNewCode')
  // Validation may stop before the store starts a request. Do not latch the UI.
  void nextTick(() => { if (!props.sendingCode) sendTarget.value = null })
}
watch(() => props.sendingCode, sending => {
  if (!sending) sendTarget.value = null
})
</script>
