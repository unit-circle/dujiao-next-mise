import { watch, type Ref } from 'vue'
import { userOrderAPI } from '../api/order'
import { needsDirectClosureRefresh } from '../utils/status'

// The live delivery endpoint can report a release before the local wallet transaction commits.
// Refresh only the open order. A missed response never changes its last confirmed refund state.
export function useDirectClosureRefresh(order: Ref<any>, onChange?: () => void) {
  watch(() => needsDirectClosureRefresh(order.value) ? order.value.order_no : '', (no, _, cleanup) => {
    if (!no) return
    let stopped = false
    let timer: ReturnType<typeof setTimeout>
    const schedule = () => { timer = setTimeout(refresh, 10000) }
    async function refresh() {
      if (!document.hidden) {
        try {
          const { data } = await userOrderAPI.detail(no, { silentBusinessError: true })
          const next = data.data
          if (stopped || order.value?.order_no !== no || next?.order_no !== no) return
          if (next.direct_closure || !order.value.direct_closure && next.status === 'delivered') {
            const changed = next.direct_closure?.refund_status !== order.value.direct_closure?.refund_status
            order.value = next
            if (changed) onChange?.()
          }
        } catch { /* Retry quietly while the same order is open. */ }
      }
      if (!stopped) schedule()
    }
    schedule()
    cleanup(() => { stopped = true; clearTimeout(timer) })
  }, { immediate: true })
}
