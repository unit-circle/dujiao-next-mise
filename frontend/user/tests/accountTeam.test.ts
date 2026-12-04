import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import ts from 'typescript'
import * as vue from 'vue'

function harness() {
 const auth = vue.reactive({ token: 'session-a', user: { id: 1 } })
 const storage = new Map([['user_token', 'session-a']])
 const requests: { resolve: (response: unknown) => void; reject: (error: Error) => void }[] = []
 const scope = vue.effectScope()
 const exports: Record<string, any> = {}
 const code = ts.transpileModule(readFileSync(new URL('../src/stores/accountTeam.ts', import.meta.url), 'utf8'), { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText
 const modules: Record<string, unknown> = {
  vue, pinia: { defineStore: (_name: string, factory: () => unknown) => factory },
  './userAuth': { useUserAuthStore: () => auth },
  '../api/accountTeam': { accountTeamAPI: { overview: () => new Promise((resolve, reject) => requests.push({ resolve, reject })) } },
 }
 runInNewContext(code, { exports, require: (name: string) => { if (!(name in modules)) throw new Error(name); return modules[name] }, localStorage: { getItem: (key: string) => storage.get(key) ?? null } })
 const store = scope.run(() => exports.useAccountTeamStore())
 const respond = (index: number, memberships: any[]) => requests[index]!.resolve({ data: { data: { memberships, members: [], invitations: [], audit: [], owned_team: null } } })
 return { auth, storage, requests, scope, store, respond }
}
const member = { id: 5, team_id: 9, status: 'active', can_purchase: true, team_name: 'Synthetic owner' }
const settle = async () => { await Promise.resolve(); await vue.nextTick() }

test('team revocation and network errors never silently choose personal funds', async () => {
 const h = harness()
 try {
  h.respond(0, [member]); await settle(); h.store.select(9)
  assert.equal(h.store.purchaseTeamID.value, 9)
  const pending = h.store.refresh(); h.respond(1, []); await pending
  assert.equal(h.store.purchaseTeamID.value, 9); assert.equal(h.store.selected.value, null)
  const failed = h.store.refresh(); h.requests[2]!.reject(new Error('offline')); await failed
  assert.equal(h.store.purchaseTeamID.value, 9)
  h.store.select(0); assert.equal(h.store.purchaseTeamID.value, 0)
 } finally { h.scope.stop() }
})

test('a rotated token preserves same-user purchase context but ignores stale loads', async () => {
 const h = harness()
 try {
  h.respond(0, [member]); await settle(); h.store.select(9)
  const old = h.store.refresh()
  h.storage.set('user_token', 'session-b'); h.auth.token = 'session-b'
  assert.equal(h.store.purchaseTeamID.value, 9)
  h.respond(2, [member]); await settle()
  h.respond(1, [{ ...member, team_id: 77 }]); await old
  assert.equal(h.store.selected.value.team_id, 9)
  assert.equal(h.store.memberships.value.length, 1)
 } finally { h.scope.stop() }
})

test('another signed-in account cannot inherit team identity or old responses', async () => {
 const h = harness()
 try {
  h.respond(0, [member]); await settle(); h.store.select(9)
  const old = h.store.refresh()
  h.storage.set('user_token', 'another-account'); h.auth.token = 'another-account'; h.auth.user = { id: 2 }
  assert.equal(h.store.purchaseTeamID.value, 0)
  h.respond(h.requests.length - 1, []); await settle(); h.respond(1, [member]); await old
  assert.equal(h.store.purchaseTeamID.value, 0); assert.equal(h.store.memberships.value.length, 0)
 } finally { h.scope.stop() }
})
