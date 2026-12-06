// The passkey window. When a site asks for a passkey and Beacon has one to offer, or can make one, the
// background opens this small window of the extension's own, which the page cannot reach or cover. It
// names the site as the browser reports it and asks the person: sign in with a passkey from Beacon, or
// save the new passkey to Beacon (in a new login or one of theirs for the site); use the browser's own
// passkey or security key instead; or cancel. Closing the window cancels. Beacon's password is asked here
// when Beacon wants it, never in the page.

import { errorText, localise, t } from './i18n'
import { withPassword } from './prompt'
import { ask, h, icon, toast } from './ui'
import type { Message, PasskeyView } from './types'

const request = new URLSearchParams(location.search).get('request') ?? ''
const main = document.getElementById('main')!
let busy = false

type Choice = Extract<Message, { type: 'passkeyDecide' }>['choice']

// decide tells the background what the person chose; using or saving a passkey may first need their
// password (a recent sign-in, or every time for a reprompt login).
async function decide(choice: Choice, extra: { item?: string; credential?: string } = {}, reprompt = false): Promise<void> {
  if (busy) return
  busy = true
  try {
    const out = await withPassword({ reprompt }, password => ask<{ done: boolean }>({ type: 'passkeyDecide', request, choice, ...extra, password }))
    if (out?.done) window.close()
  } catch (err) {
    const r = err as { code?: string; error?: string }
    if (r?.code === 'passkey_gone') renderGone()
    else toast(errorText(r?.code ?? 'error', r?.error), 'danger')
  } finally {
    busy = false
  }
}

function hostOf(origin: string): string {
  try {
    return new URL(origin).host
  } catch {
    return origin
  }
}

function footer(): HTMLElement {
  return h('div', { class: 'passkey-footer' },
    h('button', { type: 'button', class: 'button', onclick: () => void decide('fallback') }, t('passkeyBrowser')),
    h('button', { type: 'button', class: 'button', onclick: () => void decide('cancel') }, t('cancel')))
}

function renderGet(v: PasskeyView): void {
  const site = hostOf(v.origin)
  main.replaceChildren(h('section', { class: 'passkey-body' },
    h('h1', {}, t('passkeySignInTitle', site)),
    h('p', { class: 'muted' }, t('passkeySignInHelp', v.rpId)),
    h('ul', { class: 'items' }, ...v.candidates.map(c => h('li', { class: 'item' },
      h('span', { class: 'avatar', 'aria-hidden': 'true' }, icon('passkey', 'icon')),
      h('div', { class: 'item-text' },
        h('span', { class: 'name' }, h('strong', {}, c.userName || c.name), c.reprompt ? h('span', { class: 'lock', title: t('passwordReprompt') }, icon('lock', 'icon tiny')) : null),
        h('span', { class: 'sub' }, c.name)),
      h('button', { type: 'button', class: 'button primary small', onclick: () => void decide('use', { item: c.item, credential: c.credential }, c.reprompt) }, t('passkeyUse'))))),
    footer()))
  main.querySelector<HTMLElement>('button.primary')?.focus()
}

// sameLogin is the login saved for the site under the passkey's user name, which the passkey is best kept
// in rather than in a second login for the same account; none when no login, or more than one, has it.
function sameLogin(v: PasskeyView): string {
  const name = (v.userName ?? '').trim().toLowerCase()
  const same = name ? v.logins.filter(l => l.username.trim().toLowerCase() === name) : []
  return same.length === 1 ? same[0].id : ''
}

function renderCreate(v: PasskeyView): void {
  const site = v.rpName || hostOf(v.origin)
  const where = h('select', { id: 'where', 'aria-label': t('passkeyWhere') },
    h('option', { value: '' }, t('passkeyNewLogin')),
    ...v.logins.map(l => h('option', { value: l.id }, l.username ? `${l.name} · ${l.username}` : l.name)))
  where.value = sameLogin(v)
  const save = () => {
    const login = v.logins.find(l => l.id === where.value)
    void decide('save', where.value ? { item: where.value } : {}, !!login?.reprompt)
  }
  main.replaceChildren(h('section', { class: 'passkey-body' },
    h('h1', {}, t('passkeySaveTitle', site)),
    h('p', { class: 'muted' }, t('passkeySaveHelp', hostOf(v.origin))),
    v.userName ? h('p', { class: 'passkey-account' }, icon('user'), h('strong', {}, v.userName)) : null,
    // As an authenticator that already holds one of the site's passkeys does: once the person has seen it,
    // the site is told so (InvalidStateError), and may say the passkey is set up already.
    v.excluded
      ? h('div', { class: 'passkey-save' },
        h('p', { class: 'note warn' }, t('passkeyExcluded')),
        h('div', { class: 'actions' }, h('button', { type: 'button', class: 'button primary', onclick: () => void decide('exists') }, t('passkeyExcludedOk'))))
      : h('div', { class: 'passkey-save' },
        h('label', { class: 'field', for: 'where' }, h('span', {}, t('passkeyWhere')), where),
        h('div', { class: 'actions' }, h('button', { type: 'button', class: 'button primary', onclick: save }, t('passkeySave')))),
    footer()))
  main.querySelector<HTMLElement>('button.primary, button')?.focus()
}

function renderGone(): void {
  main.replaceChildren(h('section', { class: 'passkey-body' },
    h('p', {}, t('passkeyGone')),
    h('div', { class: 'actions' }, h('button', { type: 'button', class: 'button', onclick: () => window.close() }, t('offerClose')))))
}

async function start(): Promise<void> {
  main.replaceChildren(h('p', { class: 'empty' }, t('loading')))
  const r = await ask<PasskeyView>({ type: 'passkeyPending', request })
  if (!r.ok) {
    renderGone()
    return
  }
  document.getElementById('host')!.textContent = hostOf(r.value.origin)
  if (r.value.kind === 'get') renderGet(r.value)
  else renderCreate(r.value)
}

localise()
document.getElementById('brand')!.prepend(icon('mark', 'mark'))
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') void decide('cancel')
})
void start()
