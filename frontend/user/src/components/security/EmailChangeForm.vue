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
        :send-label="t('personalCenter.security.sendOldCode')" :sending="sendingCode" :countdown="oldCodeCooldown"
        :error-message="errorMessage" @update:model-value="$emit('update:oldCode', $event)" @send="$emit('sendOldCode')" />
      <VerificationCodeField :model-value="newCode"
        :label="t('personalCenter.security.newCodeLabel')" :placeholder="t('personalCenter.security.codePlaceholder')"
        :send-label="t('personalCenter.security.sendNewCode')" :sending="sendingCode" :countdown="newCodeCooldown"
        :error-message="errorMessage" @update:model-value="$emit('update:newCode', $event)" @send="$emit('sendNewCode')" />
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
import { useI18n } from 'vue-i18n'
import VerificationCodeField from '../VerificationCodeField.vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

const { t } = useI18n()

defineProps<{
  currentEmailDisplay: string
  requiresOldEmailCode: boolean
  newEmail: string
  oldCode: string
  newCode: string
  sendingCode: boolean
  oldCodeCooldown: number
  newCodeCooldown: number
  changingEmail: boolean
  errorMessage?: string
}>()

defineEmits<{
  submit: []
  sendOldCode: []
  sendNewCode: []
  'update:newEmail': [value: string]
  'update:oldCode': [value: string]
  'update:newCode': [value: string]
}>()
</script>
