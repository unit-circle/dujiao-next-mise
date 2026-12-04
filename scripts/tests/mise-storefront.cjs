// Browser regression checks with local synthetic APIs only. No real supplier or payment call.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const base = process.env.MISE_PREVIEW || 'http://127.0.0.1:15173'
const output = process.env.MISE_QA_OUTPUT
if (!output || !['127.0.0.1', 'localhost'].includes(new URL(base).hostname)) throw new Error('Local preview and output directory required')
fs.mkdirSync(output, { recursive: true })
const coverPath = '/__browser-qa/product-cover.svg'
const product = {
  id: 18, slug: 'chatgpt-plus', title: { 'zh-CN': 'ChatGPT Plus' },
  description: { 'zh-CN': '仅限当前为 Free 免费账户的账号。请确认账号状态后购买。' },
  content: { 'zh-CN': '<h3>购买前必读：账号当前必须是免费账户</h3><p>请确认规格和交付方式，再完成购买。</p>' },
  category: { name: { 'zh-CN': 'ChatGPT 订阅' } }, is_active: true,
  price_amount: '120.00', fulfillment_type: 'upstream', purchase_type: 'member',
  min_purchase_quantity: 1, max_purchase_quantity: 10, images: [new URL(coverPath, base).href],
  skus: ['ph', 'eg', 'us'].map((region, i) => ({ id: 37 + i, product_id: 18, sku_code: `chatgpt-plus-${region}-code`, spec_values: { 'zh-CN': ['菲律宾', '埃及', '美国'][i] }, price_amount: ['120.00', '126.00', '150.00'][i], is_active: true, stock_status: 'unlimited', upstream_stock: -1 })),
}
const upgrade = { ...product, id: 90, slug: 'chatgpt-plan-upgrade', title: { 'zh-CN': 'ChatGPT 升级' }, price_amount: '0.01', skus: [{ id: 90, sku_code: 'DEFAULT', is_active: true, price_amount: '0.01' }] }
const guidePath = '/__browser-qa/account-guide'
const guideUrl = new URL(guidePath, base).href
const fields = [{
  key: 'session',
  label: 'Account information',
  description: `读取本地测试说明：${guideUrl}。 <em data-qa-unsafe>纯文本</em> javascript:alert(1)`,
  type: 'credential',
  maxLength: 10000,
}, { key: 'billing_name', label: 'Billing name', type: 'text', optional: true }]
const paymentChannel = {
  id: 77,
  name: '本地测试二维码',
  provider_type: 'epay',
  channel_type: 'alipay',
  interaction_mode: 'qr',
  fee_rate: '0',
  fixed_fee: '2.00',
  fee_policy: 'customer_surcharge',
}
const orderNo = serial => 'MQ' + serial.toString(16).padStart(32, '0')
const pendingOrder = number => ({
  id: parseInt(number.slice(-4), 16),
  order_no: number,
  status: 'pending_payment',
  total_amount: '120.00',
  currency: 'CNY',
  items: [],
  children: [],
  allowed_payment_channel_ids: [paymentChannel.id],
  created_at: new Date().toISOString(),
  expires_at: new Date(Date.now() + 240000).toISOString(),
})
;(async () => {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  const context = await browser.newContext({ viewport: { width: 1440, height: 1080 }, locale: 'zh-CN' })
  const page = await context.newPage()
  const errors = [], requests = [], tierRequests = []
  const orders = new Map()
  const payments = new Map()
  const paymentAttempts = []
  const latestPaymentReads = []
  const channelRequests = []
  const guideReferrers = []
  let walletBalance = '180.00'
  let paymentShouldFail = false
  let quoteStatus = 'pending'
  let sessionRevocations = 0
  const eligibleAccount = 'a***@example.test'
  const eligibility = 'Synthetic eligibility: valid for the selected offer.'
  let created = 0, ordered = 0, updated = 0, expiry = 300, optionsFail = false, expectedTier = ''
  let releaseOptions
  const firstOptionsGate = new Promise(resolve => { releaseOptions = resolve })
  let releaseDelayedOrder
  const delayedOrderGate = new Promise(resolve => { releaseDelayedOrder = resolve })
  const delayedOrder = orderNo(699)
  let gateOptions = true
  const directOrderNo = 'MQ' + 'a'.repeat(32)
  page.on('pageerror', e => errors.push(e.message))
  page.on('requestfailed', req => { if (!req.url().includes('/api/')) console.error(JSON.stringify({assetRequestFailed:req.url(),reason:req.failure()?.errorText})) })
  await context.addInitScript(() => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('user_token', 'synthetic-local-auth')
    localStorage.setItem('user_profile', JSON.stringify({ id: 1, nickname: '测试用户' }))
    window.__oldProductSeen = false
    new MutationObserver(() => {
      if (document.querySelector('.product-detail-page')) window.__oldProductSeen = true
    }).observe(document, { childList: true, subtree: true })
  })
  await context.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== new URL(base).origin) return route.abort()
    if (url.pathname === guidePath) {
      guideReferrers.push(route.request().headers().referer || '')
      return route.fulfill({ contentType: 'text/html; charset=utf-8', body: '<h1>Local account guide</h1>' })
    }
    if (url.pathname === coverPath) {
      return route.fulfill({
        contentType: 'image/svg+xml',
        body: '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 160 90"><rect width="160" height="90" fill="#1c6e70"/><circle cx="80" cy="45" r="28" fill="#d8fff8"/><path d="M68 45h24M80 33v24" stroke="#1c6e70" stroke-width="4" stroke-linecap="round"/></svg>',
      })
    }
    if (!url.pathname.startsWith('/api/')) return route.continue()
    const p = url.pathname.replace('/api/v1', '')
    requests.push(p)
    let data = []
    if (p === '/public/config') data = { brand: { site_name: '单位圆商店' }, currency: 'CNY', storefront_template: 'classic', server_time: Date.now(), seo: {}, nav: {} }
    else if (p === '/public/products/chatgpt-plus') data = product
    else if (p === '/public/products/chatgpt-plan-upgrade') data = upgrade
    else if (p === '/public/products') data = [product, upgrade]
    else if (p === '/public/direct-options') {
      if (gateOptions) await firstOptionsGate
      if (url.searchParams.get('upgrade_tier')) tierRequests.push(url.searchParams.get('upgrade_tier'))
      data = { available: !optionsFail, sku: url.searchParams.get('sku_code')?.replace(/-code$/, '-direct'), fields }
    }
    else if (p === `/direct-orders/${directOrderNo}`) data = { available: true, status: 'WAITING', needsInput: { fieldKey: 'session', label: '交付信息' } }
    else if (p === `/direct-orders/${directOrderNo}/input`) {
      const body = route.request().postDataJSON()
      assert.equal(body.fieldKey, 'session'); assert.equal(body.value, 'synthetic-replacement'); assert.equal(body.consent, true)
      updated++; data = { available: true, status: 'WAITING' }
    }
    else if (p === '/direct-quotes') {
      const body = route.request().postDataJSON()
      if (expectedTier) assert.equal(body.upgrade_tier, expectedTier)
      else assert.equal(body.sku_code, 'chatgpt-plus-ph-code')
      assert.equal(body.inputs.session, 'synthetic-delivery-input')
      assert.equal(body.consent, true)
      created++; data = { ticket: 'synthetic-ticket', expires_at: new Date(Date.now() + 900000).toISOString() }
    }
    else if (p === '/direct-quotes/synthetic-ticket') {
      data = { status: quoteStatus }
      if (quoteStatus === 'quoted') Object.assign(data, {
        amount: '120.00',
        currency: 'CNY',
        expires_at: new Date(Date.now() + expiry * 1000).toISOString(),
        account_mask: eligibleAccount,
        eligibility_summary: eligibility,
      })
      if (quoteStatus === 'declined') data.decline_code = 'quote_blocked_region'
    }
    else if (p === '/direct-quotes/synthetic-ticket/order') {
      const number = orderNo(++ordered)
      const order = pendingOrder(number)
      orders.set(number, order)
      data = { order_no: number, id: order.id, amount: order.total_amount, currency: order.currency }
    }
    else if (p === '/wallet') data = { balance: walletBalance }
    else if (p === '/order/payment-channels') {
      const request = route.request()
      assert.equal(request.method(), 'POST')
      const params = request.postDataJSON()
      assert.ok(orders.has(params.order_no))
      assert.ok(['120.00', '100.00'].includes(params.amount))
      channelRequests.push(params)
      data = [paymentChannel]
    }
    else if (p === '/payments/latest') {
      const number = url.searchParams.get('order_no')
      assert.ok(orders.has(number))
      latestPaymentReads.push(number)
      data = payments.get(number) || null
    }
    else if (p === '/payments') {
      const request = route.request()
      assert.equal(request.method(), 'POST')
      const params = request.postDataJSON()
      const order = orders.get(params.order_no)
      assert.ok(order)
      assert.equal(order.status, 'pending_payment')
      paymentAttempts.push(params)
      if (paymentShouldFail) {
        paymentShouldFail = false
        return route.fulfill({
          status: 400,
          json: { status_code: 400, msg: '本地模拟支付失败', data: null },
        })
      }
      if (params.use_balance && !params.channel_id) {
        assert.equal(walletBalance, '180.00')
        order.status = 'paid'
        order.wallet_paid_amount = '120.00'
        order.online_pay_amount = '0.00'
        data = {
          order_paid: true,
          order_no: order.order_no,
          wallet_paid_amount: '120.00',
          online_pay_amount: '0.00',
          currency: order.currency,
        }
      } else {
        assert.equal(params.channel_id, paymentChannel.id)
        assert.equal(params.use_balance, true)
        assert.equal(walletBalance, '20.00')
        data = {
          order_paid: false,
          order_no: order.order_no,
          payment_id: 501,
          channel_id: paymentChannel.id,
          provider_type: paymentChannel.provider_type,
          channel_type: paymentChannel.channel_type,
          interaction_mode: paymentChannel.interaction_mode,
          status: 'pending',
          amount: '102.00',
          payable_amount: '102.00',
          currency: order.currency,
          online_pay_amount: '100.00',
          wallet_paid_amount: '20.00',
          fee_amount: '2.00',
          fee_policy: paymentChannel.fee_policy,
          qr_code: 'synthetic-local-qr-payload',
          expires_at: order.expires_at,
        }
        payments.set(params.order_no, data)
      }
    }
    else if (p.startsWith('/orders/')) {
      const number = p.slice('/orders/'.length)
      if (number === delayedOrder) await delayedOrderGate
      data = number === directOrderNo ? pendingOrder(number) : orders.get(number) || null
      if (!data) return route.fulfill({ status: 404, json: { status_code: 404, msg: 'Synthetic order not found', data: null } })
    }
    else if (p === '/me/team') data = {owned_team:null,members:[],memberships:[],invitations:[],audit:[],requires_reauthentication:true}
    else if (p === '/auth/me' || p === '/me') data = { id: 1, nickname: '测试用户', email: 'buyer@example.test' }
    else if (p === '/me/sessions') data = {items:[{id:'current',current:true,device_label:'本机 Chrome',auth_method:'password',created_at:new Date().toISOString(),last_seen_at:new Date().toISOString(),expires_at:new Date(Date.now()+900000).toISOString()},...(sessionRevocations?[]:[{id:'other',current:false,device_label:'另一台设备',auth_method:'password',created_at:new Date().toISOString(),last_seen_at:new Date().toISOString(),expires_at:new Date(Date.now()+900000).toISOString()}])]}
    else if (p === '/me/sessions/other') {
      assert.equal(route.request().method(), 'DELETE')
      assert.equal(route.request().headers().authorization, 'Bearer synthetic-local-auth')
      sessionRevocations++
      data = {revoked:true,current:false}
    }
    await route.fulfill({ json: { status_code: 0, msg: 'ok', data } })
  })
  const input = () => page.getByRole('textbox', { name: '账号交付信息', exact: true })
  const confirmation = () => page.getByRole('button', { name: '确认报价并付款', exact: true })
  const submitPayment = () => page.getByRole('button', { name: '确认支付', exact: true })
  const qrImage = () => page.locator('.mise-payment-panel img[src^="data:image/"]').first()
  const paidPanel = () => page.locator('.mise-payment-complete')
  const readOrderFromCheckout = () => new URL(page.url()).searchParams.get('order_no')
  const waitForCheckoutOrder = number => page.waitForURL(url =>
    url.pathname === '/checkout/direct/chatgpt-plus'
    && url.searchParams.get('sku') === 'chatgpt-plus-ph-direct'
    && url.searchParams.get('order_no') === number
  )
  const samePage = async () => {
    assert.equal(new URL(page.url()).pathname, '/checkout/direct/chatgpt-plus')
    assert.equal(context.pages().length, 1)
  }
  const priceMatches = value => page.waitForFunction(v => document.querySelector('.mise-detail .mise-price')?.textContent?.includes(v), value)
  const openDirect = async () => {
    await page.goto(base + '/products/chatgpt-plus?sku=chatgpt-plus-ph-direct')
    await page.locator('.mise-buy-panel .mise-primary').click()
    await page.waitForURL('**/checkout/direct/chatgpt-plus?sku=chatgpt-plus-ph-direct')
    await input().waitFor()
  }
  const captureCheckout = async name => {
    await page.evaluate(() => window.scrollTo({ top: 0, behavior: 'instant' }))
    await page.waitForFunction(() => window.scrollY === 0)
    await page.screenshot({ path: path.join(output, name), fullPage: true, animations: 'disabled' })
  }
  const submitTestQuote = async () => {
    await input().fill('synthetic-delivery-input')
    await page.locator('.mise-consent input').check()
    await page.getByRole('button', { name: '获取报价', exact: true }).click()
  }
  const requestTestQuote = async () => {
    await submitTestQuote()
    await confirmation().waitFor()
  }
  try {
    await page.goto(base + '/products/chatgpt-plus')
    await page.locator('.mise-detail').waitFor()
    assert.equal(await page.evaluate(() => window.__oldProductSeen), false)
    assert.match(await page.locator('body').innerText(), /单位圆商店/)
    assert.match(await page.locator('.mise-price').innerText(), /120\.00/)
    assert.equal(await page.locator('.mise-quantity').count(), 1)
    await page.getByRole('button', { name: '直接交付', exact: true }).click()
    await page.waitForURL('**?sku=chatgpt-plus-ph-direct')
    await page.getByText('正在加载交付选项…', { exact: true }).waitFor()
    assert.equal(await page.locator('.product-detail-page').count(), 0)
    gateOptions = false; releaseOptions()
    await page.locator('.mise-buy-panel .mise-primary:not(:disabled)').waitFor()
    await page.getByRole('button', { name: '埃及', exact: true }).click()
    await page.waitForURL('**?sku=chatgpt-plus-eg-direct')
    await priceMatches('126.00')
    await page.goBack(); await page.waitForURL('**?sku=chatgpt-plus-ph-direct'); await priceMatches('120.00')
    await page.goBack(); await page.waitForURL(base + '/products/chatgpt-plus')
    await page.locator('.mise-quantity').waitFor()
    await page.screenshot({ path: path.join(output, 'desktop-code.png'), fullPage: true })
    await page.goForward(); await page.waitForURL('**?sku=chatgpt-plus-ph-direct')
    await page.reload(); await page.locator('.mise-detail').waitFor()
    assert.equal(await page.getByRole('button', { name: '直接交付', exact: true }).getAttribute('aria-pressed'), 'true')
    assert.equal(await page.locator('.mise-quantity').count(), 0)
    assert.equal(await page.locator('.mise-buy-panel button').count(), 1)
    assert.equal(await page.evaluate(() => window.__oldProductSeen), false)
    await page.screenshot({ path: path.join(output, 'desktop-direct.png'), fullPage: true })
    await page.locator('.mise-buy-panel .mise-primary').click()
    await page.waitForURL('**/checkout/direct/chatgpt-plus?sku=chatgpt-plus-ph-direct')
    await input().waitFor()
    assert.equal(await page.locator('dialog').count(), 0)
    const guide = page.locator(`a[href="${guideUrl}"]`)
    assert.equal(await guide.count(), 1)
    assert.equal(await guide.getAttribute('target'), '_blank')
    assert.deepEqual((await guide.getAttribute('rel')).trim().split(/\s+/).sort(), ['noopener', 'noreferrer'])
    assert.equal(await page.locator('[data-qa-unsafe], a[href^="javascript:"]').count(), 0)
    const [guidePage] = await Promise.all([context.waitForEvent('page'), guide.click()])
    await guidePage.waitForURL(guideUrl)
    await guidePage.getByRole('heading', { name: 'Local account guide', exact: true }).waitFor()
    assert.equal(await guidePage.evaluate(() => window.opener), null)
    assert.deepEqual(guideReferrers, [''])
    await guidePage.close()
    await samePage()
    await page.screenshot({ path: path.join(output, 'direct-form.png'), fullPage: true })
    await submitTestQuote()
    await page.getByText(/正在核验并获取报价/).waitFor()
    assert.equal(await confirmation().count(), 0)
    assert.equal(ordered, 0)
    quoteStatus = 'quoted'
    await confirmation().waitFor()
    assert.equal(await page.getByRole('status').filter({ hasText: '账号已通过核查' }).count(), 1)
    await page.getByText(eligibleAccount, { exact: true }).waitFor()
    await page.getByText(eligibility, { exact: true }).waitFor()
    assert.equal(created, 1)
    const stored = await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }))
    assert.ok(!stored.includes('synthetic-delivery-input'))
    assert.ok(!page.url().includes('synthetic-delivery-input'))
    await confirmation().click()
    const walletOrder = orderNo(1)
    await waitForCheckoutOrder(walletOrder)
    await submitPayment().waitFor()
    assert.equal(await input().isDisabled(), true)
    assert.equal(await input().inputValue(), '')
    assert.equal(readOrderFromCheckout(), walletOrder)
    await page.reload()
    await submitPayment().waitFor()
    assert.equal(created, 1)
    assert.equal(ordered, 1)
    assert.equal(paymentAttempts.length, 0)
    const thumbnail = page.locator('.mise-summary-image')
    await page.waitForFunction(() => {
      const image = document.querySelector('.mise-summary-image')
      return image?.complete && image.naturalWidth > 0
    })
    const [imageBox, titleBox] = await Promise.all([
      thumbnail.boundingBox(),
      page.locator('.mise-summary h3').boundingBox(),
    ])
    assert.equal(Math.round(imageBox.width), 72)
    assert.equal(Math.round(imageBox.height), 72)
    assert.ok(titleBox.x >= imageBox.x + imageBox.width && titleBox.y < imageBox.y + imageBox.height)
    await page.getByRole('button', { name: /本地测试二维码/ }).waitFor()
    await captureCheckout('direct-payment-desktop.png')
    await page.getByRole('checkbox', { name: '优先使用余额支付', exact: true }).check()
    paymentShouldFail = true
    await submitPayment().click()
    await page.getByText('本地模拟支付失败', { exact: true }).first().waitFor()
    assert.deepEqual(paymentAttempts.map(attempt => attempt.order_no), [walletOrder])
    assert.equal(ordered, 1)
    await samePage()
    await submitPayment().click()
    await paidPanel().getByRole('heading', { name: '付款成功', exact: true }).waitFor()
    assert.deepEqual(paymentAttempts.map(attempt => attempt.order_no), [walletOrder, walletOrder])
    assert.ok(paymentAttempts.every(attempt => attempt.use_balance))
    assert.equal(ordered, 1)
    await samePage()
    await captureCheckout('direct-wallet-complete.png')

    walletBalance = '20.00'
    await openDirect()
    await requestTestQuote()
    await confirmation().click()
    const qrOrder = orderNo(2)
    await waitForCheckoutOrder(qrOrder)
    await page.getByRole('checkbox', { name: '优先使用余额支付', exact: true }).check()
    await page.getByRole('button', { name: /本地测试二维码/ }).click()
    await submitPayment().click()
    await qrImage().waitFor()
    assert.ok(channelRequests.some(request => request.order_no === qrOrder && request.amount === '100.00'))
    const summary = await page.locator('.mise-summary').innerText()
    assert.match(summary, /20\.00/)
    assert.match(summary, /102\.00/)
    assert.match(summary, /手续费[\s\S]*?2\.00/)
    assert.equal(ordered, 2)
    assert.deepEqual(paymentAttempts.map(attempt => attempt.order_no), [walletOrder, walletOrder, qrOrder])
    await samePage()
    await captureCheckout('direct-qr.png')
    const qrReadsBeforeReload = latestPaymentReads.filter(number => number === qrOrder).length
    await page.reload()
    await qrImage().waitFor()
    assert.equal(latestPaymentReads.filter(number => number === qrOrder).length, qrReadsBeforeReload + 1)
    assert.equal(ordered, 2)
    assert.equal(paymentAttempts.length, 3)
    assert.equal(await input().isDisabled(), true)
    assert.equal(await input().inputValue(), '')
    await page.setViewportSize({ width: 390, height: 844 })
    await captureCheckout('direct-payment-mobile.png')
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
    await page.setViewportSize({ width: 1440, height: 1080 })
    orders.get(qrOrder).status = 'paid'
    await page.getByRole('button', { name: '刷新订单状态', exact: true }).click()
    await paidPanel().getByRole('heading', { name: '付款成功', exact: true }).waitFor()
    assert.equal(readOrderFromCheckout(), qrOrder)
    assert.equal(await submitPayment().count(), 0)
    await samePage()

    quoteStatus = 'declined'
    await openDirect()
    await submitTestQuote()
    await page.getByText('账号核查未通过', { exact: true }).waitFor()
    await page.getByText('所选商品不适用于此账号所在地区。', { exact: true }).waitFor()
    assert.equal(await confirmation().count(), 0)
    assert.equal(ordered, 2)

    quoteStatus = 'expired'
    await page.getByRole('button', { name: '重新获取报价', exact: true }).click()
    await submitTestQuote()
    await page.getByText('报价即将或已经过期，请重新获取。', { exact: true }).waitFor()
    assert.equal(await confirmation().count(), 0)
    assert.equal(ordered, 2)

    quoteStatus = 'quoted'
    await openDirect()
    await input().fill('synthetic-delivery-input')
    await page.locator('.mise-consent input').check()
    expiry = 30
    await page.getByRole('button', { name: '获取报价', exact: true }).click()
    await page.getByRole('button', { name: '确认报价并付款', exact: true }).waitFor()
    assert.equal(await page.getByRole('button', { name: '确认报价并付款', exact: true }).isDisabled(), true)
    await page.getByRole('link', { name: '返回商品', exact: true }).click()
    await page.locator('.mise-buy-panel .mise-primary').click()
    await input().waitFor()
    assert.equal(await input().inputValue(), '')
    assert.equal(await page.locator('.mise-consent input').isChecked(), false)
    await input().fill('cancelled-input')
    await page.goBack()
    await page.goForward()
    await input().waitFor()
    assert.equal(await input().inputValue(), '')
    await page.setViewportSize({ width: 390, height: 844 })
    await page.screenshot({ path: path.join(output, 'mobile-checkout.png'), fullPage: true })
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
    await page.getByRole('link', { name: '返回商品', exact: true }).click()
    await page.locator('.mise-detail').waitFor()
    await page.screenshot({ path: path.join(output, 'mobile-direct.png'), fullPage: true })
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))

    optionsFail = true
    await page.reload(); await page.locator('.mise-detail').waitFor()
    await page.getByText('当前规格暂不支持直接交付，请稍后重试。', { exact: true }).waitFor()
    assert.equal(await page.evaluate(() => window.__oldProductSeen), false)
    assert.equal(await page.locator('.product-detail-page').count(), 0)
    optionsFail = false

    await page.setViewportSize({ width: 1440, height: 1080 })
    await page.goto(base + '/products/chatgpt-plan-upgrade')
    await page.locator('.mise-detail').waitFor()
    assert.equal(await page.getByRole('button', { name: '升级至 Plus', exact: true }).getAttribute('aria-pressed'), 'true')
    assert.match(await page.locator('.mise-price').innerText(), /按账号获取报价/)
    for (const tier of ['100', '200', '500', 'plus']) {
      const label = tier === 'plus' ? '升级至 Plus' : `升级至 Pro ${tier}`
      const sku = tier === 'plus' ? 'chatgpt-upgrade-plus-direct' : `chatgpt-upgrade-pro-${tier}-direct`
      await page.getByRole('button', { name: label, exact: true }).click()
      await page.waitForURL('**?sku=' + sku)
      await page.reload(); await page.locator('.mise-detail').waitFor()
      assert.equal(await page.getByRole('button', { name: label, exact: true }).getAttribute('aria-pressed'), 'true')
      await page.locator('.mise-buy-panel .mise-primary').click()
      await page.waitForURL('**/checkout/direct/chatgpt-plan-upgrade?sku=' + sku)
      await input().waitFor()
      assert.equal(tierRequests.at(-1), tier)
      assert.match(await page.locator('.mise-summary').innerText(), new RegExp(label))
      await page.getByRole('link', { name: '返回商品', exact: true }).click()
      await page.locator('.mise-detail').waitFor()
    }
    await page.screenshot({ path: path.join(output, 'upgrade-four-plans.png'), fullPage: true })
    await page.locator('.mise-buy-panel .mise-primary').click()
    await input().waitFor()
    expectedTier = 'plus'; expiry = 300
    await input().fill('synthetic-delivery-input')
    await page.locator('.mise-consent input').check()
    await page.getByRole('button', { name: '获取报价', exact: true }).click()
    await page.getByRole('button', { name: '确认报价并付款', exact: true }).waitFor()
    assert.equal(ordered, 2)

    await page.goto(base + '/orders/' + directOrderNo)
    await page.getByLabel('交付信息', { exact: true }).fill('synthetic-replacement')
    await page.locator('form input[type=checkbox]').check()
    await page.getByRole('button', { name: '更新原订单信息', exact: true }).click()
    await page.getByText('信息已提交，供应商将继续处理原订单。', { exact: true }).waitFor()
    assert.equal(updated, 1); assert.equal(ordered, 2)
    assert.ok(!await page.evaluate(() => JSON.stringify({ ...localStorage, ...sessionStorage }).includes('synthetic-replacement')))
    orders.set(delayedOrder, pendingOrder(delayedOrder))
    const checkoutUrl = base + '/checkout/direct/chatgpt-plus?sku=chatgpt-plus-ph-direct&order_no='
    const isDelayedOrderRequest = request => new URL(request.url()).pathname.endsWith('/orders/' + delayedOrder)
    await Promise.all([
      page.waitForRequest(isDelayedOrderRequest),
      page.goto(checkoutUrl + delayedOrder),
    ])
    await page.getByRole('link', { name: '返回商品', exact: true }).click()
    await page.locator('.mise-detail').waitFor()
    const delayedResponse = page.waitForResponse(response => isDelayedOrderRequest(response.request()))
    releaseDelayedOrder()
    await delayedResponse
    // A late detail response must not start fetching payment data after unmount.
    await page.waitForTimeout(300)
    assert.ok(!latestPaymentReads.includes(delayedOrder))
    assert.ok(!channelRequests.some(request => request.order_no === delayedOrder))
    assert.equal(paymentAttempts.length, 3)

    const canceledOrder = orderNo(700)
    orders.set(canceledOrder, { ...pendingOrder(canceledOrder), status: 'canceled' })
    await page.goto(checkoutUrl + canceledOrder)
    await page.getByText('订单已取消，无法继续支付', { exact: true }).first().waitFor()
    assert.equal(await submitPayment().count(), 0)
    assert.equal(paymentAttempts.length, 3)
    assert.equal(ordered, 2)

    walletBalance = '180.00'
    const standaloneOrder = orderNo(701)
    orders.set(standaloneOrder, pendingOrder(standaloneOrder))
    await page.goto(base + '/pay?order_no=' + standaloneOrder)
    await page.getByText('优先使用余额支付', { exact: true }).click()
    await submitPayment().click()
    await page.waitForURL('**/orders/' + standaloneOrder)
    assert.equal(paymentAttempts.at(-1).order_no, standaloneOrder)
    assert.equal(orders.get(standaloneOrder).status, 'paid')
    assert.equal(ordered, 2)
    await page.goto(base + '/me/security')
    await page.locator('[data-security-section="sessions"]').waitFor({ state: 'visible' })
    await page.locator('[data-session-id="other"]').getByRole('button', { name: '退出登录', exact: true }).click()
    const confirmationDialog = page.getByRole('alertdialog')
    await confirmationDialog.getByText('该设备将需要重新登录。是否继续？', { exact: true }).waitFor()
    assert.equal(sessionRevocations, 0)
    await confirmationDialog.getByRole('button', { name: '退出登录', exact: true }).click()
    await page.getByText('该设备已退出登录。', { exact: true }).waitFor()
    assert.equal(sessionRevocations, 1)
    assert.equal(await page.evaluate(() => localStorage.getItem('user_token')), 'synthetic-local-auth')
    assert.equal(new URL(page.url()).pathname, '/me/security')
    assert.deepEqual(errors, [])
    const report = { passed: true, checks: ['brand', 'retail', 'slow_options_no_old_layout', 'unavailable_options_no_old_layout', 'code_quantity_and_cart', 'direct_single_buy', 'selection_url_history_reload', 'independent_checkout', 'no_quote_modal', 'quote_consent', 'quote_pending_then_eligible_result', 'known_quote_decline_blocks_order', 'supplier_expired_quote_blocks_order', 'safe_description_links_open_new_tab', 'wallet_payment_on_checkout', 'qr_payment_on_checkout', 'order_refresh_without_recreate', 'payment_retry_on_same_order', 'payment_completion_stays_on_checkout', 'partial_wallet_and_channel_fee', 'checkout_thumbnail_alignment', 'late_order_response_does_not_resume_payment', 'canceled_order_blocks_payment', 'standalone_wallet_payment_redirect', 'no_persisted_delivery_input', 'expired_quote_blocked', 'input_cleared_on_return_and_history', 'mobile_product_no_overflow', 'mobile_checkout_no_overflow', 'upgrade_four_plans', 'upgrade_plus_quote', 'same_order_input_update', 'revoke_other_devices_keeps_current_session', 'no_browser_exceptions'], synthetic_quote_requests: created, synthetic_orders: ordered, synthetic_payment_attempts: paymentAttempts.length, synthetic_updates: updated }
    fs.writeFileSync(path.join(output, 'browser-results.json'), JSON.stringify(report, null, 2))
    console.log(JSON.stringify(report))
  } catch (e) {
    await page.screenshot({ path: path.join(output, 'failure.png'), fullPage: true }).catch(() => {})
    console.error(JSON.stringify({ error: e.message, pageErrors: errors, apiPaths: requests }))
    throw e
  } finally { releaseOptions(); releaseDelayedOrder(); await browser.close() }
})().catch(() => { process.exitCode = 1 })
