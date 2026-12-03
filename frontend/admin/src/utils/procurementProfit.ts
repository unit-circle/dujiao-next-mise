// The API converts refunds using the procurement's frozen FX rate. Never use
// connection.exchange_rate here: it is today's catalog pricing configuration.
export const procurementRefundInLocal = (order: {
  upstream_refunded_amount?: string | number
  upstream_refunded_local_amount?: string | null
}): number | null => {
  const refund = Number(order.upstream_refunded_amount || 0)
  if (!Number.isFinite(refund) || refund < 0) return null
  if (refund === 0) return 0
  if (order.upstream_refunded_local_amount == null) return null
  const local = Number(order.upstream_refunded_local_amount)
  return Number.isFinite(local) && local >= 0 ? local : null
}
