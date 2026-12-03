import test from 'node:test'
import assert from 'node:assert/strict'
import { creationOptions, requestOptions, credentialJSON, decodeBase64URL, encodeBase64URL } from '../src/utils/passkey.ts'
import { isPublicAuthEndpoint } from '../src/utils/authEndpoints.ts'

test('WebAuthn binary round trip preserves leading zero and non-ASCII bytes', () => {
  const original = Uint8Array.from([0, 1, 127, 128, 254, 255]).buffer
  assert.deepEqual(new Uint8Array(decodeBase64URL(encodeBase64URL(original))), new Uint8Array(original))
  assert.throws(() => decodeBase64URL('not base64!'))
})

test('registration decodes binary fields without mutating server options or weakening UV/RP', () => {
  const wire = { challenge: 'AAEC', rp: { id: 'shop.example.test', name: 'Example shop' }, user: { id: 'AwQ', name: 'test', displayName: 'Test' }, pubKeyCredParams: [{ type: 'public-key', alg: -7 }], authenticatorSelection: { residentKey: 'required', userVerification: 'required' }, excludeCredentials: [{ id: 'BQY', type: 'public-key', transports: ['internal'] }] }
  const before = JSON.stringify(wire)
  const native = creationOptions(wire)
  assert.deepEqual([...new Uint8Array(native.challenge as ArrayBuffer)], [0, 1, 2])
  assert.deepEqual([...new Uint8Array(native.user.id as ArrayBuffer)], [3, 4])
  assert.deepEqual([...new Uint8Array(native.excludeCredentials![0]!.id as ArrayBuffer)], [5, 6])
  assert.equal(native.authenticatorSelection?.userVerification, 'required')
  assert.equal(native.rp.id, 'shop.example.test')
  assert.equal(JSON.stringify(wire), before)
})

test('discoverable sign-in preserves empty allow list and required UV', () => {
  const native = requestOptions({ challenge: 'AAEC', rpId: 'shop.example.test', userVerification: 'required' })
  assert.equal(native.allowCredentials, undefined)
  assert.equal(native.userVerification, 'required')
  assert.equal(native.rpId, 'shop.example.test')
})

test('credential conversion keeps authenticator signatures and nullable user handle', () => {
  const bytes = Uint8Array.from([0, 250, 255]).buffer
  const fake = { id: 'credential', rawId: bytes, type: 'public-key', response: { clientDataJSON: bytes, authenticatorData: bytes, signature: bytes, userHandle: null }, getClientExtensionResults: () => ({}), authenticatorAttachment: 'platform' }
  const wire = credentialJSON(fake as unknown as PublicKeyCredential)
  assert.equal(wire.response.userHandle, null)
  assert.equal(wire.response.signature, encodeBase64URL(bytes))
  assert.equal(wire.response.attestationObject, undefined)
})

test('attestation conversion keeps credential transports', () => {
  const bytes = Uint8Array.from([0, 250, 255]).buffer
  const fake = { id: 'credential', rawId: bytes, type: 'public-key', response: { clientDataJSON: bytes, attestationObject: bytes, getTransports: () => ['internal', 'hybrid'] }, getClientExtensionResults: () => ({ credProps: { rk: true } }) }
  const wire = credentialJSON(fake as unknown as PublicKeyCredential)
  assert.deepEqual(wire.response.transports, ['internal', 'hybrid'])
  assert.equal(wire.response.attestationObject, encodeBase64URL(bytes))
})

test('failed anonymous Passkey sign-in cannot log out an unrelated session', () => {
  assert.equal(isPublicAuthEndpoint('/auth/passkeys/login/options'), true)
  assert.equal(isPublicAuthEndpoint('/auth/passkeys/login/verify?test=1'), true)
  assert.equal(isPublicAuthEndpoint('/me/passkeys'), false)
})
