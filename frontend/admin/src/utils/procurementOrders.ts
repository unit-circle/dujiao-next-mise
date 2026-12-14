import { adminAPI } from '@/api/admin'
import type { AdminProcurementOrder, ApiResponse } from '@/api/types'

// The public order deep link accepts the full item UUID, not the storefront's short code.
export function getCodexOrderLink(number?: string, connection?: AdminProcurementOrder['connection']) {
  if (connection?.protocol !== 'misebako' || !/^https:\/\/getcodex\.plus\/?$/i.test(connection.base_url || '')) return
  if (!number || !/^[a-f\d]{8}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{4}-[a-f\d]{12}$/i.test(number)) return
  return 'https://getcodex.plus/workspace/orders?order=' + encodeURIComponent(number)
}

export async function listOrderProcurements(orderNo: string) {
  const number = orderNo.trim()
  if (!number) return []
  const rows: AdminProcurementOrder[] = []
  let pages = 1
  for (let page = 1; page <= pages; page++) {
    const response = await adminAPI.getProcurementOrders({ order_no: number, page, page_size: 100 })
    const result: ApiResponse<AdminProcurementOrder[]> = response.data
    if (!Array.isArray(result.data)) throw new Error('Invalid procurement list')
    rows.push(...result.data.filter(row => row.local_order_no === number || row.parent_order_no === number))
    if (page === 1) pages = result.pagination?.total_page || 1
  }
  return rows
}
