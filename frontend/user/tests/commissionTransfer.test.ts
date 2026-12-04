import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'

function harness() {
  const requests: Array<{ path: string; body?: any; headers: any; resolve: (v: unknown) => void; reject: (e: Error) => void }> = []
  const storage = new Map([['user_token', 'session-a']])
  const logout: string[] = []
  const auth = { token: 'session-a', logout: async (path: string) => { logout.push(path) } }
  const events: string[] = []
  let watcher!: () => void
  let cleanup!: () => void
  let keys = 0
  const request = (path: string, body: unknown, options: any) => new Promise((resolve, reject) => requests.push({ path, body, headers: options.headers, resolve, reject }))
  const imports: Record<string, unknown> = {
    vue: { ref: (value: unknown) => ({ value }), onUnmounted: (fn: () => void) => { cleanup = fn }, watch: (_source: unknown, fn: () => void) => { watcher = fn; fn() } },
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    'vue-router': { useRoute: () => ({ fullPath: '/me/overview' }) },
    'lucide-vue-next': {}, '@/components/ui/button': {},
    '../api/client': { userApi: { get: (path: string, options: any) => request(path, undefined, options), post: request } },
    '../stores/userAuth': { useUserAuthStore: () => auth },
  }
  const source = readFileSync(new URL('../src/components/CommissionTransferCard.vue', import.meta.url), 'utf8').match(/<script setup lang="ts">([\s\S]*?)<\/script>/)![1]
    + '\nexport const exposed = { transfer, refresh, reauthenticate, available, all, amount, error, success, needsReauth, busy };'
  const code = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
  const exports: Record<string, any> = {}
  runInNewContext(code, {
    exports, require: (name: string) => { if (!(name in imports)) throw new Error(name); return imports[name] },
    defineEmits: () => (name: string) => events.push(name), defineExpose: () => {},
    localStorage: { getItem: (key: string) => storage.get(key) ?? null },
    crypto: { randomUUID: () => `synthetic_request_${++keys}` },
  })
  return {
    view: exports.exposed, requests, events, logout,
    async ready() { requests[0]!.resolve({ data: { data: { available_amount: '20.00' } } }); await Promise.resolve(); await Promise.resolve() },
    changeToken(token: string) { auth.token = token; storage.set('user_token', token); watcher() },
    unmount() { cleanup() },
  }
}

test('commission retry reuses its request id and captures the submitted session', async () => {
  const h = harness(); await h.ready()
  const first = h.view.transfer()
  const original = h.requests[1]!
  assert.equal(original.headers.Authorization, 'Bearer session-a')
  assert.equal(original.body.amount, undefined)
  original.reject(new Error('connection interrupted'))
  await first
  const second = h.view.transfer()
  assert.equal(h.requests[2]!.body.request_id, original.body.request_id)
  h.requests[2]!.reject(new Error('retry interrupted'))
  await second
  h.view.all.value = false; h.view.amount.value = '5.00'
  const changed = h.view.transfer()
  assert.notEqual(h.requests[3]!.body.request_id, original.body.request_id)
  assert.equal(h.requests[3]!.body.amount, '5.00')
  h.requests[3]!.reject(new Error('different intent'))
  await changed
})

test('a completed transfer cannot update the next signed-in account or an unmounted card', async () => {
  for (const unmount of [false, true]) {
    const h = harness(); await h.ready()
    const pending = h.view.transfer()
    if (unmount) h.unmount(); else h.changeToken('session-b')
    h.requests[1]!.resolve({ data: { data: { amount: '20.00' } } })
    await pending
    assert.equal(h.events.length, 0)
    assert.equal(h.view.success.value, '')
  }
})

test('commission step-up failure offers reauthentication without claiming a transfer', async () => {
  const h = harness(); await h.ready()
  const pending = h.view.transfer()
  const cause = new Error('sign in again') as Error & { statusCode: number }; cause.statusCode = 403
  h.requests[1]!.reject(cause); await pending
  assert.equal(h.view.needsReauth.value, true)
  assert.equal(h.events.length, 0)
  h.view.reauthenticate()
  assert.deepEqual(h.logout, ['/auth/login?redirect=%2Fme%2Foverview'])
})

test('commission amount rejects extra decimal precision before sending a mutation', async () => {
  const h = harness(); await h.ready()
  h.view.all.value = false; h.view.amount.value = '1.001'
  await h.view.transfer()
  assert.equal(h.requests.length, 1)
  assert.equal(h.view.error.value, 'commissionTransfer.invalidAmount')
})

test('old account summary cannot overwrite the current account amount', async () => {
  const h = harness()
  h.changeToken('session-b')
  h.requests[1]!.resolve({ data: { data: { available_amount: '9.00' } } })
  await Promise.resolve(); await Promise.resolve()
  h.requests[0]!.resolve({ data: { data: { available_amount: '500.00' } } })
  await Promise.resolve(); await Promise.resolve()
  assert.equal(h.view.available.value, '9.00')
})
