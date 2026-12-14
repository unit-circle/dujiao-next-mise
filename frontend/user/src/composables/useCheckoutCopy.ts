import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { configAPI } from '../api'
import { useAppStore } from '../stores/app'
import { checkoutCopyText } from '../utils/checkoutCopy'

export function useCheckoutCopy() {
  const { t, locale } = useI18n()
  const app = useAppStore()
  const configured = ref<Record<string, Record<string, string>> | undefined>()
  let pending = false
  let disposed = false
  let timer: ReturnType<typeof setInterval> | undefined

  const refresh = async () => {
    if (pending || disposed || document.visibilityState === 'hidden') return
    pending = true
    try {
      const response = await configAPI.get()
      const config = response.data?.data
      if (!disposed && config && typeof config === 'object') {
        configured.value = config.direct_checkout_copy || {}
      }
    } catch {
      // Keep the most recent copy when offline; checkout state is independent.
    } finally {
      pending = false
    }
  }

  const copy = (field: string, fallbackKey = `mise.${field}`) => {
    const settings = configured.value ?? app.config?.direct_checkout_copy
    return checkoutCopyText(settings, locale.value, field, fallbackKey ? t(fallbackKey) : '')
  }

  onMounted(() => {
    void refresh()
    timer = setInterval(refresh, 5000)
    window.addEventListener('focus', refresh)
    document.addEventListener('visibilitychange', refresh)
  })
  onUnmounted(() => {
    disposed = true
    clearInterval(timer)
    window.removeEventListener('focus', refresh)
    document.removeEventListener('visibilitychange', refresh)
  })
  return { copy }
}
