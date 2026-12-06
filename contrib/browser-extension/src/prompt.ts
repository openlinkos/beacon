// Asking the person for their Beacon password, in the extension's own pages (the popup and the passkey
// window), never in a web page: once for an item that asks for it every time, and again when Beacon wants
// a recent sign-in.

import { t } from './i18n'
import { ask, h } from './ui'
import type { Reply } from './types'

// sheet shows a dialog over the page, built by build, which closes it.
export function sheet(build: (close: () => void) => HTMLElement): void {
  const layer = h('div', { class: 'sheet' })
  const close = () => layer.remove()
  layer.append(build(close))
  document.body.append(layer)
  layer.querySelector<HTMLElement>('input, button.primary')?.focus()
}

// askPassword asks for the password; null: the person cancelled.
export function askPassword(reason: 'reauth' | 'reprompt', problem = ''): Promise<string | null> {
  return new Promise(resolve => {
    sheet(close => {
      const input = h('input', { type: 'password', id: 'password', autocomplete: 'current-password', required: true })
      const done = (v: string | null) => { close(); resolve(v) }
      return h('form', {
        class: 'dialog', onsubmit: (e: Event) => { e.preventDefault(); if (input.value) done(input.value) },
      },
      h('h2', {}, t('passwordTitle')),
      h('p', { class: 'muted' }, t(reason === 'reauth' ? 'passwordReauth' : 'passwordReprompt')),
      h('label', { class: 'field', for: 'password' }, h('span', {}, t('password')), input),
      problem ? h('p', { class: 'error', role: 'alert' }, problem) : null,
      h('div', { class: 'actions' },
        h('button', { type: 'button', class: 'button', onclick: () => done(null) }, t('cancel')),
        h('button', { type: 'submit', class: 'button primary' }, t('continue'))))
    })
  })
}

// verify takes the password again for a recent sign-in; false: the person cancelled.
export async function verify(): Promise<boolean> {
  let problem = ''
  for (;;) {
    const p = await askPassword('reauth', problem)
    if (p === null) return false
    const r = await ask({ type: 'verify', password: p })
    if (r.ok) return true
    if (r.code !== 'vault.password_wrong') throw r
    problem = t('passwordWrong')
  }
}

// withPassword runs attempt, asking for the password first for a reprompt item, and again when Beacon
// wants a recent sign-in (then verifying it) or says the password was wrong. null: the person cancelled.
// Any other refusal is thrown as its Reply.
export async function withPassword<T>(item: { reprompt: boolean }, attempt: (password?: string) => Promise<Reply<T>>): Promise<T | null> {
  let password: string | undefined
  if (item.reprompt) {
    const p = await askPassword('reprompt')
    if (p === null) return null
    password = p
  }
  for (let tries = 0; tries < 5; tries++) {
    const r = await attempt(password)
    if (r.ok) return r.value
    if (r.code === 'vault.reauth_required') {
      if (!(await verify())) return null
      continue
    }
    if (r.code === 'vault.password_wrong' && item.reprompt) {
      const p = await askPassword('reprompt', t('passwordWrong'))
      if (p === null) return null
      password = p
      continue
    }
    throw r
  }
  return null
}
