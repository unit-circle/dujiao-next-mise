<script setup lang="ts">
import { toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSmsCapacity } from '../composables/useSmsCapacity'
const props = defineProps<{ product: any }>()
const { t } = useI18n()
const { sms, quantity, loading } = useSmsCapacity(toRef(props, 'product'))
</script>
<template><p v-if="sms" class="mt-2 text-xs font-medium text-muted-foreground" data-testid="sms-capacity">{{ loading ? t('smsReceive.capacityChecking') : quantity === null ? t('smsReceive.capacityUnavailable') : t('smsReceive.capacityAvailable', { count: quantity }) }}</p></template>
