const STOCK_DISPLAY_EXACT = 'exact'
const STOCK_DISPLAY_HIDDEN = 'hidden'
const STOCK_STATUS_UNLIMITED = 'unlimited'
const STOCK_STATUS_IN_STOCK = 'in_stock'
const STOCK_STATUS_LOW_STOCK = 'low_stock'
const STOCK_STATUS_OUT_OF_STOCK = 'out_of_stock'

export type PublicStockDisplay =
  | { kind: 'unlimited' }
  | { kind: 'out' }
  | { kind: 'remaining'; count: number }
  | { kind: 'in_stock' }
  | { kind: 'low_stock' }
  | { kind: 'hidden' }
  | { kind: 'range'; min: number; max: number }
  | { kind: 'range_plus'; min: number }

// The public API uses -1 for unlimited stock, including upstream products shown as auto.
export const normalizeStockTotal = (value: unknown): number => {
  const numberValue = Number(value)
  if (!Number.isFinite(numberValue)) return 0
  if (numberValue === -1) return -1
  return Math.max(Math.floor(numberValue), 0)
}

export const availableStockFromQuantity = (value: unknown): number | null => {
  const quantity = normalizeStockTotal(value)
  return quantity === -1 ? null : quantity
}

const normalizeStockStatus = (value: unknown, fallbackQuantity: number | null) => {
  const status = String(value || '').trim()
  if (
    status === STOCK_STATUS_UNLIMITED ||
    status === STOCK_STATUS_IN_STOCK ||
    status === STOCK_STATUS_LOW_STOCK ||
    status === STOCK_STATUS_OUT_OF_STOCK
  ) {
    return status
  }
  if (fallbackQuantity === null || fallbackQuantity === -1) return STOCK_STATUS_UNLIMITED
  if (fallbackQuantity <= 0) return STOCK_STATUS_OUT_OF_STOCK
  if (fallbackQuantity <= 5) return STOCK_STATUS_LOW_STOCK
  return STOCK_STATUS_IN_STOCK
}

const isQuantityHidden = (product: any, sku: any) => {
  if (sku?.stock_quantity_hidden === true) return true
  if (product?.stock_quantity_hidden === true) return true
  return String(product?.stock_display_mode || sku?.stock_display_mode || STOCK_DISPLAY_EXACT).trim() !== STOCK_DISPLAY_EXACT
}

export const resolveSkuAvailableStock = (product: any, sku: any): number | null => {
  if (!sku) return 0
  if (isQuantityHidden(product, sku)) {
    const status = normalizeStockStatus(sku?.stock_status, null)
    if (status === STOCK_STATUS_OUT_OF_STOCK) return 0
    return null
  }
  if (product?.fulfillment_type === 'upstream') {
    return availableStockFromQuantity(sku?.upstream_stock)
  }
  if (product?.fulfillment_type === 'auto') {
    return availableStockFromQuantity(sku?.auto_stock_available)
  }
  return availableStockFromQuantity(sku?.manual_stock_total)
}

export const resolveSkuStockDisplay = (product: any, sku: any): PublicStockDisplay => {
  const available = resolveSkuAvailableStock(product, sku)
  const hidden = isQuantityHidden(product, sku)
  const status = normalizeStockStatus(sku?.stock_status, available)

  if (status === STOCK_STATUS_UNLIMITED) return { kind: 'unlimited' }
  if (status === STOCK_STATUS_OUT_OF_STOCK) return { kind: 'out' }

  if (!hidden) {
    return { kind: 'remaining', count: Math.max(available ?? 0, 0) }
  }

  const display = String(sku?.stock_display || '').trim()
  const min = Number(sku?.stock_range_min)
  const max = Number(sku?.stock_range_max)
  if (display.startsWith('range_') && Number.isFinite(min) && min > 0) {
    if (Number.isFinite(max) && max >= min) {
      return { kind: 'range', min: Math.floor(min), max: Math.floor(max) }
    }
    return { kind: 'range_plus', min: Math.floor(min) }
  }
  if (display === STOCK_DISPLAY_HIDDEN) return { kind: 'hidden' }
  if (status === STOCK_STATUS_LOW_STOCK) return { kind: 'low_stock' }
  return { kind: 'in_stock' }
}
