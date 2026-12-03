import test from 'node:test'
import assert from 'node:assert/strict'
import { submittedAccountEmail } from '../src/utils/submittedAccount.ts'

test('reads only the email in this submitted user object', () => {
  assert.equal(submittedAccountEmail(JSON.stringify({ user: { email: 'buyer+shop@example.test' }, accessToken: 'synthetic-unused-credential' })), 'buyer+shop@example.test')
  assert.equal(submittedAccountEmail(JSON.stringify({ user: { email: '  Buyer@Example.test  ' } })), 'Buyer@Example.test')
  assert.equal(submittedAccountEmail(JSON.stringify({ email: 'other@example.test', account: { email: 'other@example.test' } })), '')
})

test('two account reads never retain a previous email', () => {
  assert.equal(submittedAccountEmail('{"user":{"email":"first@example.test"}}'), 'first@example.test')
  assert.equal(submittedAccountEmail('{"user":{"email":"second@example.test"}}'), 'second@example.test')
  assert.equal(submittedAccountEmail('{"user":{}}'), '')
  assert.equal(submittedAccountEmail('not JSON'), '')
})

test('missing, malformed and wrongly typed session fields have no account preview', () => {
  for (const value of [undefined, null, {}, 42, '', 'null', '[]', '{', '"value"', '{"user":[]}', '{"user":{"email":42}}', '{"user":{"email":null}}', '{"user":{"email":{}}}']) {
    assert.equal(submittedAccountEmail(value), '')
  }
})

test('rejects oversized input and invalid mailbox boundaries', () => {
  assert.equal(submittedAccountEmail(' '.repeat(131073)), '')
  for (const email of ['a'.repeat(65) + '@example.test', 'a@' + 'b'.repeat(64) + '.test', 'a'.repeat(255), 'a@localhost', 'a@@example.test', '.a@example.test', 'a.@example.test', 'a..b@example.test', 'a b@example.test', 'a@-example.test', 'a@example-.test']) {
    assert.equal(submittedAccountEmail(JSON.stringify({ user: { email } })), '')
  }
})

test('rejects markup, controls, invisible characters and display-name syntax', () => {
  for (const email of ['<script>@example.test', 'Name <a@example.test>', 'a\n@example.test', 'a@example.test\r', '\u202ea@example.test', 'a\u200b@example.test', 'a@example.test\u2028', 'a@example.test\u0000']) {
    assert.equal(submittedAccountEmail(JSON.stringify({ user: { email } })), '')
  }
})
