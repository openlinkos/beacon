// The options page: Beacon's address, connecting and disconnecting this browser, the icon in login fields
// and the keyboard shortcuts.

import { errorText, localise, t } from './i18n'
import { inlineOrigins, normaliseOrigin, originPattern } from './origin'
import { ask, h, icon, toast } from './ui'
import type { State } from './types'

const body = document.getElementById('connection-body')!
const inline = document.getElementById('inline') as HTMLInputElement
let current: State | undefined

function date(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleDateString(chrome.i18n.getUILanguage(), { year: 'numeric', month: 'long', day: 'numeric' })
}

function render(st: State): void {
  current = st
  inline.checked = st.inlineIcon
  if (st.connected) {
    const who = st.user ? (st.user.display_name && st.user.display_name !== st.user.username ? `${st.user.display_name} (${st.user.username})` : st.user.username) : ''
    body.replaceChildren(
      h('div', { class: 'status' },
        h('span', { class: 'dot', 'data-tone': 'ok', 'aria-hidden': 'true' }),
        h('div', {},
          h('strong', {}, t('connectedTo', st.origin)),
          who ? h('p', {}, t('connectedAs', who)) : null,
          st.device ? h('p', { class: 'muted' }, t('deviceName', st.device.name)) : null,
          st.device ? h('p', { class: 'muted' }, t('expiresOn', date(st.device.expires))) : null)),
      h('div', { class: 'actions start' },
        h('button', { type: 'button', class: 'button danger', id: 'disconnect', onclick: () => void disconnect() }, t('disconnect'))))
    return
  }
  const input = h('input', { id: 'address', type: 'url', inputmode: 'url', autocomplete: 'url', spellcheck: 'false', placeholder: 'https://beacon.example.com', value: st.origin, required: true })
  const problem = h('p', { class: 'error', role: 'alert', hidden: true })
  const showProblem = (text: string) => {
    problem.textContent = text
    problem.hidden = false
  }
  const form = h('form', { class: 'connect-form', onsubmit: (e: Event) => { e.preventDefault(); void connect(input.value, showProblem) } },
    h('label', { class: 'field', for: 'address' }, h('span', {}, t('address')), input, h('small', { class: 'muted' }, t('addressHelp'))),
    problem,
    h('div', { class: 'actions start' },
      h('button', { type: 'submit', class: 'button primary', id: 'connect' }, t('connect')),
      st.connecting ? h('button', { type: 'button', class: 'button', onclick: () => void ask({ type: 'cancelConnect' }) }, t('cancel')) : null))
  body.replaceChildren(form)
  if (st.connecting) body.prepend(h('p', { class: 'note', role: 'status' }, t('connecting')))
  if (st.connectError) showProblem(st.connectError === 'access_denied' ? t('connectRefused') : t('connectFailed', errorText(st.connectError)))
}

async function connect(address: string, showProblem: (text: string) => void): Promise<void> {
  const origin = normaliseOrigin(address)
  if (!origin) {
    showProblem(t('addressInvalid'))
    return
  }
  // The permission is asked for first, while the click still counts as the person's.
  const granted = await chrome.permissions.request({ origins: [originPattern(origin)] })
  if (!granted) {
    showProblem(t('errNoPermission', origin))
    return
  }
  const r = await ask({ type: 'connect', origin })
  if (!r.ok) showProblem(t('connectFailed', errorText(r.code, r.error)))
  await load()
}

async function disconnect(): Promise<void> {
  await ask({ type: 'disconnect' })
  toast(t('disconnected'))
  await load()
}

inline.addEventListener('change', () => void (async () => {
  if (inline.checked) {
    const granted = await chrome.permissions.request({ origins: inlineOrigins })
    if (!granted) {
      inline.checked = false
      return
    }
    await ask({ type: 'setInline', on: true })
    return
  }
  await ask({ type: 'setInline', on: false })
  await chrome.permissions.remove({ origins: inlineOrigins }).catch(() => false)
  // Taking every site back may take Beacon's own address with it: ask for that one again.
  if (current?.origin && !(await chrome.permissions.contains({ origins: [originPattern(current.origin)] }))) {
    await chrome.permissions.request({ origins: [originPattern(current.origin)] }).catch(() => false)
  }
})())

async function shortcuts(): Promise<void> {
  const list = document.getElementById('shortcuts')!
  const names: Record<string, string> = { _execute_action: t('shortcutOpen'), 'fill-login': t('shortcutFill') }
  const all = await chrome.commands.getAll()
  list.replaceChildren(...all.filter(c => c.name && names[c.name]).flatMap(c => [
    h('dt', {}, names[c.name!]),
    h('dd', {}, c.shortcut ? h('kbd', {}, c.shortcut) : h('span', { class: 'muted' }, t('shortcutNone'))),
  ]))
}

async function load(): Promise<void> {
  const r = await ask<State>({ type: 'state' })
  if (r.ok) render(r.value)
}

localise()
document.getElementById('brand')!.prepend(icon('mark', 'mark large'))
chrome.runtime.onMessage.addListener(msg => {
  if ((msg as { type?: string }).type === 'changed') void load()
})
void load().then(async () => {
  if (current?.connected) {
    const r = await ask<State>({ type: 'refresh' })
    if (r.ok) render(r.value)
  }
})
void shortcuts()
