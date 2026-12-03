// Passkeys and security keys in the browser (navigator.credentials), in the base64url the API speaks.
// The API gives a ceremony's options in WebAuthn's JSON form and takes the browser's answer in it; this
// turns one into the other by hand, as not every browser has PublicKeyCredential.toJSON() and
// parseCreationOptionsFromJSON() yet. Nothing here is kept: the private key never leaves the
// authenticator, and Beacon stores only the public key.

type Descriptor = { type: 'public-key'; id: string; transports?: string[] }

export type CreationOptionsJSON = {
  challenge: string
  rp: { id: string; name: string }
  user: { id: string; name: string; displayName: string }
  pubKeyCredParams: { type: 'public-key'; alg: number }[]
  timeout?: number
  excludeCredentials?: Descriptor[]
  authenticatorSelection?: { residentKey?: string; requireResidentKey?: boolean; userVerification?: string }
  attestation?: string
  extensions?: Record<string, boolean>
}

export type RequestOptionsJSON = {
  challenge: string
  timeout?: number
  rpId?: string
  allowCredentials?: Descriptor[]
  userVerification?: string
}

export type CredentialJSON = {
  id: string
  rawId: string
  type: string
  response: Record<string, string | string[] | null>
  clientExtensionResults: AuthenticationExtensionsClientOutputs
}

function fromB64url(s: string): ArrayBuffer {
  const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4))
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out.buffer
}

function toB64url(buf: ArrayBuffer): string {
  let bin = ''
  for (const b of new Uint8Array(buf)) bin += String.fromCharCode(b)
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function descriptors(list?: Descriptor[]): PublicKeyCredentialDescriptor[] {
  return (list ?? []).map(d => ({ type: 'public-key', id: fromB64url(d.id), transports: d.transports as AuthenticatorTransport[] | undefined }))
}

// supported reports whether this browser can use passkeys at all.
export function supported(): boolean {
  return typeof window !== 'undefined' && typeof window.PublicKeyCredential === 'function' && !!navigator.credentials
}

// cancelled reports whether the browser gave up without an answer: the person closed its prompt, it
// timed out, or the page was not allowed to ask.
export function cancelled(err: unknown): boolean {
  return err instanceof DOMException && (err.name === 'NotAllowedError' || err.name === 'AbortError')
}

// known reports whether the authenticator already holds one of the excluded credentials.
export function known(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'InvalidStateError'
}

// create makes a credential with the options POST /me/passkeys/options gave, and answers it as JSON.
export async function create(o: CreationOptionsJSON): Promise<CredentialJSON> {
  const publicKey: PublicKeyCredentialCreationOptions = {
    challenge: fromB64url(o.challenge),
    rp: o.rp,
    user: { id: fromB64url(o.user.id), name: o.user.name, displayName: o.user.displayName },
    pubKeyCredParams: o.pubKeyCredParams,
    timeout: o.timeout,
    excludeCredentials: descriptors(o.excludeCredentials),
    authenticatorSelection: o.authenticatorSelection as AuthenticatorSelectionCriteria | undefined,
    attestation: o.attestation as AttestationConveyancePreference | undefined,
    extensions: o.extensions as AuthenticationExtensionsClientInputs | undefined,
  }
  const cred = await navigator.credentials.create({ publicKey }) as PublicKeyCredential | null
  if (!cred) throw new DOMException('no credential', 'NotAllowedError')
  const r = cred.response as AuthenticatorAttestationResponse
  return {
    id: cred.id,
    rawId: toB64url(cred.rawId),
    type: cred.type,
    response: {
      clientDataJSON: toB64url(r.clientDataJSON),
      attestationObject: toB64url(r.attestationObject),
      transports: typeof r.getTransports === 'function' ? r.getTransports() : [],
    },
    clientExtensionResults: cred.getClientExtensionResults(),
  }
}

// get asks for an answer with the options POST /sign-in/passkey/options or /sign-in/two-factor/options
// gave, as JSON.
export async function get(o: RequestOptionsJSON): Promise<CredentialJSON> {
  const publicKey: PublicKeyCredentialRequestOptions = {
    challenge: fromB64url(o.challenge),
    timeout: o.timeout,
    rpId: o.rpId,
    allowCredentials: descriptors(o.allowCredentials),
    userVerification: o.userVerification as UserVerificationRequirement | undefined,
  }
  const cred = await navigator.credentials.get({ publicKey }) as PublicKeyCredential | null
  if (!cred) throw new DOMException('no credential', 'NotAllowedError')
  const r = cred.response as AuthenticatorAssertionResponse
  return {
    id: cred.id,
    rawId: toB64url(cred.rawId),
    type: cred.type,
    response: {
      clientDataJSON: toB64url(r.clientDataJSON),
      authenticatorData: toB64url(r.authenticatorData),
      signature: toB64url(r.signature),
      userHandle: r.userHandle ? toB64url(r.userHandle) : null,
    },
    clientExtensionResults: cred.getClientExtensionResults(),
  }
}
