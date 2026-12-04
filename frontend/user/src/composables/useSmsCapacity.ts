import { computed, ref, watch, type Ref } from 'vue'
import { api } from '../api/client'
import { isSmsProduct, smsCapacityQuantity, type SmsCapacityProduct } from '../utils/smsCapacity'
const products = ref<SmsCapacityProduct[]>([])
const loading = ref(false)
let loadedAt = 0
let pending: Promise<void> | null = null
export async function refreshSmsCapacity(force = false): Promise<void> {
  if (pending) return pending
  if (!force && Date.now() - loadedAt < 15000) return
  loading.value = true
  pending = (async () => {
    try { const { data } = await api.get('/public/sms-receive/products'); products.value = Array.isArray(data.data) ? data.data : data.data?.items || []; loadedAt = Date.now() }
    catch { products.value = []; loadedAt = 0 }
    finally { loading.value = false; pending = null }
  })()
  return pending
}
export function useSmsCapacity(product: Ref<any>) {
  const sms = computed(() => isSmsProduct(product.value))
  const capacity = computed(() => products.value.find(item => item.id === Number(product.value?.id)) || null)
  const quantity = computed(() => smsCapacityQuantity(capacity.value))
  watch(() => product.value?.id, () => { if (sms.value) void refreshSmsCapacity() }, { immediate: true })
  return { sms, capacity, quantity, loading, refresh: refreshSmsCapacity }
}
