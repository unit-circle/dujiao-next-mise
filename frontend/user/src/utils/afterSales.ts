export function orderLeaves(order: any): any[] {
  if (Array.isArray(order?.children) && order.children.length) return order.children.flatMap(orderLeaves)
  return order?.order_no ? [order] : []
}

export function productRefundKind(product: any): 'sms' | 'supplier' | 'unsupported' {
  const specs = [product?.spec_values, ...(Array.isArray(product?.skus) ? product.skus.map((sku: any) => sku?.spec_values) : [])]
  if (specs.some(spec => Number.isSafeInteger(Number(spec?.sms_receive_uses)) && Number(spec.sms_receive_uses) > 0 && ['card', 'direct'].includes(spec.sms_receive_mode))) return 'sms'
  return product?.is_mapped === true ? 'supplier' : 'unsupported'
}

const statuses = new Set(['preparing', 'releasing', 'pending', 'approved', 'upstream_pending', 'settling', 'refunded', 'rejected', 'manual_review'])
export function afterSaleStatus(status?: string): string { return statuses.has(status || '') ? status! : 'unknown' }

export function canRequestRefund(value: { kind?: string; eligible?: boolean; order_no?: string; request?: { status?: string } | null } | null, orderNo: string, busy = false): boolean {
  // Server eligibility owns policy, deadlines and amounts. Do not infer eligibility from UI visibility.
  return !busy && !!orderNo && value?.order_no === orderNo && value.kind !== 'unsupported' && value.eligible === true && (!value.request || ['rejected', 'refunded'].includes(value.request.status || ''))
}
