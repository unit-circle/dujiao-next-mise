// WebAuthn wire conversion only. Signature and origin checks belong to the server.
export function decodeBase64URL(value: string): ArrayBuffer {
  if (typeof value !== 'string' || !/^[A-Za-z0-9_-]+$/.test(value)) throw new Error('Invalid WebAuthn data')
  const binary = atob(value.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - value.length % 4) % 4))
  return Uint8Array.from(binary, (c) => c.charCodeAt(0)).buffer
}

export function encodeBase64URL(value: ArrayBuffer): string {
  return btoa(Array.from(new Uint8Array(value), (v) => String.fromCharCode(v)).join(''))
    .replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export const passkeySupported = (): boolean => typeof window !== 'undefined'
  && window.isSecureContext && typeof PublicKeyCredential !== 'undefined'
  && !!navigator.credentials?.create && !!navigator.credentials?.get

export function creationOptions(data: any): PublicKeyCredentialCreationOptions {
  return {
    ...data,
    challenge: decodeBase64URL(data.challenge),
    user: { ...data.user, id: decodeBase64URL(data.user.id) },
    excludeCredentials: data.excludeCredentials?.map((item: any) => ({ ...item, id: decodeBase64URL(item.id) })),
  }
}

export function requestOptions(data: any): PublicKeyCredentialRequestOptions {
  return {
    ...data,
    challenge: decodeBase64URL(data.challenge),
    allowCredentials: data.allowCredentials?.map((item: any) => ({ ...item, id: decodeBase64URL(item.id) })),
  }
}

export function credentialJSON(credential: PublicKeyCredential) {
  const response = credential.response
  let wire: Record<string, unknown>
  if ('attestationObject' in response) {
    const attestation = response as AuthenticatorAttestationResponse
    wire = {
      clientDataJSON: encodeBase64URL(attestation.clientDataJSON),
      attestationObject: encodeBase64URL(attestation.attestationObject),
      transports: attestation.getTransports?.() || [],
    }
  } else {
    const assertion = response as AuthenticatorAssertionResponse
    wire = {
      clientDataJSON: encodeBase64URL(assertion.clientDataJSON),
      authenticatorData: encodeBase64URL(assertion.authenticatorData),
      signature: encodeBase64URL(assertion.signature),
      userHandle: assertion.userHandle ? encodeBase64URL(assertion.userHandle) : null,
    }
  }
  return {
    id: credential.id, rawId: encodeBase64URL(credential.rawId), type: credential.type,
    response: wire, clientExtensionResults: credential.getClientExtensionResults(),
    authenticatorAttachment: credential.authenticatorAttachment,
  }
}

export async function createPasskey(options: any, signal: AbortSignal) {
  signal.throwIfAborted()
  const credential = await navigator.credentials.create({ publicKey: creationOptions(options), signal })
  signal.throwIfAborted()
  if (!credential) throw new DOMException('Credential creation cancelled', 'NotAllowedError')
  return credentialJSON(credential as PublicKeyCredential)
}

export async function getPasskey(options: any, signal: AbortSignal) {
  signal.throwIfAborted()
  const credential = await navigator.credentials.get({ publicKey: requestOptions(options), signal })
  signal.throwIfAborted()
  if (!credential) throw new DOMException('Credential request cancelled', 'NotAllowedError')
  return credentialJSON(credential as PublicKeyCredential)
}

export function passkeyErrorKey(error: unknown): string {
  const name = error instanceof Error ? error.name : ''
  if (name === 'NotAllowedError' || name === 'AbortError') return 'passkey.cancelled'
  if (name === 'InvalidStateError') return 'passkey.alreadyAdded'
  if (name === 'SecurityError' || name === 'NotSupportedError') return 'passkey.unsupported'
  return 'passkey.failed'
}
