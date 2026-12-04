import { afterEach, describe, expect, it } from 'vitest'
import { createApp, nextTick, reactive, type App } from 'vue'
import ProductStockStatus from './ProductStockStatus.vue'
import i18n from '@/i18n'

let app: App | undefined
let root: HTMLDivElement | undefined
const stock = (overrides = {}) => ({
  is_mapped: true, fulfillment_type: 'auto', auto_stock_available: -1,
  auto_stock_total: 0, auto_stock_locked: 0, auto_stock_sold: 0, manual_stock_total: 0,
  ...overrides,
})

function mount(product = stock()) {
  root = document.createElement('div')
  document.body.appendChild(root)
  const props = reactive({ product })
  app = createApp(ProductStockStatus, props).use(i18n)
  app.mount(root)
  return props
}

afterEach(() => {
  app?.unmount()
  root?.remove()
  i18n.global.locale.value = 'zh-CN'
})

describe('product inventory display', () => {
  it.each([
    ['zh-CN', '上游库存不限'],
    ['zh-TW', '上游庫存不限'],
    ['en-US', 'Unlimited upstream stock'],
  ] as const)('renders the upstream -1 sentinel without zero or sold-out color in %s', (locale, label) => {
    i18n.global.locale.value = locale
    mount()
    expect(root!.textContent).toBe(label)
    expect(root!.querySelector('[data-product-stock]')!.className).toContain('text-emerald-700')
    expect(root!.querySelector('[data-product-stock]')!.className).not.toContain('rose')
  })

  it('shows only the finite upstream availability, never local card totals or sales', () => {
    mount(stock({ auto_stock_available: 12, auto_stock_total: 999, auto_stock_locked: 8, auto_stock_sold: 77 }))
    expect(root!.textContent).toBe('上游可用库存 12')
    expect(root!.textContent).not.toMatch(/999|77|锁定|已售/)
  })

  it('still marks a real upstream zero as sold out', () => {
    mount(stock({ auto_stock_available: 0 }))
    expect(root!.textContent).toBe('上游库存 0 · 已售罄')
    expect(root!.querySelector('[data-product-stock]')!.className).toContain('text-rose-700')
  })

  it('keeps the local card inventory, reservation and sales summary unchanged', () => {
    mount(stock({ is_mapped: false, auto_stock_available: 6, auto_stock_total: 9, auto_stock_locked: 3, auto_stock_sold: 24 }))
    expect(root!.textContent).toBe('库存 6/9 · 锁定 3 · 已售 24')
    expect(root!.querySelector('[data-product-stock]')!.className).toContain('text-emerald-700')
  })

  it('keeps a sold-out local card product red with its genuine local counts', () => {
    mount(stock({ is_mapped: false, auto_stock_available: 0, auto_stock_total: 2, auto_stock_locked: 2, auto_stock_sold: 7 }))
    expect(root!.textContent).toBe('库存 0/2 · 锁定 2 · 已售 7')
    expect(root!.querySelector('[data-product-stock]')!.className).toContain('text-rose-700')
  })

  it('uses the mapped manual availability instead of the irrelevant automatic zero', () => {
    mount(stock({ fulfillment_type: 'manual', manual_stock_total: -1, auto_stock_available: 0 }))
    expect(root!.textContent).toBe('上游库存不限')
  })

  it('updates after a refreshed upstream count reaches zero', async () => {
    const props = mount()
    props.product.auto_stock_available = 0
    await nextTick()
    expect(root!.textContent).toBe('上游库存 0 · 已售罄')
    props.product.auto_stock_available = 15
    await nextTick()
    expect(root!.textContent).toBe('上游可用库存 15')
  })
})
