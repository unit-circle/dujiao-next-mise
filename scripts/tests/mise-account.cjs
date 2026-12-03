// Local-only browser checks. Account, email and wallet responses are synthetic.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const base = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const output = process.env.MISE_QA_OUTPUT
const emailPreview = process.env.MISE_EMAIL_PREVIEW
if (!output || !['127.0.0.1', 'localhost'].includes(new URL(base).hostname)) throw new Error('Local preview and output required')
fs.mkdirSync(output, { recursive: true })
const labels = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../frontend/user/src/i18n/locales/zh-CN.json'), 'utf8'))
const profile = { id: 101, nickname: '本地测试账户', email: 'buyer@example.test', email_verified_at: '2026-12-01T00:00:00Z', email_change_mode: 'change_with_old_and_new', locale: 'zh-CN', has_password: true }
const order = { id: 201, order_no: 'QA-ACCOUNT-ORDER-201', status: 'completed', total_amount: '120.00', currency: 'CNY', created_at: '2026-12-01T12:00:00Z', items: [], children: [] }
const pagination = { page: 1, page_size: 20, total: 1, total_page: 1 }
const results = [], errors = [], mutations = []
let activePage

async function checkWidth(page, name) {
  const dimensions = await page.evaluate(() => ({ width: innerWidth, scroll: document.documentElement.scrollWidth }))
  assert.ok(dimensions.scroll <= dimensions.width + 1, `${name}: horizontal overflow ${JSON.stringify(dimensions)}`)
}

async function setup(browser, template, authenticated) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1080 }, locale: 'zh-CN' })
  const state = { failEmail: false, sends: 0 }
  await context.addInitScript(({ template, authenticated, profile }) => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('dj-storefront-template', template)
    if (authenticated) {
      localStorage.setItem('user_token', 'synthetic-local-auth')
      localStorage.setItem('user_profile', JSON.stringify(profile))
    }
  }, { template, authenticated, profile })
  await context.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== new URL(base).origin) return route.abort()
    if (url.pathname === '/__qa-email-preview') return route.fulfill({ contentType: 'text/html; charset=utf-8', body: fs.readFileSync(emailPreview, 'utf8') })
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const p = url.pathname.replace('/api/v1', '')
    const method = route.request().method()
    let data = [], pageInfo
    if (p === '/public/config') data = {
      brand: { site_name: '单位圆商店' }, currency: 'CNY', storefront_template: template,
      registration_enabled: true, email_verification_enabled: true, seo: {}, scripts: [],
      captcha: { provider: 'none', scenes: {} }, nav_config: { builtin: { blog: true, about: true, notice: true }, custom_items: [] },
    }
    else if (p === '/me' || p === '/auth/me') data = profile
    else if (p === '/orders') { data = [order]; pageInfo = pagination }
    else if (p === '/orders/stats') data = { by_status: { completed: 1 } }
    else if (p === '/wallet') data = { balance: '125.50' }
    else if (p === '/wallet/transactions') { data = [{ id: 301, type: 'recharge', amount: '125.50', balance_after: '125.50', created_at: '2026-12-01T10:00:00Z' }]; pageInfo = pagination }
    else if (p === '/wallet/recharges' || p === '/affiliate/commissions' || p === '/affiliate/withdraws') { data = []; pageInfo = { ...pagination, total: 0 } }
    else if (p === '/affiliate/dashboard') data = { status: 'active', affiliate_code: 'synthetic-referral', available_commission: '0.00', withdrawn_commission: '0.00' }
    else if (p === '/me/2fa/status') data = { enabled: false }
    else if (p === '/me/google' || p === '/me/telegram') data = { bound: false }
    else if (p === '/me/login-logs') data = []
    else if (p === '/me/email/send-verify-code' || p === '/auth/send-verify-code') {
      assert.equal(method, 'POST')
      state.sends++
      mutations.push(p)
      if (state.failEmail) {
        state.failEmail = false
        return route.fulfill({ status: 400, json: { status_code: 400, msg: '本地模拟：验证码发送失败，请重试', data: null } })
      }
      await new Promise(resolve => setTimeout(resolve, 250))
      data = {}
    }
    else if (method !== 'GET' && p !== '/wallet/payment-channels') {
      errors.push(`Unexpected mutation ${method} ${p}`)
      return route.fulfill({ status: 400, json: { status_code: 400, msg: 'Synthetic test blocks this operation', data: null } })
    }
    await route.fulfill({ json: { status_code: 0, msg: 'ok', data, ...(pageInfo ? { pagination: pageInfo } : {}) } })
  })
  const page = await context.newPage()
  activePage = page
  page.on('pageerror', e => errors.push(`${template}: ${e.message}`))
  return { context, page, state }
}

async function accountChecks(browser, template) {
  const { context, page, state } = await setup(browser, template, true)
  await page.goto(`${base}/me`)
  await page.locator('.account-order-table').getByText(order.order_no, { exact: true }).waitFor()
  assert.equal(new URL(page.url()).pathname, '/me')
  assert.equal(await page.locator('.mise-account-primary button').count(), 4)
  assert.match(await page.locator('.account-order-table').innerText(), /120\.00 CNY/)
  await checkWidth(page, `${template} desktop orders`)
  await page.screenshot({ path: path.join(output, `${template}-account-desktop.png`), fullPage: true })
  await page.locator('.mise-account-primary').getByRole('button', { name: labels.personalCenter.tabs.wallet, exact: true }).click()
  await page.getByText('125.50 CNY', { exact: true }).first().waitFor()
  assert.equal(new URL(page.url()).pathname, '/me/wallet')
  await page.locator('.mise-account-more summary').click()
  await page.locator('.mise-account-secondary').getByRole('button', { name: labels.personalCenter.tabs.profile, exact: true }).click()
  await page.waitForURL('**/me/profile')
  assert.equal(new URL(page.url()).pathname, '/me/profile')
  assert.ok(await page.locator('input').evaluateAll(nodes => nodes.some(n => n.value === '本地测试账户')))
  assert.equal(await page.locator('.mise-account-more').getAttribute('open'), null)
  await page.locator('.mise-account-primary').getByRole('button', { name: labels.personalCenter.tabs.security, exact: true }).click()
  const oldCode = page.getByLabel(labels.personalCenter.security.oldCodeLabel, { exact: true })
  await oldCode.waitFor()
  assert.equal(await oldCode.getAttribute('autocomplete'), 'one-time-code')
  await oldCode.fill('012345')
  const oldField = page.locator('.verification-code-field').filter({ has: oldCode })
  state.failEmail = true
  await oldField.getByRole('button').click()
  await oldField.getByRole('alert').getByText(/验证码发送失败/).waitFor()
  assert.equal(await oldCode.getAttribute('aria-invalid'), 'true')
  assert.equal(await oldField.getByRole('button').isDisabled(), false)
  await oldField.getByRole('button').click()
  await oldField.getByText(labels.auth.codeDelivery.sent, { exact: true }).waitFor()
  assert.ok(await oldField.getByRole('button').isDisabled())
  assert.equal(await oldCode.getAttribute('aria-invalid'), null)
  assert.match(await oldField.getByRole('button').innerText(), /\d+/)
  assert.equal(state.sends, 2)
  await page.screenshot({ path: path.join(output, `${template}-security-code.png`), fullPage: true })
  await page.goto(`${base}/me/overview`)
  await page.locator('.mise-account').waitFor()
  assert.equal(new URL(page.url()).pathname, '/me/overview')
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 })
    await page.goto(`${base}/me`)
    await page.locator('.account-mobile-orders').getByText(new RegExp(order.order_no)).waitFor()
    assert.equal(await page.locator('.account-order-table').isVisible(), false)
    await checkWidth(page, `${template} mobile ${width}`)
    if (width === 390) await page.screenshot({ path: path.join(output, `${template}-account-mobile.png`), fullPage: true })
  }
  results.push({ template, account: 'passed', order: order.order_no, balance: '125.50 CNY', emailSends: state.sends })
  await context.close()
}

async function emailCodeChecks(browser, template) {
  const { context, page, state } = await setup(browser, template, false)
  for (const route of ['register', 'forgot']) {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto(`${base}/auth/${route}`)
    const field = page.locator('.verification-code-field')
    await field.waitFor()
    await page.locator('input[type="email"]').fill('buyer@example.test')
    state.failEmail = true
    await field.getByRole('button').click()
    await field.getByRole('alert').getByText(/验证码发送失败/).waitFor()
    assert.equal(await field.locator('input').getAttribute('aria-invalid'), 'true')
    assert.equal(await field.getByRole('button').isDisabled(), false)
    await field.getByRole('button').click()
    await field.getByText(labels.auth.codeDelivery.sent, { exact: true }).waitFor()
    assert.ok(await field.getByRole('button').isDisabled())
    assert.equal(await field.locator('input').getAttribute('aria-invalid'), null)
    await field.locator('input').fill('012345')
    const before = await field.getByRole('button').innerText()
    await page.waitForFunction(({ selector, before }) => document.querySelector(selector)?.textContent.trim() !== before, { selector: '.verification-code-controls button', before })
    assert.equal(await field.locator('input').inputValue(), '012345')
    assert.equal(await field.locator('input').evaluate(n => getComputedStyle(n).fontSize), '26px')
    await checkWidth(page, `${template} ${route}`)
    await page.screenshot({ path: path.join(output, `${template}-${route}-code-mobile.png`), fullPage: true })
  }
  assert.equal(state.sends, 4)
  results.push({ template, verificationFields: 'passed', syntheticSendAttempts: state.sends })
  await context.close()
}

;(async () => {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  try {
    for (const template of ['classic', 'vault', 'atelier']) {
      await accountChecks(browser, template)
      await emailCodeChecks(browser, template)
    }
    const { context, page } = await setup(browser, 'classic', false)
    for (const width of [1440, 390, 320]) {
      await page.setViewportSize({ width, height: 900 })
      await page.goto(`${base}/__qa-email-preview`)
      assert.equal(await page.locator('[data-verification-code]').innerText(), '012345')
      assert.equal(await page.locator('[data-verification-code]').evaluate(n => getComputedStyle(n).fontSize), '36px')
      await page.getByText('有效期 10 分钟，请尽快完成验证。', { exact: true }).last().waitFor()
      await checkWidth(page, `email ${width}`)
      await page.screenshot({ path: path.join(output, `email-preview-${width}.png`), fullPage: true })
    }
    await context.close()
    results.push({ emailPreview: 'passed', syntheticCode: '012345', widths: [1440, 390, 320] })
    assert.deepEqual(errors, [])
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: true, results, errors, mutationCount: mutations.length }, null, 2))
    console.log(JSON.stringify({ passed: true, checks: results.length, output }))
  } catch (error) {
    if (activePage && !activePage.isClosed()) await activePage.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: false, results, errors, error: String(error.stack || error) }, null, 2))
    throw error
  } finally { await browser.close() }
})().catch(error => { console.error(error); process.exitCode = 1 })
