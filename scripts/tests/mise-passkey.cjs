// Real local backend and Chromium virtual authenticator; no live accounts or spending.
const { chromium } = require(process.env.MISE_PLAYWRIGHT)
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const { createHmac, createHash } = require('node:crypto')
const { execFileSync } = require('node:child_process')
const base = process.env.MISE_PREVIEW
const output = process.env.MISE_QA_OUTPUT
const password = process.env.MISE_QA_PASSWORD
const jwtSecret = process.env.MISE_QA_JWT_SECRET
const browserPath = process.env.MISE_BROWSER
if (!browserPath) throw new Error('MISE_BROWSER must identify a local Chromium browser')
const fixtureDB = process.env.MISE_QA_DATABASE
const fixturePython = process.env.MISE_QA_PYTHON
if (base !== 'http://localhost:15175' || !output || !password || !jwtSecret) throw new Error('Isolated fixture required')
const labels = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../frontend/user/src/i18n/locales/zh-CN.json')))
fs.mkdirSync(output, { recursive: true })
const checks = [], errors = []
const record = (name) => checks.push(name)

async function api(page, endpoint, data, method = 'POST', authenticated = true) {
  return page.evaluate(async ({ endpoint, data, method, authenticated }) => {
    const token = localStorage.getItem('user_token')
    const response = await fetch('/api/v1' + endpoint, {
      method, headers: { 'Content-Type': 'application/json', ...(authenticated && token ? { Authorization: 'Bearer ' + token } : {}) },
      ...(data === undefined ? {} : { body: JSON.stringify(data) }),
    })
    return { status: response.status, body: await response.json() }
  }, { endpoint, data, method, authenticated })
}

async function signIn(page, user = 1) {
  const login = await api(page, '/auth/login', { email: `passkey${user}@example.test`, password, remember_me: true }, 'POST', false)
  assert.equal(login.body.status_code, 0, 'synthetic password sign-in failed')
  assert.ok(login.body.data.token)
  await page.evaluate(data => {
    localStorage.setItem('user_token', data.token)
    localStorage.setItem('user_profile', JSON.stringify(data.user))
  }, login.body.data)
}

async function openPasskeys(page) {
  const section = page.locator('[data-security-section="passkey"]')
  await section.waitFor()
  if (await section.evaluate(node => node.tagName === 'DETAILS' && !node.open)) await section.locator('summary').click()
}

async function anonymous(page) {
  await page.evaluate(() => { localStorage.removeItem('user_token'); localStorage.removeItem('user_profile') })
  await page.goto(base + '/auth/login')
  await page.getByTestId('passkey-login').waitFor()
}

async function tamperedAssertion(page, tamper = true) {
  const opts = await api(page, '/auth/passkeys/login/options', { remember_me: true }, 'POST', false)
  assert.equal(opts.body.status_code, 0)
  return page.evaluate(async ({ data, tamper }) => {
    const enc = buffer => btoa(String.fromCharCode(...new Uint8Array(buffer))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
    const dec = str => Uint8Array.from(atob(str.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0))
    const key = await navigator.credentials.get({ publicKey: { ...data.public_key, challenge: dec(data.public_key.challenge) } })
    const client = JSON.parse(new TextDecoder().decode(key.response.clientDataJSON))
    if (tamper) client.origin = 'https://wrong-origin.example.test'
    return { ceremony_id: data.ceremony_id, credential: { id: key.id, rawId: enc(key.rawId), type: key.type,
      response: { clientDataJSON: enc(tamper ? new TextEncoder().encode(JSON.stringify(client)) : key.response.clientDataJSON), authenticatorData: enc(key.response.authenticatorData),
        signature: enc(key.response.signature), userHandle: key.response.userHandle ? enc(key.response.userHandle) : null },
      clientExtensionResults: key.getClientExtensionResults() } }
  }, { data: opts.body.data, tamper })
}

async function run(browser, template) {
  const context = await browser.newContext({ viewport: { width: 1440, height: 1050 }, locale: 'zh-CN' })
  await context.addInitScript(template => {
    localStorage.setItem('locale', 'zh-CN')
    localStorage.setItem('dj-storefront-template', template)
  }, template)
  await context.route('**/*', route => new URL(route.request().url()).origin === base ? route.continue() : route.abort())
  const page = await context.newPage()
  page.on('pageerror', e => errors.push(`${template}: ${e.message}`))
  const cdp = await context.newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true,
    hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } })
  await page.goto(base + '/auth/login')
  await signIn(page)
  if (template === 'classic') {
    await page.route('**/api/v1/me/passkeys/register/verify', async route => {
      const response = await route.fetch()
      assert.equal((await response.json()).status_code, 0)
      // SPA navigation unmounts the security panel after the server has rotated the session.
      await page.locator('a[href="/products"]').first().click()
      await route.fulfill({ response })
    }, { times: 1 })
  }
  await page.goto(base + '/me/security')
  await openPasskeys(page)
  const section = page.getByTestId('passkey-section')
  await section.locator('#passkey-name').waitFor()
  const oldToken = await page.evaluate(() => localStorage.getItem('user_token'))
  const originalClaims = JSON.parse(Buffer.from(oldToken.split('.')[1], 'base64url'))
  await section.locator('#passkey-name').fill('Windows 测试密钥')
  await section.getByRole('button', { name: labels.passkey.add, exact: true }).click()
  if (template === 'classic') {
    await page.waitForURL(url => url.pathname === '/products')
    await page.waitForFunction(token => localStorage.getItem('user_token') !== token, oldToken)
    assert.ok(await page.evaluate(() => localStorage.getItem('user_token')))
    assert.equal(new URL(page.url()).pathname, '/products')
    await page.goto(base + '/me/security')
  await openPasskeys(page)
    record('late mutation response preserves current login after SPA navigation')
  } else {
    await section.getByText(labels.passkey.added, { exact: true }).waitFor()
  }
  await section.getByText('Windows 测试密钥', { exact: true }).waitFor()
  const replacement = await page.evaluate(() => localStorage.getItem('user_token'))
  assert.notEqual(replacement, oldToken)
  const newClaims = JSON.parse(Buffer.from(replacement.split('.')[1], 'base64url'))
  assert.equal(newClaims.auth_time, originalClaims.auth_time)
  assert.equal(newClaims.exp, originalClaims.exp)
  const stale = await page.evaluate(async token => (await (await fetch('/api/v1/me', { headers: { Authorization: 'Bearer ' + token } })).json()).status_code, oldToken)
  assert.equal(stale, 401)
  record(`${template}: real registration and atomic session rotation`)

  await section.getByRole('button', { name: labels.passkey.rename, exact: true }).click()
  await section.getByRole('textbox', { name: labels.passkey.name, exact: true }).first().fill('改名后的设备')
  await section.getByRole('button', { name: labels.passkey.save, exact: true }).click()
  await section.getByText('改名后的设备', { exact: true }).waitFor()
  record(`${template}: rename persisted`)
  await page.screenshot({ path: path.join(output, `${template}-passkey-security.png`), fullPage: true })

  if (template === 'classic') {
    const list = await api(page, '/me/passkeys', undefined, 'GET')
    const keyID = list.body.data.items[0].id
    await signIn(page, 2)
    const crossUser = await api(page, '/me/passkeys/' + keyID, { name: 'not allowed' }, 'PATCH')
    assert.notEqual(crossUser.body.status_code, 0)
    await signIn(page)
    const listAgain = await api(page, '/me/passkeys', undefined, 'GET')
    assert.equal(listAgain.body.data.items[0].name, '改名后的设备')
    record('credential ownership enforced by real API')
  }

  await anonymous(page)
  let loginPayload
  const capture = req => { if (req.url().endsWith('/auth/passkeys/login/verify')) loginPayload = req.postDataJSON() }
  page.on('request', capture)
  await page.getByTestId('passkey-login').click()
  await page.waitForURL(url => url.pathname === '/me/orders')
  page.off('request', capture)
  assert.equal(await page.evaluate(() => JSON.parse(localStorage.getItem('user_profile')).email), 'passkey1@example.test')
  assert.ok(loginPayload)
  const replay = await api(page, '/auth/passkeys/login/verify', loginPayload, 'POST', false)
  assert.notEqual(replay.body.status_code, 0)
  loginPayload = undefined
  record(`${template}: resident Passkey login and replay rejection`)

  if (template === 'classic') {
    const tampered = await tamperedAssertion(page)
    const rejected = await api(page, '/auth/passkeys/login/verify', tampered, 'POST', false)
    assert.notEqual(rejected.body.status_code, 0)
    record('wrong signed origin rejected')
    const token = await page.evaluate(() => localStorage.getItem('user_token'))
    const [header, payload] = token.split('.')
    const claims = JSON.parse(Buffer.from(payload, 'base64url'))
    claims.auth_time = Math.floor(Date.now() / 1000) - 601
    const unsigned = header + '.' + Buffer.from(JSON.stringify(claims)).toString('base64url')
    const aged = unsigned + '.' + createHmac('sha256', jwtSecret).update(unsigned).digest('base64url')
    await page.evaluate(token => localStorage.setItem('user_token', token), aged)
    const unknownDigest = await api(page, '/me/passkeys/register/options', { name: 'unregistered token digest' })
    assert.equal(unknownDigest.body.status_code, 401)
    // Age only this disposable fixture session. A changed JWT alone correctly
    // fails the new server-side digest check before recent-auth validation.
    assert.ok(fixtureDB && fixturePython && /^passkey-local-[0-9a-f]+$/.test(path.basename(path.dirname(fixtureDB))))
    assert.equal(path.basename(fixtureDB), 'fixture.sqlite')
    execFileSync(fixturePython, ['-c', `import sys,json,sqlite3,pathlib,datetime
p=json.load(sys.stdin);f=pathlib.Path(p['database']);assert f.is_file() and not f.is_symlink()
assert f.name=='fixture.sqlite' and f.parent.name.startswith('passkey-local-')
with sqlite3.connect(f,timeout=10) as db:
 r=db.execute('UPDATE user_sessions SET token_hash=?,authenticated_at=? WHERE id=? AND token_hash=? AND revoked_at IS NULL',(p['new'],datetime.datetime.fromtimestamp(p['time'],datetime.timezone.utc).isoformat(),p['sid'],p['old']))
 assert r.rowcount==1
`], { input: JSON.stringify({database: fixtureDB, new: createHash('sha256').update(aged).digest('hex'), old: createHash('sha256').update(token).digest('hex'), sid: claims.sid, time: claims.auth_time}), stdio: ['pipe', 'pipe', 'pipe'] })
    assert.equal((await api(page, '/me', undefined, 'GET')).body.status_code, 0)
    const denied = await api(page, '/me/passkeys/register/options', { name: 'expired authentication' })
    assert.equal(denied.body.status_code, 403)
    await page.goto(base + '/me/security')
  await openPasskeys(page)
    await section.getByRole('button', { name: labels.passkey.reauth, exact: true }).click()
    await page.waitForURL(url => url.pathname === '/auth/login' && url.searchParams.get('redirect') === '/me/security')
    await page.getByTestId('passkey-login').click()
    await page.waitForURL(url => url.pathname === '/me/security')
    await openPasskeys(page)
    record('old authentication blocked; reauthentication returns to security')
  } else {
    await page.goto(base + '/me/security')
  await openPasskeys(page)
  }
  await section.getByText('改名后的设备', { exact: true }).waitFor()
  await page.setViewportSize({ width: 390, height: 844 })
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1))
  await page.screenshot({ path: path.join(output, `${template}-passkey-mobile.png`), fullPage: true })
  await section.getByRole('button', { name: labels.passkey.remove, exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: labels.passkey.remove, exact: true }).click()
  await section.getByText(labels.passkey.empty, { exact: true }).waitFor()
  const assertion = await tamperedAssertion(page, false)
  // The authenticator still holds the deleted credential; the server must reject it.
  const deleted = await api(page, '/auth/passkeys/login/verify', assertion, 'POST', false)
  assert.notEqual(deleted.body.status_code, 0)
  record(`${template}: deletion, mobile layout and removed key rejection`)
  await context.close()
}

;(async () => {
  const browser = await chromium.launch({ executablePath: browserPath, headless: true })
  let failure
  try {
    for (const template of ['classic', 'vault', 'atelier']) await run(browser, template)
    assert.deepEqual(errors, [])
  } catch (error) { failure = error; console.error(error.message) }
  finally {
    fs.writeFileSync(path.join(output, 'results.json'), JSON.stringify({ passed: !failure, checks, errors, ...(failure ? { failure: failure.message } : {}) }, null, 2))
    await browser.close()
  }
  if (failure) process.exitCode = 1
  else console.log(JSON.stringify({ passed: true, checks: checks.length, realWebAuthn: true, productionModified: false }))
})()
