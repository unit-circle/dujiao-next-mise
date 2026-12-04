export const afterSaleStates = ['preparing', 'releasing', 'pending', 'approved', 'upstream_pending', 'settling', 'refunded', 'rejected', 'manual_review'] as const
export function afterSaleState(value: string): string { return (afterSaleStates as readonly string[]).includes(value) ? value : 'unknown' }
export function canReviewAfterSale(row: { status: string } | null): boolean { return !!row && ['pending', 'manual_review'].includes(row.status) }
export function canFreezeAfterSale(row: { status: string; cash_status: string } | null): boolean { return !!row && row.status === 'refunded' && ['none', 'canceled', ''].includes(row.cash_status) }
export function canSettleAfterSale(row: { status: string; cash_status: string } | null, reference: string, confirmed: boolean): boolean { return !!row && row.status === 'refunded' && row.cash_status === 'frozen' && reference.trim().length > 0 && confirmed }
