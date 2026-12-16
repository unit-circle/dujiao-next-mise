// The current API uses the same status for all of these errors and returns
// localized text without a field key. Only match known registration responses
// from internal/i18n/messages.go. Unknown messages stay on the form.
const passwordErrors = [
  /^(?:密码强度不足|密碼強度不足|密码长度至少 \d+ 位|密碼長度至少 \d+ 位)$/,
  /^需包含(?:大写字母|大寫字母|小写字母|小寫字母|数字|數字|特殊字符)$/,
  /^Password (?:is too weak|must be at least \d+ characters|must include (?:an uppercase letter|a lowercase letter|a number|a special character))$/,
]
const codeErrors = new Set([
  '验证码错误', '验证码已过期', '验证码尝试次数过多',
  '驗證碼錯誤', '驗證碼已過期', '驗證碼嘗試次數過多',
  'Invalid verification code', 'Verification code expired', 'Too many verification attempts',
])

export function registrationErrorField(message: string): 'password' | 'code' | 'form' {
  if (passwordErrors.some(pattern => pattern.test(message))) return 'password'
  return codeErrors.has(message) ? 'code' : 'form'
}
