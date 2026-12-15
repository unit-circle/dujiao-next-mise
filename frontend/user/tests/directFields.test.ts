import test from 'node:test'
import assert from 'node:assert/strict'
import { directFieldDefaults, directFieldSubmission, visibleDirectFields } from '../src/utils/directFields.ts'

const fields = [
  { key: 'session', type: 'credential' },
  { key: 'billing_address', type: 'select', defaultValue: 'Default' },
  { key: 'billing_city', type: 'text', showWhen: { key: 'billing_address', value: 'Custom' } },
  { key: 'billing_country', type: 'select', defaultValue: 'United States', showWhen: { key: 'billing_address', value: 'Custom' } },
]
test('default billing hides and omits stale custom data', () => {
  const inputs = { ...directFieldDefaults(fields), session: 'synthetic', billing_city: 'stale' }
  assert.deepEqual(visibleDirectFields(fields, inputs).map(f => f.key), ['session', 'billing_address'])
  assert.deepEqual(directFieldSubmission(fields, inputs), { session: 'synthetic', billing_address: 'Default' })
})
test('custom billing includes address and server-provided country default', () => {
  assert.deepEqual(directFieldSubmission(fields, { session: 'synthetic', billing_address: 'Custom', billing_city: 'Portland' }), {
    session: 'synthetic', billing_address: 'Custom', billing_city: 'Portland', billing_country: 'United States',
  })
})
test('unknown input is not forwarded and malformed dependencies remain hidden', () => {
  assert.equal(directFieldSubmission(fields, { secret: 'never send' }).secret, undefined)
  assert.deepEqual(visibleDirectFields([{ key: 'a', showWhen: { key: 'b', value: 'yes' } }, { key: 'b', showWhen: { key: 'a', value: 'yes' } }], { a: 'yes', b: 'yes' }), [])
})
