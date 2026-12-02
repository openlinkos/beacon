// What the extension's parts say to each other. The background owns the credential and every call to
// Beacon; the popup, the options page and the content script ask it with these messages, and get a
// Reply back.

export type User = { username: string; display_name?: string }
export type Device = { id: string; name: string; created: string; last_seen?: string; expires: string }

export type URIMatch = { uri: string; match?: string }

// Item is a login as the vault lists it: never a secret.
export type Item = {
  id: string
  type: string
  name: string
  reprompt: boolean
  permission?: string
  favourite?: boolean
  summary: { username?: string; uris?: URIMatch[]; has_password?: boolean; has_totp?: boolean }
}

export type TOTPCode = { code: string; period: number; remaining: number; digits: number }

// Revealed is what a reveal gives the extension: the one field it asked for.
export type Revealed = {
  id: string
  name: string
  reprompt: boolean
  login?: { username?: string; password?: string; uris?: URIMatch[] }
  totp?: TOTPCode
}

// State is what the extension knows about its connection, without the credential.
export type State = {
  origin: string
  connected: boolean
  connecting: boolean
  connectError?: string
  user?: User
  device?: Device
  inlineIcon: boolean
  saveOffers: boolean
  neverSave: string[]
}

// OfferView is what the bar in the page shows of an offer to save or update a login: never the password.
export type OfferView = { kind: 'save' | 'update'; host: string; username: string; name?: string }

// OfferResult is what came of the person's click on the bar.
export type OfferResult = { done: boolean; id?: string; name?: string }

// PageSettings say what the content script does on a page: the icon in login fields, the offers.
export type PageSettings = { inlineIcon: boolean; saveOffers: boolean }

export type Message =
  | { type: 'state' }
  | { type: 'connect'; origin: string }
  | { type: 'cancelConnect' }
  | { type: 'disconnect' }
  | { type: 'refresh' }
  | { type: 'matches'; url: string }
  | { type: 'search'; query: string }
  | { type: 'verify'; password: string }
  | { type: 'reveal'; id: string; field: 'password' | 'totp'; purpose: 'copy' | 'fill'; password?: string }
  | { type: 'fill'; tabId: number; url: string; id: string; password?: string }
  | { type: 'clearClipboardLater' }
  | { type: 'setInline'; on: boolean }
  | { type: 'setSaveOffers'; on: boolean }
  | { type: 'removeNever'; origin: string }
  | { type: 'pageSettings' }
  | { type: 'formSubmitted'; username: string; password: string; newPassword: boolean }
  | { type: 'pendingOffer' }
  | { type: 'offerAction'; action: 'save' | 'update' | 'never' | 'dismiss' }
  | { type: 'openItem'; id: string }
  | { type: 'showOffer'; offer: OfferView }
  | { type: 'inlineMatches' }
  | { type: 'inlineFill'; id: string }
  | { type: 'openPopup'; item?: string }
  | { type: 'offscreenClear'; target: 'offscreen' }
  | { type: 'changed' }

// Reply is every answer: ok with a value, or the error's stable code and its text.
export type Reply<T = unknown> = { ok: true; value: T } | { ok: false; code: string; error: string }

export type FillResult = { filled: boolean }
export type InlineFillResult = { filled: boolean; opened?: boolean }
