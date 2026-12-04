// Synthetic browser regression. Every API request is intercepted locally;
// no real email, order, withdrawal, or payment can leave this test context.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const userBase = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const adminBase = process.env.MISE_ADMIN_PREVIEW || 'http://127.0.0.1:15174'
const output = process.env.MISE_QA_OUTPUT
for (const url of [userBase, adminBase]) {
  const parsed = new URL(url)
  if (!['localhost', '127.0.0.1'].includes(parsed.hostname) || !['http:', 'https:'].includes(parsed.protocol)) throw new Error('Only local previews are allowed')
}
if (!output) throw new Error('MISE_QA_OUTPUT is required')
fs.mkdirSync(output, { recursive: true })
const locales = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../frontend/user/src/i18n/locales/zh-CN.json'), 'utf8'))
const text = locales.walletWithdraw
if (!text) throw new Error('Withdrawal translations have not been integrated')
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=', 'base64')
const profile = { id: 101, display_name: '本地测试账户', email: 'wallet@example.test', email_verified_at: '2026-12-01T00:00:00Z', email_change_mode: 'change_with_old_and_new', locale: 'zh-CN', status: 'active', has_password: true }
const state = {
  available: '100.00', frozen: '0.00', eligible: '100.00', verified: true,
  rows: [], nextID: 1, sends: 0, confirmations: 0, paid: 0, settingsLoadFailures: 0, preferences: { enabled: false, threshold: '20.00', last_sent_at: null },
  policy: { enabled: true, rules_confirmed: true, currency: 'CNY', minimum_amount: '20.00', fee_percent: '1.00', fee_fixed: '0.00', fee_mode: 'deduct', allowed_sources: ['cash_recharge', 'cash_refund', 'settled_commission'], channels: ['alipay_qr', 'alipay_account', 'wechat_qr', 'wechat_group'], source_review_mode: 'verified_ledger' },
}
const results = [], errors = [], mutations = []
let activePage
const summary = () => ({ available_balance: state.available, frozen_balance: state.frozen, total_balance: (Number(state.available) + Number(state.frozen)).toFixed(2), withdrawable_balance: state.eligible, sources_verified: state.verified, policy: state.policy })
async function setup(browser, admin = false) {
  const base = admin ? adminBase : userBase
  const context = await browser.newContext({ viewport: { width: 1440, height: 1080 }, locale: 'zh-CN' })
  await context.addInitScript(({ admin, profile }) => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('admin_locale', 'zh-CN')
    if (admin) { localStorage.setItem('admin_token', 'synthetic-admin'); localStorage.setItem('admin_is_super', '1') }
    else { localStorage.setItem('user_token', 'synthetic-user'); localStorage.setItem('user_profile', JSON.stringify(profile)); localStorage.setItem('dj-storefront-template', 'classic') }
  }, { admin, profile })
  await context.route('**/*', async route => {
    const req = route.request(), url = new URL(req.url())
    if (url.origin !== new URL(base).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const p = url.pathname.replace('/api/v1', ''), method = req.method()
    const ok = data => route.fulfill({ json: { status_code: 0, msg: 'ok', data } })
    const fail = msg => route.fulfill({ json: { status_code: 400, msg, data: null } })
    if (method !== 'GET') mutations.push(`${method} ${p}`)
    if (p === '/public/config') return ok({ brand: { site_name: '本地测试商店' }, currency: 'CNY', storefront_template: 'classic', registration_enabled: true, email_verification_enabled: true, seo: {}, scripts: [], captcha: { provider: 'none', scenes: {} }, nav_config: { builtin: {}, custom_items: [] } })
    if (p === '/me' || p === '/auth/me') return ok(profile)
    if (p === '/admin/authz/me') return ok({ is_super: true, roles: [], policies: [] })
    if (p === '/admin/compliance/status') return ok({ acknowledged: true })
    if (p === '/wallet') return ok({ balance: state.available, ...summary() })
    if (p === '/wallet/balance-alert') {
      if (method === 'PUT') { const body = req.postDataJSON(); assert.equal(typeof body.enabled, 'boolean'); assert.equal(typeof body.threshold, 'string'); state.preferences = { ...state.preferences, ...body } }
      return ok(state.preferences)
    }
    if (p === '/admin/wallet/withdrawal-settings') {
      if (method === 'GET' && state.settingsLoadFailures > 0) { state.settingsLoadFailures--; return fail('本地模拟：设置加载失败') }
      if (method === 'PUT') { const body = req.postDataJSON(); assert.equal(body.minimum_amount, '20.00'); assert.equal(body.fee_percent, '1.00'); assert.equal(body.fee_mode, 'deduct'); assert.equal(body.source_review_mode, 'verified_ledger'); state.policy = body }
      return ok(state.policy)
    }
    if (p === '/wallet/withdrawal-receipts' && method === 'POST') {
      assert.match(req.headers()['content-type'], /multipart\/form-data/)
      return ok({ id: 701, mime: 'image/png' })
    }
    if (/^\/(?:admin\/)?wallet\/withdrawal-receipts\/701$/.test(p) && method === 'GET') return route.fulfill({ contentType: 'image/png', headers: { 'Cache-Control': 'private, no-store' }, body: png })
    if (p === '/wallet/withdrawals' || p === '/admin/wallet/withdrawals') {
      if (method === 'GET') return ok({ items: [...state.rows].reverse(), total: state.rows.length, ...(admin ? {} : { summary: summary() }) })
      assert.equal(method, 'POST'); const body = req.postDataJSON()
      assert.match(body.request_id, /^[a-zA-Z0-9_-]{16,64}$/); assert.equal(body.amount, '20.00')
      const row = { id: state.nextID++, user_id: 101, amount: '20.00', debit: '20.00', fee: '0.20', payout: '19.80', currency: 'CNY', channel: body.channel, recipient: body.recipient, receipt_id: body.receipt_id, status: 'awaiting_email', admin_note: '', payout_reference: '', created_at: '2026-12-03T00:00:00Z' }
      state.rows.push(row); return ok(row)
    }
    const action = p.match(/^\/(admin\/)?wallet\/withdrawals\/(\d+)\/(send-code|confirm|cancel|review)$/)
    if (action && method === 'POST') {
      const row = state.rows.find(r => r.id === Number(action[2])); assert.ok(row)
      if (action[3] === 'send-code') { state.sends++; assert.equal(row.status, 'awaiting_email'); return ok({ sent: true, retry_after: 60 }) }
      if (action[3] === 'confirm') {
        if (req.postDataJSON().code !== '012345') return fail('本地模拟：确认码错误')
        assert.equal(row.status, 'awaiting_email'); row.status = 'pending'; state.available = '80.00'; state.eligible = '80.00'; state.frozen = '20.00'; state.confirmations++; return ok(row)
      }
      if (action[3] === 'cancel') { assert.ok(['awaiting_email', 'pending'].includes(row.status)); row.status = 'canceled'; state.available = '100.00'; state.eligible = '100.00'; state.frozen = '0.00'; return ok(row) }
      const body = req.postDataJSON()
      if (body.action === 'lock') { assert.equal(row.status, 'pending'); row.status = 'reviewing'; row.locked_by = 9 }
      else if (body.action === 'paid') { assert.equal(row.status, 'reviewing'); assert.equal(body.source_reviewed, true); assert.equal(body.payout_reference, 'SYNTHETIC-RECEIPT-001'); row.status = 'paid'; row.payout_reference = body.payout_reference; state.frozen = '0.00'; state.paid++ }
      else if (body.action === 'reject') { assert.ok(body.note); row.status = 'rejected'; state.frozen = '0.00'; state.available = '100.00'; state.eligible = '100.00' }
      else throw new Error('Unexpected review action')
      return ok(row)
    }
    if (method !== 'GET') { errors.push(`Unexpected mutation ${method} ${p}`); return fail('Unexpected operation blocked') }
    if (p === '/orders/stats' || p === '/wallet/recharges/stats') return ok({ by_status: {} })
    if (p === '/affiliate/dashboard') return ok({ status: 'active', available_commission: '0.00', withdrawn_commission: '0.00' })
    if (p === '/me/wallet/commission-transfer') return ok({ available_amount: '0.00', currency: 'CNY' })
    if (p === '/me/guest-orders') return ok({ email: profile.email, email_verified: true, claimable_orders: 0, guest_wallet_supported: true, claimable_balance: '0.00', currency: 'CNY' })
    if (p === '/me/2fa/status') return ok({ enabled: false })
    if (p === '/me/google' || p === '/me/telegram') return ok({ bound: false })
    if (p === '/me/team') return ok({ owned_team: null, members: [], memberships: [], invitations: [], audit: [], requires_reauthentication: true })
    return route.fulfill({ json: { status_code: 0, msg: 'ok', data: [], pagination: { page: 1, page_size: 20, total: 0, total_page: 1 } } })
  })
  const page = await context.newPage(); activePage = page
  page.on('pageerror', e => errors.push(e.message))
  return { context, page }
}
async function noOverflow(page) { const d = await page.evaluate(() => ({ w: innerWidth, scroll: document.documentElement.scrollWidth })); assert.ok(d.scroll <= d.w + 1, `Horizontal overflow ${JSON.stringify(d)}`) }
async function userChecks(browser) {
  const { context, page } = await setup(browser)
  await page.goto(`${userBase}/me/withdrawals`)
  const panel = page.locator('[data-withdraw-panel]')
  await panel.getByRole('button', { name: text.reviewApplication, exact: true }).waitFor()
  await panel.getByLabel(text.recipient, { exact: true }).fill('fixture@example.test')
  await panel.getByRole('button', { name: text.reviewApplication, exact: true }).click()
  await panel.getByText(text.confirmTitle, { exact: true }).waitFor()
  assert.equal(state.available, '100.00'); assert.equal(state.frozen, '0.00')
  assert.match(await panel.innerText(), /19\.80/)
  await panel.locator('.verification-code-controls button').click()
  assert.equal(state.sends, 1)
  await panel.getByLabel(text.emailCode, { exact: true }).fill('000000')
  await panel.getByRole('button', { name: text.confirmAndFreeze, exact: true }).click()
  await panel.getByText('本地模拟：确认码错误', { exact: true }).waitFor()
  assert.equal(state.frozen, '0.00')
  await panel.getByLabel(text.emailCode, { exact: true }).fill('012345')
  await panel.getByRole('button', { name: text.confirmAndFreeze, exact: true }).click()
  await panel.getByText(text.confirmed, { exact: true }).waitFor()
  assert.equal(state.confirmations, 1); assert.equal(state.available, '80.00'); assert.equal(state.frozen, '20.00')
  await panel.locator('article').getByRole('button', { name: text.cancel, exact: true }).click()
  await panel.getByText(text.canceled, { exact: true }).waitFor()
  assert.equal(state.available, '100.00'); assert.equal(state.frozen, '0.00')
  results.push('draft does not freeze; wrong code does not freeze; confirmation freezes once; cancellation releases')
  // A fresh page resets only client countdown; all API operations remain synthetic.
  await page.reload(); await panel.getByRole('button', { name: text.reviewApplication, exact: true }).waitFor()
  await panel.getByRole('combobox').selectOption('alipay_qr')
  await panel.locator('input[type=file]').setInputFiles({ name: 'synthetic.png', mimeType: 'image/png', buffer: png })
  await panel.getByText(text.uploaded, { exact: true }).waitFor()
  await panel.getByRole('button', { name: text.reviewApplication, exact: true }).click()
  await panel.getByRole('button', { name: text.viewReceipt, exact: true }).click()
  const dialog = page.getByRole('dialog'); const receiptImage = dialog.getByRole('img', { name: text.receipt }); await receiptImage.waitFor(); await receiptImage.evaluate(image => image.decode()); assert.ok(await receiptImage.evaluate(image => image.naturalWidth > 0))
  await page.keyboard.press('Escape')
  await panel.locator('.verification-code-controls button').click()
  await panel.getByLabel(text.emailCode, { exact: true }).fill('012345')
  await panel.getByRole('button', { name: text.confirmAndFreeze, exact: true }).click()
  await panel.getByText(text.confirmed, { exact: true }).waitFor()
  await page.setViewportSize({ width: 390, height: 900 }); await noOverflow(page)
  await page.screenshot({ path: path.join(output, 'user-withdrawal-mobile.png'), fullPage: true })
  state.policy.enabled = false
  await page.reload(); await panel.getByText(text.disabled, { exact: true }).waitFor()
  assert.equal(await panel.getByRole('button', { name: text.reviewApplication, exact: true }).count(), 0)
  results.push('private QR upload and preview; mobile layout; disabled configuration blocks new application')
  await page.goto(`${userBase}/me/overview`)
  const alert = page.locator('[data-balance-alert]'); await alert.getByText(text.alertTitle, { exact: true }).waitFor()
  assert.equal(await alert.getByRole('checkbox').isChecked(), false)
  await alert.getByRole('checkbox').check(); await alert.getByLabel(text.alertThreshold, { exact: true }).fill('30.00')
  await alert.getByRole('button', { name: text.save, exact: true }).click(); await alert.getByText(text.alertSaved, { exact: true }).waitFor()
  assert.deepEqual([state.preferences.enabled, state.preferences.threshold], [true, '30.00'])
  await noOverflow(page); await page.screenshot({ path: path.join(output, 'balance-alert-mobile.png'), fullPage: true })
  results.push('low-balance opt-in and threshold persisted through synthetic API; no email endpoint invoked')
  await context.close()
}
async function adminChecks(browser) {
  state.policy.enabled = false; state.policy.rules_confirmed = false; state.settingsLoadFailures = 1
  const { context, page } = await setup(browser, true)
  await page.goto(`${adminBase}/wallet-withdrawal-settings`)
  await page.getByRole('heading', { name: text.settingsTitle, exact: true }).waitFor()
  await page.locator('p[role="alert"]').filter({ hasText: '本地模拟：设置加载失败' }).waitFor()
  assert.equal(await page.locator('form').count(), 0)
  assert.equal(await page.getByRole('button', { name: text.save, exact: true }).count(), 0)
  await page.keyboard.press('Enter')
  assert.equal(mutations.filter(x => x === 'PUT /admin/wallet/withdrawal-settings').length, 0)
  await page.getByRole('button', { name: text.refresh, exact: true }).click()
  await page.getByLabel(text.settingsEnabled, { exact: true }).waitFor()
  results.push('settings load failure hides editable defaults and prevents PUT; explicit retry loads saved policy before editing')
  assert.equal(await page.getByLabel(text.settingsEnabled, { exact: true }).isChecked(), false)
  await page.getByLabel(text.settingsEnabled, { exact: true }).check()
  assert.equal(await page.getByRole('button', { name: text.save, exact: true }).isDisabled(), true)
  await page.getByLabel(text.rulesConfirmation, { exact: true }).check()
  await page.getByRole('button', { name: text.save, exact: true }).click()
  await page.getByText(text.settingsSaved, { exact: true }).waitFor()
  assert.equal(state.policy.enabled, true)
  await page.screenshot({ path: path.join(output, 'admin-withdrawal-settings.png'), fullPage: true })
  await page.goto(`${adminBase}/wallet-withdrawals`)
  await page.getByRole('heading', { name: text.adminTitle, exact: true }).waitFor()
  const pending = page.getByRole('row').filter({ hasText: text.status.pending }).first()
  await pending.getByRole('button', { name: text.details, exact: true }).click()
  const dialog = page.getByRole('dialog').first()
  await dialog.getByRole('button', { name: text.lock, exact: true }).click()
  await dialog.getByRole('button', { name: text.markPaid, exact: true }).waitFor()
  assert.equal(await dialog.getByRole('button', { name: text.markPaid, exact: true }).isDisabled(), true)
  await dialog.getByLabel(text.payoutReference, { exact: true }).fill('SYNTHETIC-RECEIPT-001')
  await dialog.getByLabel(text.manualPaidConfirmation, { exact: true }).check()
  await dialog.getByRole('button', { name: text.markPaid, exact: true }).click()
  await page.getByRole('cell', { name: text.status.paid, exact: true }).waitFor()
  assert.equal(state.paid, 1); assert.equal(state.available, '80.00'); assert.equal(state.frozen, '0.00')
  await page.screenshot({ path: path.join(output, 'admin-withdrawal-paid.png'), fullPage: true })
  results.push('admin settings require explicit confirmation; lock precedes manual payment; payment reference and acknowledgement required; settlement does not debit available balance again')
  await context.close()
}
;(async () => {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  try {
    await userChecks(browser); await adminChecks(browser); assert.deepEqual(errors, [])
    const result = { passed: true, syntheticOnly: true, results, mutations, codeSendsMocked: state.sends, confirmationsMocked: state.confirmations, paymentsRecordedMocked: state.paid, errors }
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify(result, null, 2)); console.log(JSON.stringify({ passed: true, checks: results.length, output }))
  } catch (error) {
    if (activePage && !activePage.isClosed()) await activePage.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: false, syntheticOnly: true, results, errors, error: String(error.stack || error) }, null, 2)); throw error
  } finally { await browser.close() }
})().catch(error => { console.error(error); process.exitCode = 1 })
