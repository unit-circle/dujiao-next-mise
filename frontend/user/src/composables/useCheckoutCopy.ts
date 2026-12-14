import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { configAPI } from '../api'
import { useAppStore } from '../stores/app'
import { checkoutCopyText } from '../utils/checkoutCopy'

export function useCheckoutCopy() {
  const { t, locale } = useI18n()
  const app = useAppStore()
  const configured = ref<unknown>()
  let disposed = false

  // Re-entering checkout reads the latest saved copy without resetting order state.
  onMounted(async () => {
    try {
      const response = await configAPI.get()
      if (!disposed) configured.value = response.data?.data?.direct_checkout_copy ?? {}
    } catch {
      // Keep the site's last loaded copy when the request fails.
    }
  })
  onUnmounted(() => { disposed = true })

  const copy = (field: string, fallbackKey = `mise.${field}`) => checkoutCopyText(
    configured.value ?? app.config?.direct_checkout_copy,
    locale.value, field, fallbackKey ? t(fallbackKey) : '',
  )
  return { copy }
}
