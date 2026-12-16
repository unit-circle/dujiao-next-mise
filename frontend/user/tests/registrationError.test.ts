import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { registrationErrorField } from '../src/utils/registrationError.ts'

test('registration handles all three translations of each password and verification response', () => {
  const messages = readFileSync(new URL('../../../internal/i18n/messages.go', import.meta.url), 'utf8')
  for (const key of [
    'password_weak', 'password_min_length', 'password_require_upper', 'password_require_lower',
    'password_require_number', 'password_require_special',
    'verify_code_invalid', 'verify_code_expired', 'verify_code_attempts_exceeded',
  ]) {
    const entries = [...messages.matchAll(new RegExp('"error\\.' + key + '":\\s*"([^"]+)"', 'g'))]
    assert.equal(entries.length, 3, key)
    for (const [, message] of entries) {
      assert.equal(registrationErrorField(message.replace('%d', '12')),
        key.startsWith('password_') ? 'password' : 'code', message)
    }
  }
})

test('unrelated errors never mark the verification code invalid', () => {
  for (const message of ['邮箱已注册', '邀请码无效', 'Too many requests, please try again later', '未知错误']) {
    assert.equal(registrationErrorField(message), 'form')
  }
})

test('registration templates bind only field-specific errors to the code component', () => {
  for (const dir of ['views', 'templates/vault', 'templates/atelier']) {
    const view = readFileSync(new URL('../src/' + dir + '/auth/Register.vue', import.meta.url), 'utf8')
    assert.match(view, /<VerificationCodeField\b[^>]*:error-message="codeError"/)
    assert.match(view, /formValidation\.getError\('password'\)/)
    assert.match(view, /<Alert v-if="error"/)
  }
})
