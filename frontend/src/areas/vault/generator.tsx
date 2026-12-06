// The generator's parts that the Generator page and the item form share: usernames (a random word, a
// plus-addressed or a catch-all email, or an alias from the person's email forwarding service, as
// Bitwarden's), the forwarding services' API tokens, and the history of what was generated, which stays
// in this browser tab.
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Field, Modal, Tag, copyText, toast } from '../../ui'
import { ColouredPassword, defaultUsernameOptions, generateUsername, historyLength, rememberGenerated, usePassword, usernameKinds, useGeneratorHistory } from './shared'
import type { Forwarder, GeneratedKind, UsernameOptions, VaultPreferences } from './shared'

const optionsKey = 'beacon.vault.username-options'

// useUsernameOptions keeps the username options between visits (in this browser), as Bitwarden does:
// the kind, and the address or domain to make them at.
export function useUsernameOptions(): [UsernameOptions, (o: UsernameOptions) => void] {
  const [o, setO] = useState<UsernameOptions>(() => {
    try {
      return { ...defaultUsernameOptions, ...(JSON.parse(localStorage.getItem(optionsKey) ?? '{}') as Partial<UsernameOptions>) }
    } catch {
      return defaultUsernameOptions
    }
  })
  const save = (next: UsernameOptions) => {
    setO(next)
    try {
      localStorage.setItem(optionsKey, JSON.stringify(next))
    } catch {
      // not kept; the options still apply now
    }
  }
  return [o, save]
}

// useUsername makes a username for o, again whenever o changes (a moment after typing stops) or when
// asked. A forwarded alias is made at the person's service, so only when asked (again), for website.
export function useUsername(o: UsernameOptions, website = ''): { out: { value: string; bits: number } | null; problem: string; again: () => void; busy: boolean } {
  const [out, setOut] = useState<{ value: string; bits: number } | null>(null)
  const [problem, setProblem] = useState('')
  const [round, setRound] = useState(0)
  const [busy, setBusy] = useState(false)
  const manual = o.kind === 'forwarded'
  useEffect(() => {
    let live = true
    if (manual) {
      setOut(null)
      setProblem('')
      return
    }
    const id = window.setTimeout(() => {
      generateUsername(o).then(
        g => { if (live) { setOut(g); setProblem('') } },
        err => { if (live) { setOut(null); setProblem(errorText(err)) } },
      )
    }, 250)
    return () => { live = false; window.clearTimeout(id) }
  }, [o, round, manual])
  function again() {
    if (!manual) {
      setRound(n => n + 1)
      return
    }
    setBusy(true)
    setProblem('')
    generateUsername(o, website).then(
      g => setOut(g),
      err => { setOut(null); setProblem(errorText(err)) },
    ).finally(() => setBusy(false))
  }
  return { out, problem, again, busy }
}

// UsernameOptionsForm is the username generator's options. For a forwarded alias it lists the services
// (forwarders, or the person's own preferences when not given), the website the alias is for when
// onWebsite is given, and a button to make one (onCreate).
export function UsernameOptionsForm({ o, onChange, idPrefix = 'gen', forwarders, website, onWebsite, onCreate, creating }: {
  o: UsernameOptions; onChange: (o: UsernameOptions) => void; idPrefix?: string
  forwarders?: Forwarder[]; website?: string; onWebsite?: (v: string) => void; onCreate?: () => void; creating?: boolean
}) {
  const { t } = useI18n()
  const kind = usernameKinds.find(k => k.kind === o.kind) ?? usernameKinds[0]
  const own = useResource<VaultPreferences>(forwarders || o.kind !== 'forwarded' ? null : '/vault/preferences')
  const services = forwarders ?? own.data?.forwarders ?? []
  const chosen = services.find(f => f.service === o.forwarder)
  return (
    <div className="vault-generator-options">
      <Field label={t('Type')} htmlFor={idPrefix + '-username-kind'} help={t(kind.help)}>
        <select id={idPrefix + '-username-kind'} value={o.kind} onChange={e => onChange({ ...o, kind: e.target.value as UsernameOptions['kind'] })}>
          {usernameKinds.map(k => <option key={k.kind} value={k.kind}>{t(k.label)}</option>)}
        </select>
      </Field>
      {o.kind === 'word' && (
        <div className="vault-generator-checks">
          <label className="checkbox-row"><input type="checkbox" checked={o.capitalise} onChange={e => onChange({ ...o, capitalise: e.target.checked })} /><span>{t('Capitalise')}</span></label>
          <label className="checkbox-row"><input type="checkbox" checked={o.number} onChange={e => onChange({ ...o, number: e.target.checked })} /><span>{t('Add a number')}</span></label>
        </div>
      )}
      {o.kind === 'plus_email' && (
        <Field label={t('Email address')} htmlFor={idPrefix + '-username-email'}>
          <input id={idPrefix + '-username-email'} type="email" autoComplete="email" spellCheck={false} placeholder="name@example.com" value={o.email}
            onChange={e => onChange({ ...o, email: e.target.value })} />
        </Field>
      )}
      {o.kind === 'catch_all' && (
        <Field label={t('Domain')} htmlFor={idPrefix + '-username-domain'}>
          <input id={idPrefix + '-username-domain'} spellCheck={false} placeholder="example.com" value={o.domain}
            onChange={e => onChange({ ...o, domain: e.target.value })} />
        </Field>
      )}
      {o.kind === 'forwarded' && (
        <>
          <Field label={t('Service')} htmlFor={idPrefix + '-username-forwarder'}
            help={chosen && !chosen.token_set ? t('No API token is saved for {name} yet: save one under Forwarding services on the Generator page.', { name: chosen.name }) : undefined}>
            <select id={idPrefix + '-username-forwarder'} value={o.forwarder} onChange={e => onChange({ ...o, forwarder: e.target.value })}>
              <option value="">{t('Choose a service')}</option>
              {services.map(f => <option key={f.service} value={f.service}>{f.token_set ? f.name : t('{name} (no token)', { name: f.name })}</option>)}
            </select>
          </Field>
          {onWebsite && (
            <Field label={t('Website')} htmlFor={idPrefix + '-username-website'} help={t('The site the alias is for, written in its description at the service.')}>
              <input id={idPrefix + '-username-website'} spellCheck={false} placeholder="https://example.com" value={website ?? ''} onChange={e => onWebsite(e.target.value)} />
            </Field>
          )}
          {onCreate && (
            <div className="form-actions">
              <button type="button" className="button" disabled={creating || !chosen?.token_set} onClick={onCreate}>
                <Icon name="wand" size="xs" /><span>{t('Create an alias')}</span>
              </button>
            </div>
          )}
        </>
      )}
    </div>
  )
}

// ForwarderSettings saves the person's API tokens for the email forwarding services in their vault
// preferences. Beacon keeps each sealed and never shows it again, only whether one is saved.
export function ForwarderSettings({ preferences }: { preferences: ReturnType<typeof useResource<VaultPreferences>> }) {
  const { t } = useI18n()
  const [editing, setEditing] = useState<string | null>(null)
  const [token, setToken] = useState('')
  const [domain, setDomain] = useState('')
  const [busy, setBusy] = useState(false)
  const [unlock, passwordDialog] = usePassword()
  const list = preferences.data?.forwarders ?? []

  async function save(service: string, body: { token: string; domain?: string } | null, e?: FormEvent) {
    e?.preventDefault()
    setBusy(true)
    try {
      const out = await unlock(() => api.patch<VaultPreferences>('/vault/preferences', { forwarders: { [service]: body } }))
      if (out) {
        preferences.setData(out)
        setEditing(null)
        setToken('')
        toast(body ? t('API token saved') : t('API token removed'))
      }
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="panel panel-pad vault-forwarders">
      <h2>{t('Forwarding services')}</h2>
      <p className="muted-text">{t('Your API token for each service, kept sealed in your vault preferences. Beacon\'s server uses it only to ask the service for a new alias, and never shows it again.')}</p>
      {preferences.error && <p className="operation-error">{errorText(preferences.error)}</p>}
      <ul className="vault-forwarder-list">
        {list.map(f => (
          <li key={f.service}>
            <div className="vault-forwarder-head">
              <strong>{f.name}</strong>
              {f.token_set ? <Tag name={t('Token saved')} value={f.domain} /> : <span className="muted-text">{t('No token')}</span>}
              <span className="vault-domain-actions">
                <button type="button" className="button btn-sm" disabled={busy} onClick={() => { setEditing(f.service); setToken(''); setDomain(f.domain ?? '') }}>
                  {f.token_set ? t('Replace') : t('Add a token')}
                </button>
                {f.token_set && <button type="button" className="button btn-sm" disabled={busy} onClick={() => void save(f.service, null)}>{t('Remove')}</button>}
              </span>
            </div>
            {editing === f.service && (
              <form className="ws-form" onSubmit={e => void save(f.service, { token: token.trim(), ...(f.needs_domain ? { domain: domain.trim() } : {}) }, e)}>
                <div className="form-row">
                  <Field label={t('API token')} htmlFor={'fwd-token-' + f.service}>
                    <input id={'fwd-token-' + f.service} type="password" autoComplete="off" spellCheck={false} value={token} onChange={e => setToken(e.target.value)} />
                  </Field>
                  {f.needs_domain && (
                    <Field label={t('Domain')} htmlFor={'fwd-domain-' + f.service} help={t('The domain the service makes your addresses at.')}>
                      <input id={'fwd-domain-' + f.service} spellCheck={false} placeholder="example.com" value={domain} onChange={e => setDomain(e.target.value)} />
                    </Field>
                  )}
                </div>
                <div className="form-actions">
                  <button type="button" className="button" onClick={() => setEditing(null)}>{t('Cancel')}</button>
                  <button type="submit" className="button primary" disabled={busy || !token.trim() || (!!f.needs_domain && !domain.trim())}>{t('Save')}</button>
                </div>
              </form>
            )}
          </li>
        ))}
      </ul>
      {passwordDialog}
    </section>
  )
}

// UsernameGeneratorInline makes a username beside the item form's username field; a forwarded alias is
// for website, the login's first address.
export function UsernameGeneratorInline({ onUse, website = '' }: { onUse: (value: string) => void; website?: string }) {
  const { t } = useI18n()
  const [o, setO] = useUsernameOptions()
  const { out, problem, again, busy } = useUsername(o, website)
  return (
    <div className="vault-generator-inline">
      <div className="vault-generated">
        <span className="mono">{out?.value ?? (problem || (o.kind === 'forwarded' ? t('Create an alias: each one is made at your service.') : t('Fill in the options below.')))}</span>
        <button type="button" className="icon-button" aria-label={t('Generate again')} title={t('Generate again')} disabled={busy} onClick={again}>
          <Icon name="refresh-cw" size="xs" />
        </button>
      </div>
      <UsernameOptionsForm o={o} onChange={setO} idPrefix="inline" onCreate={again} creating={busy} />
      <div className="vault-generated-foot">
        <HistoryButton />
        <button type="button" className="button primary btn-sm" disabled={!out}
          onClick={() => { if (out) { rememberGenerated(out.value, 'username'); onUse(out.value) } }}>{t('Use this username')}</button>
      </div>
    </div>
  )
}

const kindLabels: Record<GeneratedKind, string> = { password: msg('Password'), passphrase: msg('Passphrase'), username: msg('Username') }

// GeneratorHistory lists what was copied or used from the generator in this tab, newest first.
export function GeneratorHistory({ bare = false }: { bare?: boolean }) {
  const { t, format } = useI18n()
  const [list, clear] = useGeneratorHistory()
  const body = (
    <>
      <p className="muted-text">{t('The last {count} values you copied or used, kept only in this browser tab and never sent to Beacon. Closing the tab clears them.', { count: historyLength })}</p>
      {list.length === 0
        ? <p className="muted-text vault-history-empty">{t('Nothing copied or used yet.')}</p>
        : (
          <ul className="vault-generated-history">
            {list.map(x => (
              <li key={x.at + x.value}>
                <span className="mono">{x.kind === 'username' ? x.value : <ColouredPassword value={x.value} />}</span>
                <small className="muted-text">{t(kindLabels[x.kind])} · <time dateTime={x.at} title={format.dateTime(x.at)}>{format.relative(x.at)}</time></small>
                <button type="button" className="icon-button" aria-label={t('Copy')} title={t('Copy')}
                  onClick={() => void copyText(x.value, t('Copied; the clipboard clears in 30 seconds'), true)}>
                  <Icon name="copy" size="xs" />
                </button>
              </li>
            ))}
          </ul>
        )}
      <div className="form-actions">
        <button type="button" className="button btn-sm" disabled={list.length === 0} onClick={clear}>
          <Icon name="trash" size="xs" /><span>{t('Clear history')}</span>
        </button>
      </div>
    </>
  )
  if (bare) return body
  return (
    <section className="panel panel-pad vault-generator-history" aria-label={t('Generator history')}>
      <h2>{t('Generator history')}</h2>
      {body}
    </section>
  )
}

// HistoryButton opens the generator's history from the item form.
export function HistoryButton() {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  return (
    <>
      <button type="button" className="button btn-sm" onClick={() => setOpen(true)}>
        <Icon name="history" size="xs" /><span>{t('History')}</span>
      </button>
      {open && (
        <Modal open title={t('Generator history')} onClose={() => setOpen(false)}
          footer={<button type="button" className="button" onClick={() => setOpen(false)}>{t('Close')}</button>}>
          <GeneratorHistory bare />
        </Modal>
      )}
    </>
  )
}
