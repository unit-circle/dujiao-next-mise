import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { displayNote, noteUrl, readNote, writeNote, type NoteSpan } from '../src/utils/deliveryNote.ts'
import { checkoutCopyText } from '../src/utils/checkoutCopy.ts'

describe('delivery note links', () => {
  it('allows paths and parameters previously rejected by keyword filters', () => {
    for (const url of [
      'https://example.org/api/auth/session',
      'https://example.org/tokens/guide?access_token=demo&refresh_token=example',
      'https://example.org/credentials?session=example&password=demo',
      'http://127.0.0.1:8080/sessions?next=%2Fhelp#guide',
      'https://example.org/%zz',
      'https://example.org/help?q=(test)',
    ]) {
      assert.equal(noteUrl(url), url)
      assert.deepEqual(displayNote(writeNote([['说明', url]])), [{ text: '说明', href: url }])
    }
  })

  it('preserves line breaks, ordinary URLs and explicit unlink through save/reload', () => {
    const spans: NoteSpan[] = ['第一行\n\n', ['帮助', 'https://example.org/session'], '\n', ['https://example.org/', '']]
    assert.deepEqual(readNote(writeNote(spans)), spans)
    const parts = displayNote(writeNote(spans))
    assert.equal(parts.map(part => part.text).join(''), '第一行\n\n帮助\nhttps://example.org/')
    assert.deepEqual(parts.filter(part => part.href).map(part => part.href), ['https://example.org/session'])
    assert.deepEqual(displayNote('访问 https://example.org/api/auth/session。').filter(part => part.href).map(part => part.href), ['https://example.org/api/auth/session'])
  })

  it('never makes script or HTML payloads into executable links', () => {
    for (const url of ['javascript:alert(1)', 'data:text/html,test', 'vbscript:msgbox(1)', '//example.org', 'not a URL', '']) {
      assert.equal(noteUrl(url), undefined)
      assert.equal(displayNote(writeNote([['<img src=x onerror=alert(1)>', url]]))[0]?.href, undefined)
    }
    assert.deepEqual(readNote('note:v1:[{}]'), ['note:v1:[{}]'])
    assert.deepEqual(readNote(writeNote(['note:v1:[{}]'])), ['note:v1:[{}]'])
    assert.equal(writeNote([]), '')
  })
})

describe('checkout copy', () => {
  it('uses only the selected locale and falls back for empty or malformed fields', () => {
    const settings = { 'zh-CN': { title: '确认订单', intro: '  ', deliveryTopNote: '第一行\n第二行' }, 'en-US': { title: 'Custom checkout' } }
    assert.equal(checkoutCopyText(settings, 'zh-CN', 'title', '结算'), '确认订单')
    assert.equal(checkoutCopyText(settings, 'en-US', 'title', 'Checkout'), 'Custom checkout')
    assert.equal(checkoutCopyText(settings, 'zh-TW', 'title', '結帳'), '結帳')
    assert.equal(checkoutCopyText(settings, 'zh-CN', 'intro', '默认'), '默认')
    assert.equal(checkoutCopyText(settings, 'zh-CN', 'deliveryTopNote', ''), '第一行\n第二行')
    assert.equal(checkoutCopyText(null, 'zh-CN', 'deliveryTopNote', ''), '')
    assert.equal(checkoutCopyText({ 'zh-CN': { title: 42 } }, 'zh-CN', 'title', '默认'), '默认')
  })
})
