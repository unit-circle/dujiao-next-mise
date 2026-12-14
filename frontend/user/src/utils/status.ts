export type TranslateFn = (...args: any[]) => string

export interface DirectClosure {
  reason: 'ineligible' | 'undelivered'
  refund_status: 'pending' | 'credited' | 'review'
  amount: string
  currency: string
}

// A supplier release or a manually edited order status does not prove a wallet credit.
export function directRefundState(closure: DirectClosure): DirectClosure['refund_status'] {
  if (closure.refund_status === 'pending') return 'pending'
  if (closure.refund_status === 'credited' && Number.isFinite(Number(closure.amount))
    && Number(closure.amount) > 0 && closure.currency) return 'credited'
  return 'review'
}

export function orderDisplayStatus(order: { status?: string; direct_closure?: DirectClosure | null }): string {
  return order.direct_closure ? `direct_${directRefundState(order.direct_closure)}` : order.status || ''
}

export function needsDirectClosureRefresh(order?: { order_no: string; status: string; direct_closure?: DirectClosure | null } | null) {
  if (!order?.order_no) return false
  if (order.direct_closure) return order.direct_closure.refund_status === 'pending'
  return /^MQ[0-9a-f]{32}(?:-\d+)?$/.test(order.order_no) && ['paid', 'fulfilling'].includes(order.status)
}

export const orderStatusLabel = (t: TranslateFn, status?: string) => {
  if (!status) return '-'
  const map: Record<string, string> = {
    pending_payment: t('order.status.pending_payment'),
    paid: t('order.status.paid'),
    fulfilling: t('order.status.fulfilling'),
    partially_delivered: t('order.status.partially_delivered'),
    partially_refunded: t('order.status.partially_refunded'),
    delivered: t('order.status.delivered'),
    completed: t('order.status.completed'),
    expired: t('order.status.expired'),
    canceled: t('order.status.canceled'),
    refunded: t('order.status.refunded'),
    direct_credited: t('directClosure.credited'),
    direct_pending: t('directClosure.pending'),
    direct_review: t('directClosure.review'),
  }
  return map[status] || status
}

export type BadgeTone = 'success' | 'warning' | 'info' | 'danger' | 'accent' | 'neutral'

export const orderStatusVariant = (status?: string): BadgeTone => {
  switch (status) {
    case 'direct_pending':
    case 'direct_review':
    case 'pending_payment':
    case 'partially_refunded':
      return 'warning'
    case 'paid':
    case 'delivered':
    case 'completed':
      return 'success'
    case 'partially_delivered':
    case 'direct_credited':
    case 'refunded':
      return 'info'
    case 'fulfilling':
      return 'accent'
    case 'expired':
      return 'danger'
    case 'canceled':
    default:
      return 'neutral'
  }
}
