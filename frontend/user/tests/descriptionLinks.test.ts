import test from 'node:test'
import assert from 'node:assert/strict'
import { descriptionLinks } from '../src/utils/descriptionLinks.ts'

test('supplier description links keep Chinese punctuation outside the URL', () => {
  const text = '打开 https://chatgpt.com/api/auth/session，将内容填写到这里。'
  const parts = descriptionLinks(text)
  assert.deepEqual(parts.filter(part => part.href), [{ text: 'https://chatgpt.com/api/auth/session', href: 'https://chatgpt.com/api/auth/session' }])
  assert.equal(parts.map(part => part.text).join(''), text)
})

test('multiple web links preserve surrounding text and query strings', () => {
  const text = 'See (https://example.com/help). Then https://example.com/check?a=1&b=2。'
  const parts = descriptionLinks(text)
  assert.deepEqual(parts.filter(part => part.href).map(part => part.href), ['https://example.com/help', 'https://example.com/check?a=1&b=2'])
  assert.equal(parts.map(part => part.text).join(''), text)
})

test('non-web schemes, credentials and invisible URL controls remain plain text', () => {
  for (const text of ['javascript:alert(1)', 'data:text/html,<script>alert(1)</script>', 'https://user:pass@example.com/', 'https://example.com/\u202eevil', 'https://']) {
    assert.equal(descriptionLinks(text).some(part => part.href), false)
    assert.equal(descriptionLinks(text).map(part => part.text).join(''), text)
  }
})

test('HTML markup remains literal text around safe links', () => {
  const text = '<img src=x onerror=alert(1)> https://example.com/help <script>alert(1)</script>'
  const parts = descriptionLinks(text)
  assert.equal(parts.filter(part => part.href).length, 1)
  assert.ok(parts.some(part => !part.href && part.text.includes('<img')))
  assert.equal(parts.map(part => part.text).join(''), text)
})
