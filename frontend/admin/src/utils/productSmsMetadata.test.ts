import { describe, expect, it } from 'vitest'
import { hasSmsMetadata, isSmsProduct, normalizeProductSpecValues, smsMetadataUnchanged } from './productSmsMetadata'

describe('SMS metadata through the ordinary product editor', () => {
  const original = { fulfillment_type: 'manual', skus: [{ id: 7, sku_code: 'SMS', spec_values: { sms_receive_uses: 1, sms_receive_mode: 'card', 'zh-CN': '一次接码' } }] }
  it('keeps numeric entitlement across form population and submission', () => {
    const populated = normalizeProductSpecValues(original.skus[0]!.spec_values)
    const submitted = normalizeProductSpecValues(populated)
    expect(submitted).toEqual(original.skus[0]!.spec_values)
    expect(JSON.parse(JSON.stringify(submitted)).sms_receive_uses).toBe(1)
  })
  it('repairs a legacy integer string without coercing invalid counts', () => {
    expect(normalizeProductSpecValues({ sms_receive_uses: '1', sms_receive_mode: 'card' }).sms_receive_uses).toBe(1)
    for (const raw of ['0', '-1', '1.5', '1e2', '1000001', '']) {
      expect(normalizeProductSpecValues({ sms_receive_uses: raw }).sms_receive_uses).toBe(raw)
    }
  })
  it('does not alter ordinary localized labels', () => {
    expect(normalizeProductSpecValues({ 'zh-CN': ' 菲律宾 ', 'en-US': 'Philippines', count: 3, empty: '' })).toEqual({ 'zh-CN': '菲律宾', 'en-US': 'Philippines', count: '3' })
    expect(isSmsProduct({ skus: [{ spec_values: { 'zh-CN': '普通商品' } }] })).toBe(false)
    expect(hasSmsMetadata({ sms_receive_mode: '' })).toBe(true)
  })
  it('allows unrelated edits but rejects lost, replaced or changed SMS metadata', () => {
    expect(smsMetadataUnchanged(original, { ...original, skus: [{ ...original.skus[0]!, spec_values: { sms_receive_uses: '1', sms_receive_mode: 'card', 'zh-CN': '新说明' } }] })).toBe(true)
    expect(smsMetadataUnchanged(original, { ...original, skus: [] })).toBe(false)
    expect(smsMetadataUnchanged(original, { ...original, fulfillment_type: 'auto' })).toBe(false)
    for (const sku of [
      { ...original.skus[0]!, id: 8 }, { ...original.skus[0]!, sku_code: 'OTHER' },
      { ...original.skus[0]!, spec_values: {} },
      { ...original.skus[0]!, spec_values: { sms_receive_uses: 2, sms_receive_mode: 'card' } },
      { ...original.skus[0]!, spec_values: { sms_receive_uses: 1, sms_receive_mode: 'direct' } },
    ]) expect(smsMetadataUnchanged(original, { ...original, skus: [sku] })).toBe(false)
    expect(smsMetadataUnchanged({ skus: [] }, { skus: [] })).toBe(true)
  })
})
