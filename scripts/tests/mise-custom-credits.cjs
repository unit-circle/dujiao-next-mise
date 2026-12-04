// Synthetic API contract regression only; custom quote fixture is not a pricing rule.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const base = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const output = process.env.MISE_QA_OUTPUT
if (!output || !['127.0.0.1', 'localhost'].includes(new URL(base).hostname)) throw new Error('Local preview/output required')
fs.mkdirSync(output, { recursive: true })
const prices = new Map([[250, '80.00'], [500, '150.00'], [1000, '300.00'], [2000, '580.00'], [2500, '710.00']])
const product = { id: 22, slug: 'codex-credits', title: { 'zh-CN': 'Codex 额度' }, description: {}, content: {}, images: [], price_amount: '80.00', is_active: true, fulfillment_type: 'upstream', purchase_type: 'member', skus: [...prices].map(([count, price], i) => ({ id: 40 + i, sku_code: `codex-credits-${count}-code`, price_amount: price, is_active: true, stock_status: 'unlimited', spec_values: { 'zh-CN': count + ' 额度' } })) }
const customSku = 'codex-credits-custom-direct'
const session = JSON.stringify({ user: { email: 'synthetic-buyer@example.test' }, accessToken: 'synthetic-nonsecret-input' })
;(async () => {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  const context = await browser.newContext({ viewport: { width: 1440, height: 1080 }, locale: 'zh-CN' })
  const page = await context.newPage(), checks = [], errors = [], submissions = [], options = []
  const quotes = new Map(), orders = new Map()
  let createdOrders = 0
  await context.addInitScript(() => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('user_token', 'synthetic-local-test-auth')
    localStorage.setItem('user_profile', JSON.stringify({ id: 1, nickname: '本地测试' }))
  })
  page.on('pageerror', error => errors.push(error.message))
  await context.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== new URL(base).origin) return route.abort()
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const p = url.pathname.replace('/api/v1', '')
    let data = []
    if (p === '/public/config') data = { brand: { site_name: '单位圆商店' }, currency: 'CNY', storefront_template: 'classic', seo: {}, nav: {}, payment_channels: [] }
    else if (p === '/public/products/codex-credits') data = product
    else if (p === '/public/products') data = [product]
    else if (p === '/me/team') data = {owned_team:null,members:[],memberships:[],invitations:[],audit:[],requires_reauthentication:true}
    else if (p === '/me' || p === '/auth/me') data = { id: 1, nickname: '本地测试' }
    else if (p === '/public/direct-options') {
      const sku = url.searchParams.get('sku_code'); options.push(sku)
      data = { available: true, sku, fields: [{ key: 'session', label: 'Account', type: 'credential' }, ...(sku === customSku ? [{ key: 'codex_credits_quantity', label: 'Credits', type: 'integer_step', min: 250, max: 250000, step: 250 }] : [])] }
    } else if (p === '/direct-quotes') {
      const body = route.request().postDataJSON()
      assert.equal(body.sku_code, customSku)
      assert.equal(typeof body.inputs.codex_credits_quantity, 'string')
      assert.equal(body.inputs.session, session)
      assert.deepEqual(Object.keys(body).sort(), ['consent', 'inputs', 'sku_code'])
      const count = Number(body.inputs.codex_credits_quantity)
      assert.ok(count >= 250 && count <= 250000 && count % 250 === 0)
      submissions.push(count)
      const ticket = 'test-custom-' + submissions.length
      const sku = prices.has(count) ? `codex-credits-${count}-direct` : customSku
      const expiry = new Date(Date.now() + 300000).toISOString()
      quotes.set(ticket, { status: 'quoted', sku, codex_credits_quantity: count, amount: prices.get(count) || '128.50', currency: 'CNY', expires_at: expiry })
      data = { ticket, status: 'pending', sku, codex_credits_quantity: count, expires_at: expiry }
    } else if (/^\/direct-quotes\/[^/]+\/order$/.test(p)) {
      assert.deepEqual(route.request().postDataJSON(), {})
      const q = quotes.get(p.split('/')[2]), number = 'MQ' + (++createdOrders).toString().padStart(32, '0')
      data = { id: createdOrders, order_no: number, status: 'pending_payment', total_amount: q.amount, currency: 'CNY', items: [], children: [], expires_at: new Date(Date.now() + 600000).toISOString() }
      orders.set(number, data)
    } else if (p.startsWith('/direct-quotes/')) data = quotes.get(p.split('/').at(-1))
    else if (p.startsWith('/orders/')) data = orders.get(p.split('/').at(-1))
    else if (p === '/wallet') data = { balance: '0.00' }
    else if (p === '/payments/latest') data = null
    else if (p === '/payments') throw new Error('Real or mock payment submission is forbidden')
    await route.fulfill({ json: { status_code: 0, msg: 'ok', data } })
  })
  const credits = () => page.getByRole('spinbutton', { name: '额度数量', exact: true })
  const account = () => page.getByRole('textbox', { name: '账号交付信息', exact: true })
  const quoteButton = () => page.getByRole('button', { name: '获取报价', exact: true })
  const confirm = () => page.getByRole('button', { name: '确认报价并付款', exact: true })
  const amount = () => page.locator('.mise-summary-price strong')
  try {
    await page.goto(base + '/products/codex-credits')
    await page.getByRole('button', { name: '自定义额度', exact: true }).click()
    await page.waitForURL('**sku=codex-credits-custom-direct')
    await page.reload(); await page.locator('.mise-detail').waitFor()
    assert.equal(await page.getByRole('button', { name: '自定义额度', exact: true }).getAttribute('aria-pressed'), 'true')
    assert.equal(await page.getByRole('button', { name: '兑换码', exact: true }).isDisabled(), true)
    assert.match(await page.locator('.mise-buy-panel .mise-price').innerText(), /按账号获取报价/)
    await page.locator('.mise-buy-panel .mise-primary').click()
    await credits().waitFor()
    assert.equal(await credits().getAttribute('min'), '250')
    assert.equal(await credits().getAttribute('max'), '250000')
    assert.equal(await credits().getAttribute('step'), '250')
    assert.equal(new URL(page.url()).searchParams.get('sku'), customSku)
    checks.push('Custom option survives URL reload, supports direct delivery only and uses the exact custom options endpoint')
    for (const [count, price] of prices) {
      await credits().fill(String(count))
      assert.match(await amount().innerText(), new RegExp(price.replace('.', '\\.')))
      await account().fill(session); await page.locator('.mise-consent input').check(); await quoteButton().click(); await confirm().waitFor()
      assert.match(await amount().innerText(), new RegExp(price.replace('.', '\\.')))
      assert.match(await page.locator('.mise-summary-product').innerText(), new RegExp(count + ' 额度'))
      assert.equal(await credits().inputValue(), '')
      assert.equal(await account().inputValue(), '')
      await page.getByRole('button', { name: '更换账号', exact: true }).click()
    }
    assert.deepEqual(submissions, [...prices.keys()])
    checks.push('All five fixed credit amounts display current SKU prices before and after canonical server quoting')
    await account().fill(session); await page.locator('.mise-consent input').check()
    for (const bad of ['249', '251', '250001', '250.5']) {
      const before = submissions.length
      await credits().fill(bad); await quoteButton().click()
      assert.equal(submissions.length, before)
    }
    checks.push('Out-of-range and non-step quantities cannot create a quote')
    await credits().fill('750')
    assert.match(await amount().innerText(), /按账号获取报价/)
    await quoteButton().click(); await confirm().waitFor()
    assert.match(await amount().innerText(), /128\.50/)
    assert.match(await page.locator('.mise-summary-product').innerText(), /750 额度/)
    await page.setViewportSize({ width: 390, height: 844 })
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth + 1), false)
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }))
    await page.screenshot({ path: path.join(output, 'custom-credits-mobile.png'), fullPage: true })
    checks.push('Non-fixed credits show no invented price; the completed quote supplies the exact display amount')
    await confirm().click(); await page.waitForURL('**order_no=*')
    assert.match(await page.locator('.mise-summary-product').innerText(), /750 额度/)
    const prior = [submissions.length, createdOrders]
    await page.reload(); await credits().waitFor()
    assert.deepEqual([submissions.length, createdOrders], prior)
    assert.equal(await account().inputValue(), '')
    assert.equal(await credits().inputValue(), '')
    assert.ok(options.includes(customSku)); assert.equal(errors.length, 0)
    checks.push('Confirming creates one order; same-page payment/reload reuses it with no inputs persisted and no payment call')
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: true, checks, quote_quantities: submissions, orders: createdOrders, payments: 0, errors }, null, 2))
    console.log(JSON.stringify({ passed: true, checks: checks.length, output }))
  } catch (error) {
    await page.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: false, checks, errors, failure: String(error) }, null, 2))
    throw error
  } finally { await browser.close() }
})().catch(error => { console.error(error); process.exitCode = 1 })
