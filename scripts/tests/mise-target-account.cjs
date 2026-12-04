// All accounts, credentials, quotes, orders and APIs in this test are synthetic.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const base = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const output = process.env.MISE_QA_OUTPUT
if (!output || !['127.0.0.1', 'localhost'].includes(new URL(base).hostname)) throw new Error('Local preview/output required')
fs.mkdirSync(output, { recursive: true })
const product = { id: 18, slug: 'chatgpt-plus', title: { 'zh-CN': 'ChatGPT Plus' }, description: {}, content: {}, images: [], price_amount: '120.00', is_active: true, fulfillment_type: 'upstream', purchase_type: 'member', skus: [{ id: 37, sku_code: 'chatgpt-plus-ph-code', price_amount: '120.00', is_active: true, stock_status: 'unlimited', spec_values: { 'zh-CN': '菲律宾' } }] }
const checkout = base + '/checkout/direct/chatgpt-plus?sku=chatgpt-plus-ph-direct'
const session = email => JSON.stringify({ user: { email }, accessToken: 'synthetic-nonsecret-test-input' })
;(async () => {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale: 'zh-CN' })
  const page = await context.newPage()
  const checks = [], errors = [], quoteBodies = [], urls = []
  let status = 'quoted', expires = 300, quoteCount = 0, orderCount = 0, delayNext = false, releaseDelayed
  const quotes = new Map(), orders = new Map()
  await context.addInitScript(() => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('user_token', 'synthetic-local-test-auth')
    localStorage.setItem('user_profile', JSON.stringify({ id: 1, nickname: '本地测试' }))
  })
  page.on('pageerror', e => errors.push(e.message))
  await context.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== new URL(base).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    urls.push(url.toString())
    const p = url.pathname.replace('/api/v1', '')
    let data = []
    if (p === '/public/config') data = { brand: { site_name: '单位圆商店' }, currency: 'CNY', storefront_template: 'classic', seo: {}, nav: {}, payment_channels: [] }
    else if (p === '/public/products/chatgpt-plus') data = product
    else if (p === '/public/products') data = [product]
    else if (p === '/public/direct-options') data = { available: true, fields: [{ key: 'session', label: 'Account', type: 'credential' }] }
    else if (p === '/me/team') data = {owned_team:null,members:[],memberships:[],invitations:[],audit:[],requires_reauthentication:true}
    else if (p === '/me' || p === '/auth/me') data = { id: 1, nickname: '本地测试' }
    else if (p === '/direct-quotes') {
      const body = route.request().postDataJSON()
      assert.deepEqual(Object.keys(body).sort(), ['consent', 'inputs', 'sku_code'])
      assert.deepEqual(Object.keys(body.inputs), ['session'])
      quoteBodies.push(body)
      const ticket = 'test-ticket-' + ++quoteCount
      quotes.set(ticket, { status, amount: '120.00', currency: 'CNY', expires_at: new Date(Date.now() + expires * 1000).toISOString(), account_mask: 'b***@example.test', eligibility_summary: 'Synthetic supplier result', decline_code: 'quote_blocked_region' })
      data = { ticket, expires_at: new Date(Date.now() + 900000).toISOString() }
      if (delayNext) { delayNext = false; await new Promise(resolve => { releaseDelayed = resolve }) }
    } else if (/^\/direct-quotes\/[^/]+\/order$/.test(p)) {
      const number = 'MQ' + (++orderCount).toString().padStart(32, '0')
      data = { id: orderCount, order_no: number, status: 'pending_payment', total_amount: '120.00', currency: 'CNY', items: [], children: [], expires_at: new Date(Date.now() + 600000).toISOString() }
      orders.set(number, data)
    } else if (p.startsWith('/direct-quotes/')) data = quotes.get(p.split('/').at(-1))
    else if (p.startsWith('/orders/')) data = orders.get(p.split('/').at(-1))
    else if (p === '/wallet') data = { balance: '0.00' }
    else if (p === '/payments/latest') data = null
    else if (p === '/payments') throw new Error('No payment submission is permitted in this test')
    await route.fulfill({ json: { status_code: 0, msg: 'ok', data } })
  })
  const input = () => page.getByRole('textbox', { name: '账号交付信息', exact: true })
  const confirm = () => page.getByRole('button', { name: '确认报价并付款', exact: true })
  const account = () => page.locator('.mise-target-account')
  const open = async () => { await page.goto(checkout); await input().waitFor() }
  const submit = async value => {
    await input().fill(value)
    await page.locator('.mise-consent input').check()
    await page.getByRole('button', { name: '获取报价', exact: true }).click()
  }
  const absent = async () => { await page.waitForFunction(() => !document.querySelector('.mise-target-account')) }
  try {
    await open(); await submit(session('first@example.test')); await confirm().waitFor()
    assert.match(await account().innerText(), /first@example\.test/)
    assert.match(await account().innerText(), /从本次提交/)
    assert.equal(await input().inputValue(), '')
    assert.match(await page.locator('.mise-review').innerText(), /b\*\*\*@example\.test/)
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }))
    await page.screenshot({ path: path.join(output, 'target-account-desktop.png'), fullPage: true })
    await page.getByRole('button', { name: '更换账号', exact: true }).click(); await absent()
    assert.equal(await input().inputValue(), '')
    await submit(session('second@example.test')); await confirm().waitFor()
    assert.match(await account().innerText(), /second@example\.test/)
    assert.doesNotMatch(await page.locator('.mise-checkout').innerText(), /first@example\.test/)
    await page.setViewportSize({ width: 390, height: 844 })
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1), false)
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }))
    await page.screenshot({ path: path.join(output, 'target-account-mobile.png'), fullPage: true })
    checks.push('Two submitted accounts are isolated; provider mask remains separate; desktop/mobile summary fits')
    await confirm().click(); await page.waitForURL('**/checkout/direct/**order_no=*')
    assert.match(await account().innerText(), /second@example\.test/)
    assert.equal(await input().inputValue(), '')
    const counts = [quoteCount, orderCount]
    await page.reload(); await input().waitFor(); await absent()
    assert.deepEqual([quoteCount, orderCount], counts)
    checks.push('Order view retains only in-memory account; refresh clears it without creating another quote/order')
    for (const value of ['not JSON', '{"user":{}}', '{"user":{"email":"<script>@example.test"}}']) {
      await open(); await submit(value); await confirm().waitFor(); await absent()
    }
    checks.push('Malformed JSON, absent email and unsafe address never create a target-account label')
    status = 'declined'; await open(); await submit(session('declined@example.test'))
    await page.getByText('账号核查未通过', { exact: true }).waitFor(); await absent()
    status = 'expired'; await open(); await submit(session('expired@example.test'))
    await page.getByRole('button', { name: '重新获取报价', exact: true }).waitFor(); await absent()
    status = 'quoted'; expires = 46; await open(); await submit(session('timeout@example.test')); await confirm().waitFor(); await absent()
    expires = 300; checks.push('Declined and expired quote states clear the account, including the existing 45-second confirmation cutoff')
    delayNext = true; await open(); await submit(session('late@example.test'))
    await page.locator('.mise-back').click(); await page.locator('.mise-buy-panel .mise-primary').click()
    await input().waitFor(); await submit(session('current@example.test')); await confirm().waitFor()
    releaseDelayed(); await page.waitForTimeout(250)
    assert.match(await account().innerText(), /current@example\.test/)
    assert.doesNotMatch(await account().innerText(), /late@example\.test/)
    await page.locator('.mise-back').click(); await page.locator('.mise-buy-panel .mise-primary').click(); await input().waitFor(); await absent()
    checks.push('Back/return clears account; an older delayed request cannot overwrite a newer account')
    const stored = await page.evaluate(() => JSON.stringify({ local: { ...localStorage }, session: { ...sessionStorage } }))
    assert.doesNotMatch(stored, /@example\.test|synthetic-nonsecret-test-input/)
    assert.ok(urls.every(url => !/@|%40|synthetic-nonsecret-test-input/.test(url)))
    assert.equal(errors.length, 0)
    checks.push('No submitted email/session in URL or browser storage; no extra API fields and zero payment requests')
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: true, checks, quote_requests: quoteBodies.length, orders: orderCount, payments: 0, errors }, null, 2))
    console.log(JSON.stringify({ passed: true, checks: checks.length, output }))
  } catch (error) {
    await page.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: false, checks, errors, failure: String(error) }, null, 2))
    throw error
  } finally { await browser.close() }
})().catch(error => { console.error(error); process.exitCode = 1 })
