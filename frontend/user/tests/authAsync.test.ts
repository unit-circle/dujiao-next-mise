import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import { isPublicAuthEndpoint } from '../src/utils/authEndpoints.ts'

// Run the real modules with isolated browser dependencies. No network or real storage.
function loadModule(path: string, imports: Record<string, unknown>, globals: Record<string, unknown>) {
  const source = readFileSync(new URL(path, import.meta.url), 'utf8')
    .replace('import.meta.env.VITE_API_BASE_URL', "''")
  const code = ts.transpileModule(source, {
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022, esModuleInterop: true },
  }).outputText
  const exports: Record<string, any> = {}
  runInNewContext(code, {
    exports,
    require: (name: string) => {
      if (!(name in imports)) throw new Error(`Unexpected module: ${name}`)
      return imports[name]
    },
    ...globals,
  })
  return exports
}

function clientHarness(token: string | null = 'session-a') {
  const storage = new Map<string, string>()
  if (token) {
    storage.set('user_token', token)
    storage.set('user_profile', 'profile-a')
  }
  const location = { href: '/me/security' }
  let respond!: (response: unknown) => void
  let sentHeaders: Headers | undefined
  const client = loadModule('../src/api/client.ts', {
    '../i18n': { global: { t: (key: string) => key, locale: { value: 'zh-CN' } } },
    '../utils/authEndpoints': { isPublicAuthEndpoint },
  }, {
    URLSearchParams, Headers, FormData, AbortController, setTimeout, clearTimeout,
    fetch: (_url: string, options: RequestInit) => {
      sentHeaders = new Headers(options.headers)
      return new Promise((resolve) => { respond = resolve })
    },
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      removeItem: (key: string) => storage.delete(key),
    },
    window: { location }, console: { error: () => {} },
  })
  return { client, storage, location, respond: (value: unknown) => respond(value), headers: () => sentHeaders }
}

const unauthorizedResponses = {
  httpJSON: () => ({ ok: false, status: 401, json: async () => ({ status_code: 401, msg: 'expired' }) }),
  httpNonJSON: () => ({ ok: false, status: 401, json: async () => { throw new SyntaxError('not JSON') } }),
  business: () => ({ ok: true, status: 200, json: async () => ({ status_code: 401, msg: 'expired' }) }),
}

for (const [kind, response] of Object.entries(unauthorizedResponses)) {
  test(`${kind}: delayed session A failure preserves rotated session B`, async () => {
    const h = clientHarness()
    const pending = h.client.userApi.get('/me/passkeys')
    assert.equal(h.headers()?.get('Authorization'), 'Bearer session-a')
    h.storage.set('user_token', 'session-b')
    h.respond(response())
    await assert.rejects(pending)
    assert.equal(h.storage.get('user_token'), 'session-b')
    assert.equal(h.storage.get('user_profile'), 'profile-a')
    assert.equal(h.location.href, '/me/security')
  })

  test(`${kind}: logout and another account login cannot be undone by an old response`, async () => {
    const h = clientHarness()
    const pending = h.client.userApi.get('/me/passkeys')
    h.storage.clear()
    h.storage.set('user_token', 'other-account-session')
    h.storage.set('user_profile', 'other-account-profile')
    h.respond(response())
    await assert.rejects(pending)
    assert.equal(h.storage.get('user_token'), 'other-account-session')
    assert.equal(h.storage.get('user_profile'), 'other-account-profile')
    assert.equal(h.location.href, '/me/security')
  })

  test(`${kind}: a genuine current-session failure clears that session`, async () => {
    const h = clientHarness()
    const pending = h.client.userApi.get('/me/passkeys')
    h.respond(response())
    await assert.rejects(pending)
    assert.equal(h.storage.has('user_token'), false)
    assert.equal(h.storage.has('user_profile'), false)
    assert.equal(h.location.href, '/auth/login')
  })

  test(`${kind}: failed public sign-in preserves an existing session`, async () => {
    const h = clientHarness()
    const pending = h.client.userApi.post('/auth/passkeys/login/verify', {})
    h.respond(response())
    await assert.rejects(pending)
    assert.equal(h.storage.get('user_token'), 'session-a')
    assert.equal(h.location.href, '/me/security')
  })
}

test('401 compares the token actually sent, including an explicit Authorization header', async () => {
  const h = clientHarness('session-b')
  const pending = h.client.userApi.get('/me/passkeys', { headers: { Authorization: 'Bearer session-a' } })
  h.respond(unauthorizedResponses.httpJSON())
  await assert.rejects(pending)
  assert.equal(h.storage.get('user_token'), 'session-b')
  assert.equal(h.location.href, '/me/security')
})

test('an unauthenticated old request cannot clear a subsequent login', async () => {
  const h = clientHarness(null)
  const pending = h.client.userApi.get('/me/passkeys')
  h.storage.set('user_token', 'session-b')
  h.respond(unauthorizedResponses.httpJSON())
  await assert.rejects(pending)
  assert.equal(h.storage.get('user_token'), 'session-b')
  assert.equal(h.location.href, '/me/security')
})

test('an old 401 after logout does not interrupt the page chosen by the user', async () => {
  const h = clientHarness()
  const pending = h.client.userApi.get('/me/passkeys')
  h.storage.clear()
  h.location.href = '/'
  h.respond(unauthorizedResponses.httpJSON())
  await assert.rejects(pending)
  assert.equal(h.storage.size, 0)
  assert.equal(h.location.href, '/')
})

function loginHarness() {
  const timers = new Map<number, () => Promise<void>>()
  let timerID = 0
  const unmount: Array<() => void> = []
  const redirects: string[] = []
  const calls: string[] = []
  const window = {
    setTimeout: (callback: () => Promise<void>) => { const id = ++timerID; timers.set(id, callback); return id },
    clearTimeout: (id: number) => timers.delete(id),
  }
  let finishPasskey!: () => void
  const auth = {
    loading: false, challengeToken: '',
    login: async () => { calls.push('password'); return { requiresTotp: false } },
    passkeyLogin: async (_remember: boolean, signal: AbortSignal) => {
      calls.push('passkey')
      auth.loading = true
      await new Promise<void>((resolve) => { finishPasskey = resolve })
      auth.loading = false
      signal.throwIfAborted()
      return { requiresTotp: false }
    },
  }
  const { debounceAsync } = loadModule('../src/utils/debounce.ts', {}, { window })
  const { useLogin } = loadModule('../src/composables/useLogin.ts', {
    vue: {
      ref: (value: unknown) => ({ value }), computed: (get: () => unknown) => ({ get value() { return get() } }),
      onMounted: () => {}, onUnmounted: (callback: () => void) => unmount.push(callback), watch: () => {},
    },
    'vue-router': { useRoute: () => ({ query: { redirect: '/me/security' } }), useRouter: () => ({ push: async (path: string) => { redirects.push(path) } }) },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    '../stores/userAuth': { useUserAuthStore: () => auth },
    '../stores/app': { useAppStore: () => ({ config: { passkey_enabled: true } }) },
    '../stores/telegramMiniApp': { useTelegramMiniAppStore: () => ({}) },
    '../utils/debounce': { debounceAsync },
    '../utils/telegramMiniApp': { isTelegramUrlEnvironment: () => false },
    '../api': { userAuthAPI: {} },
    '../utils/googleIdentity': { detectGoogleIdentityUXMode: () => 'popup' },
    '../utils/googleRedirect': { shouldResumeGoogleRedirect2FA: () => false },
    '../components/captcha/ImageCaptcha.vue': {}, '../components/captcha/TurnstileCaptcha.vue': {},
    './useFormValidation': { useFormValidation: () => ({ addRule: () => {}, requiredRule: () => ({}), emailRule: () => ({}), validateAll: () => true }) },
    '../utils/passkey': { passkeySupported: () => true, passkeyErrorKey: () => 'passkey.failed' },
  }, { window, AbortController, clearInterval })
  return {
    view: useLogin(), auth, calls, redirects,
    finishPasskey: () => finishPasskey(), unmount: () => unmount.forEach((callback) => callback()),
    tick: async () => { const callbacks = [...timers.values()]; timers.clear(); for (const callback of callbacks) await callback() },
  }
}

test('starting Passkey cancels an already queued password submission', async () => {
  const h = loginHarness()
  const password = h.view.handleLogin()
  const passkey = h.view.handlePasskeyLogin()
  await h.tick()
  await password
  assert.deepEqual(h.calls, ['passkey'])
  h.finishPasskey()
  await passkey
  assert.deepEqual(h.redirects, ['/me/security'])
})

test('a queued password submission does nothing while another authentication is busy', async () => {
  const h = loginHarness()
  const password = h.view.handleLogin()
  h.auth.loading = true
  await h.tick()
  await password
  assert.deepEqual(h.calls, [])
  assert.deepEqual(h.redirects, [])
})

test('unmount cancels a queued password request and aborts an active Passkey request', async () => {
  const queued = loginHarness()
  const password = queued.view.handleLogin()
  queued.unmount()
  await queued.tick()
  await password
  assert.deepEqual(queued.calls, [])

  const active = loginHarness()
  const passkey = active.view.handlePasskeyLogin()
  active.unmount()
  active.finishPasskey()
  await passkey
  assert.deepEqual(active.redirects, [])
  assert.equal(active.view.error.value, '')
})

test('normal delayed password sign-in still follows the requested return path', async () => {
  const h = loginHarness()
  const password = h.view.handleLogin()
  await h.tick()
  await password
  assert.deepEqual(h.calls, ['password'])
  assert.deepEqual(h.redirects, ['/me/security'])
})
