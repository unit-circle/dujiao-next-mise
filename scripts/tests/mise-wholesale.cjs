// Compiled-page checks with synthetic APIs only. No live orders or payments.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict'), fs = require('node:fs'), path = require('node:path'), http = require('node:http'), crypto = require('node:crypto')
const root = path.resolve(process.env.MISE_DIST || 'frontend/user/dist'), output = process.env.MISE_QA_OUTPUT
if (!output || !fs.existsSync(path.join(root, 'index.html'))) throw Error('Built assets and output directory required')
fs.mkdirSync(output, { recursive: true })
const assets = {}, sha = bytes => crypto.createHash('sha256').update(bytes).digest('hex')
function inventory(dir) { for (const f of fs.readdirSync(dir, { withFileTypes: true })) { const p = path.join(dir, f.name); if (f.isDirectory()) inventory(p); else assets[path.relative(root, p).replaceAll('\\', '/')] = sha(fs.readFileSync(p)) } }
inventory(root)
const server = http.createServer((req, res) => {
  try {
    let p = path.resolve(root, '.' + decodeURIComponent(new URL(req.url, 'http://localhost').pathname))
    if (!p.startsWith(root + path.sep) && p !== root) { res.writeHead(403); return res.end() }
    if (!fs.existsSync(p) || fs.statSync(p).isDirectory()) p = path.join(root, 'index.html')
    res.setHeader('Content-Type', ({ '.js': 'application/javascript', '.css': 'text/css', '.html': 'text/html', '.svg': 'image/svg+xml', '.woff2': 'font/woff2' })[path.extname(p)] || 'application/octet-stream')
    res.end(fs.readFileSync(p))
  } catch { res.writeHead(500); res.end() }
})
const tiers = [
  { sku_id: 37, min_quantity: 3, unit_price: '117.00' }, { sku_id: 37, min_quantity: 5, unit_price: '115.00' }, { sku_id: 37, min_quantity: 10, unit_price: '111.00' },
  { sku_id: 38, min_quantity: 3, unit_price: '147.00' }, { sku_id: 38, min_quantity: 5, unit_price: '145.00' },
]
const skus = [ ['ph', 37, '菲律宾', '120.00'], ['us', 38, '美国', '150.00'], ['eg', 54, '埃及', '126.00'] ].map(([region, id, label, price]) => ({ id, sku_code: `chatgpt-plus-${region}-code`, spec_values: { 'zh-CN': label }, price_amount: price, is_active: true, is_sold_out: false, stock_status: 'unlimited', stock_display_mode: 'exact', auto_stock_available: -1 }))
const product = { id: 18, slug: 'chatgpt-plus', title: { 'zh-CN': 'ChatGPT Plus' }, description: { 'zh-CN': '本地批发阶梯测试' }, content: {}, images: [], price_amount: '120.00', is_active: true, fulfillment_type: 'auto', purchase_type: 'member', min_purchase_quantity: 1, max_purchase_quantity: 20, stock_status: 'unlimited', auto_stock_available: -1, skus, wholesale_prices: tiers }
;(async () => {
  await new Promise(r => server.listen(0, '127.0.0.1', r))
  const base = 'http://127.0.0.1:' + server.address().port
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  const results = [], errors = [], unexpected = []
  try {
    for (const theme of ['classic', 'atelier', 'vault']) {
      let currentTiers = tiers, previewOverride = null
      const context = await browser.newContext({ viewport: { width: 1280, height: 1000 }, locale: 'zh-CN' })
      await context.addInitScript(() => { localStorage.setItem('locale', 'zh-CN'); localStorage.setItem('user_token', 'synthetic-local-test'); localStorage.setItem('user_profile', JSON.stringify({ id: 1, nickname: '测试用户', email: 'buyer@example.test' })) })
      await context.route('**/*', async route => {
        const req = route.request(), url = new URL(req.url())
        if (url.origin !== base) return route.abort()
        if (!url.pathname.startsWith('/api/')) return route.continue()
        const p = url.pathname.replace('/api/v1', ''); let data = []
        // Both POST endpoints only compute local synthetic previews; all order/payment writes remain blocked.
        if (req.method() !== 'GET' && !(req.method() === 'POST' && ['/orders/preview', '/order/payment-channels'].includes(p))) { unexpected.push({ path: p, method: req.method() }); return route.fulfill({ status: 400, json: { status_code: 400, msg: 'Mutation blocked' } }) }
        if (p === '/public/config') data = { brand: { site_name: '单位圆测试' }, currency: 'CNY', storefront_template: theme, seo: {}, nav: {}, payment_channels: [] }
        else if (p === '/public/products/chatgpt-plus') data = { ...product, wholesale_prices: currentTiers }
        else if (p === '/public/products') data = [{ ...product, wholesale_prices: currentTiers }]
        else if (p === '/public/direct-options') data = { available: true, sku: url.searchParams.get('sku'), fields: [] }
        else if (p === '/auth/me' || p === '/me') data = { id: 1, nickname: '测试用户', email: 'buyer@example.test' }
        else if (p === '/me/team') data = { owned_team: null, members: [], memberships: [], invitations: [], audit: [] }
        else if (p === '/wallet') data = { balance: '10000.00' }
        else if (p === '/orders/preview') {
          const rows = req.postDataJSON().items || [], items = rows.map(row => {
            const sku = skus.find(s => s.id === Number(row.sku_id)), q = Number(row.quantity), basePrice = Number(sku.price_amount)
            const unit = sku.id === 37 ? (q >= 10 ? 111 : q >= 5 ? 115 : q >= 3 ? 117 : 120) : basePrice
            return { product_id: 18, sku_id: sku.id, quantity: q, unit_price: sku.price_amount, original_total_price: (basePrice * q).toFixed(2), total_price: (previewOverride ?? unit * q).toFixed(2), wholesale_discount_amount: ((basePrice - unit) * q).toFixed(2), coupon_discount_amount: '0.00' }
          })
          data = { currency: 'CNY', original_amount: items.reduce((n, r) => n + Number(r.original_total_price), 0).toFixed(2), total_amount: items.reduce((n, r) => n + Number(r.total_price), 0).toFixed(2), wholesale_discount_amount: items.reduce((n, r) => n + Number(r.wholesale_discount_amount), 0).toFixed(2), discount_amount: '0.00', items, payment_channels: [] }
        }
        return route.fulfill({ json: { status_code: 0, msg: 'ok', data } })
      })
      const page = await context.newPage(); page.on('pageerror', e => errors.push({ theme, error: e.message }))
      const go = () => page.goto(base + '/products/chatgpt-plus?sku=chatgpt-plus-ph-code', { waitUntil: 'networkidle' })
      const price = () => page.locator('.mise-price').innerText()
      const quantity = () => page.locator('.mise-quantity input')
      const setQty = async q => { await quantity().fill(String(q)); await quantity().blur() }
      const hasPrice = async amount => { await page.waitForFunction(amount => document.querySelector('.mise-price')?.textContent.includes(amount), amount); assert((await price()).includes(amount), `Expected ${amount}, got ${await price()}`) }
      const note = text => results.push(theme + ': ' + text)
      await go()
      assert((await page.locator('.mise-buy-panel').innerText()).includes('117.00'), 'Product page must show wholesale tiers before buying')
      assert((await page.locator('.mise-buy-panel').innerText()).includes('115.00'))
      assert((await page.locator('.mise-buy-panel').innerText()).includes('111.00'))
      await hasPrice('120.00'); note('selected SKU tiers visible while retail remains below threshold')
      for (const [q, expected] of [[2, '120.00'], [3, '117.00'], [5, '115.00'], [10, '111.00'], [1, '120.00']]) { await setQty(q); await hasPrice(expected) }
      note('all wholesale thresholds and decreasing quantity update unit price')
      await setQty(5)
      await page.getByRole('button', { name: '美国', exact: true }).click(); await page.waitForURL('**sku=chatgpt-plus-us-code'); await hasPrice('150.00'); await setQty(5); await hasPrice('145.00')
      assert(!(await page.locator('.mise-buy-panel').innerText()).includes('117.00')); note('SKU switch selects only that SKU tiers')
      await page.getByRole('button', { name: '埃及', exact: true }).click(); await page.waitForURL('**sku=chatgpt-plus-eg-code'); await hasPrice('126.00')
      assert(!(await page.locator('.mise-buy-panel').innerText()).includes('批发')); note('SKU without tiers has no stale wholesale display')
      await page.getByRole('button', { name: '菲律宾', exact: true }).click(); await setQty(5)
      await page.getByRole('button', { name: '直接交付', exact: true }).click(); await page.waitForURL('**sku=chatgpt-plus-ph-direct'); await hasPrice('120.00')
      assert.equal(await quantity().count(), 0); assert(!(await page.locator('.mise-buy-panel').innerText()).includes('批发')); note('direct delivery keeps single-price quote flow without code bulk tiers')
      await page.getByRole('button', { name: '兑换码', exact: true }).click(); await setQty(5); await hasPrice('115.00')
      await page.screenshot({ path: path.join(output, theme + '-wholesale-product.png'), fullPage: true })
      await page.getByRole('button', { name: '加入购物车', exact: true }).click()
      await page.waitForFunction(() => JSON.parse(localStorage.getItem('cart_items') || '[]')[0]?.quantity === 5)
      const row = await page.evaluate(() => JSON.parse(localStorage.getItem('cart_items'))[0])
      assert.equal(row.priceAmount, '120.00'); assert.equal(row.wholesalePrices.length, 5); assert.equal(row.skuAutoStockAvailable, -1); note('cart snapshot retains base price, rules and unlimited stock')
      await page.goto(base + '/cart', { waitUntil: 'networkidle' })
      assert((await page.locator('body').innerText()).includes('575.00'), 'Five items must show wholesale subtotal 575.00')
      assert((await page.locator('body').innerText()).includes('115.00')); note('cart unit price and subtotal match selected wholesale tier')
      await page.screenshot({ path: path.join(output, theme + '-wholesale-cart.png'), fullPage: true })
      await page.goto(base + '/checkout', { waitUntil: 'networkidle' }); await page.getByRole('heading', { name: '订单结算', exact: true }).waitFor()
      assert((await page.locator('body').innerText()).includes('575.00')); note('checkout displays server wholesale preview')
      previewOverride = 572
      await page.reload({ waitUntil: 'networkidle' }); assert((await page.locator('body').innerText()).includes('572.00')); note('server settlement preview remains authoritative')
      currentTiers = []
      await page.goto(base + '/cart', { waitUntil: 'networkidle' }); await page.waitForFunction(() => JSON.parse(localStorage.getItem('cart_items'))[0]?.wholesalePrices?.length === 0)
      assert((await page.locator('body').innerText()).includes('600.00')); note('removed rules refresh existing cart back to retail')
      await go(); assert(!(await page.locator('.mise-buy-panel').innerText()).includes('批发')); note('product without rules has no placeholder bulk panel')
      currentTiers = tiers; await page.setViewportSize({ width: 390, height: 844 }); await go(); await setQty(5); await hasPrice('115.00')
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)); note('mobile tiers and price fit viewport')
      await page.screenshot({ path: path.join(output, theme + '-wholesale-mobile.png'), fullPage: true })
      await context.close()
    }
    assert.deepEqual(errors, []); assert.deepEqual(unexpected, [])
    const report = { passed: true, checks: results, errors, unexpected_mutations: unexpected, execution: 'synthetic local APIs only; no orders or payments', assets }
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify(report, null, 2)); console.log(JSON.stringify({ passed: true, checks: results.length, output }))
  } finally { await browser.close(); await new Promise(r => server.close(r)) }
})().catch(error => { console.error(error); process.exitCode = 1; server.close() })
