// Synthetic local email rendering only. Every browser request is intercepted.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const input = process.env.MISE_EMAIL_PREVIEW_DIR
const output = process.env.MISE_QA_OUTPUT
const logoFile = process.env.MISE_EMAIL_LOGO_FILE
if (!input || !output || !logoFile) throw new Error('Email preview directory, local logo and QA output are required')
fs.mkdirSync(output, { recursive: true })
const previews = fs.readdirSync(input).filter(name => name.endsWith('.html')).sort()
assert.ok(previews.length >= 6, 'Export the complete synthetic email preview set first')
const results = [], failures = [], requests = []
async function main() {
  const browser = await chromium.launch({ executablePath: process.env.MISE_BROWSER, headless: true })
  try {
    for (const name of previews) {
      const html = fs.readFileSync(path.join(input, name), 'utf8')
      for (const width of [1440, 390, 320]) {
        for (const mode of ['normal', 'no-images-no-style']) {
          const context = await browser.newContext({ viewport: { width, height: 1100 }, locale: 'zh-CN' })
          const page = await context.newPage()
          page.on('pageerror', e => failures.push(`${name}: ${e.message}`))
          await context.route('**/*', async route => {
            const url = new URL(route.request().url())
            if (url.origin === 'https://shop.example.test' && url.pathname === '/uploads/logo.png' && mode === 'normal') {
              return route.fulfill({ contentType: 'image/png', body: fs.readFileSync(logoFile) })
            }
            requests.push({ name, url: url.href, intercepted: true })
            return route.abort()
          })
          try {
            await page.setContent(html, { waitUntil: 'load' })
            if (mode !== 'normal') await page.locator('style').evaluateAll(nodes => nodes.forEach(node => node.remove()))
            const metrics = await page.evaluate(() => ({ width: innerWidth, scroll: document.documentElement.scrollWidth }))
            assert.ok(metrics.scroll <= metrics.width + 1, `${name}/${width}/${mode}: horizontal overflow ${JSON.stringify(metrics)}`)
            assert.equal(await page.locator('script, iframe, form, input').count(), 0, 'Email must not contain interactive scripts or forms')
            assert.ok((await page.locator('.email-brand').innerText()).includes('unitcircle'))
            assert.ok((await page.locator('[data-email-status]').innerText()).trim())
            const logo = page.locator('[data-shop-logo]')
            assert.equal(await logo.count(), 1)
            if (mode === 'normal') assert.ok(await logo.evaluate(image => image.complete && image.naturalWidth > 0), 'Shop logo failed to load')
            const code = page.locator('[data-verification-code]')
            if (await code.count()) {
              assert.equal((await code.innerText()).trim(), '012345', 'Leading zero or copyable code changed')
              const contrast = await code.evaluate(node => {
                const style = getComputedStyle(node)
                const luminance = color => color.match(/[\d.]+/g).slice(0, 3).map(Number).map(v => v / 255).map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0)
                const a = luminance(style.color), b = luminance(getComputedStyle(node.parentElement).backgroundColor)
                return { ratio: (Math.max(a, b) + .05) / (Math.min(a, b) + .05), size: parseFloat(style.fontSize) }
              })
              assert.ok(contrast.ratio >= 4.5 && contrast.size >= 32, `Code is difficult to read: ${JSON.stringify(contrast)}`)
            } else {
              assert.equal(await page.locator('[data-order-summary]').count(), 1)
              const cta = page.locator('[data-order-cta]')
              assert.equal(await cta.count(), 1)
              const href = await cta.getAttribute('href'), url = new URL(href)
              assert.equal(url.origin, 'https://shop.example.test')
              assert.match(url.pathname, /^\/(?:guest\/)?orders\/|^\/recharge-orders\//)
              assert.equal(url.search, '')
              assert.equal(url.hash, '')
              assert.equal(await page.locator('[data-order-link]').getAttribute('href'), href)
            }
            await page.screenshot({ path: path.join(output, `${path.basename(name, '.html')}-${width}-${mode}.png`), fullPage: true })
            results.push({ name, width, mode, passed: true })
          } catch (error) {
            failures.push(`${name}/${width}/${mode}: ${error.message}`)
          } finally { await context.close() }
        }
      }
    }
  } finally { await browser.close() }
  const report = { passed: failures.length === 0, checks: results.length, previews: previews.length, results, failures, outbound_network: false, intercepted_requests: requests.length }
  fs.writeFileSync(path.join(output, 'email-browser-report.json'), JSON.stringify(report, null, 2))
  console.log(JSON.stringify({ passed: report.passed, checks: report.checks, failures }))
  assert.equal(failures.length, 0, 'Email browser checks failed')
}
main().catch(error => { console.error(error.message); process.exitCode = 1 })
