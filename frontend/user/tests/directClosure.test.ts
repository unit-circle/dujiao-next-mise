import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  directRefundState, needsDirectClosureRefresh, orderDisplayStatus, orderStatusLabel, orderStatusVariant,
  type DirectClosure,
} from '../src/utils/status.ts'

const no = 'MQ' + 'a'.repeat(32)
const closure: DirectClosure = { reason: 'ineligible', refund_status: 'credited', amount: '37.89', currency: 'CNY' }

test('only a confirmed local credit earns the wallet badge, even if the order was marked refunded', () => {
  const translate = (key: string) => key
  for (const status of ['refunded', 'paid', 'fulfilling']) {
    for (const refund_status of ['pending', 'credited', 'review'] as const) {
      const key = orderDisplayStatus({ status, direct_closure: { ...closure, refund_status } })
      assert.equal(orderStatusLabel(translate, key), 'directClosure.' + refund_status)
      assert.equal(orderStatusVariant(key), refund_status === 'credited' ? 'info' : 'warning')
    }
    assert.equal(orderDisplayStatus({ status }), status)
    assert.equal(orderDisplayStatus({ status, direct_closure: null }), status)
  }
  for (const amount of ['0', '-120.00', 'bad', 'Infinity', '']) {
    assert.equal(directRefundState({ ...closure, amount }), 'review')
  }
  assert.equal(directRefundState({ ...closure, currency: '' }), 'review')
  assert.equal(directRefundState({ ...closure, refund_status: 'RELEASED' } as unknown as DirectClosure), 'review')
})

test('refresh only active direct orders and pending refunds, including child orders', () => {
  for (const order_no of [no, no + '-01']) {
    const order = { order_no, status: 'paid' }
    assert.equal(needsDirectClosureRefresh(order), true)
    assert.equal(needsDirectClosureRefresh({ ...order, status: 'fulfilling' }), true)
    assert.equal(needsDirectClosureRefresh({ ...order, status: 'delivered' }), false)
    assert.equal(needsDirectClosureRefresh({ ...order, status: 'refunded', direct_closure: { ...closure, refund_status: 'pending' } }), true)
    assert.equal(needsDirectClosureRefresh({ ...order, direct_closure: closure }), false)
    assert.equal(needsDirectClosureRefresh({ ...order, direct_closure: { ...closure, refund_status: 'review' } }), false)
  }
  assert.equal(needsDirectClosureRefresh(null), false)
  assert.equal(needsDirectClosureRefresh({ order_no: 'ordinary', status: 'paid' }), false)
})

test('direct closure copy is localized in every storefront language', () => {
  for (const locale of ['zh-CN', 'zh-TW', 'en-US']) {
    const src = readFileSync(new URL('../src/i18n/locales/' + locale + '.json', import.meta.url), 'utf8')
    const labels = JSON.parse(src).directClosure
    for (const key of ['credited', 'pending', 'review', 'closed', 'ineligible', 'undelivered', 'amount',
      'expected', 'destination', 'wallet', 'state', 'received', 'processing', 'checking', 'pendingHint', 'reviewHint']) {
      assert.ok(labels[key]?.trim(), locale + ' ' + key)
    }
    assert.equal(new Set([labels.credited, labels.pending, labels.review]).size, 3)
  }
})
