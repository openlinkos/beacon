// The generator's parts that the Generator page and the item form share: usernames (a random word, a
// plus-addressed or a catch-all email, or an alias from the person's email forwarding service, as
// Bitwarden's), the forwarding services' API tokens, and the history of what was generated, which stays
// in this browser tab.
import { useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { leave } from '../../lib/panels'
import { Card, DataTable, Dialog, EmptyState, Field, Fold, Mark, SecretInput, copyText, toast } from '../../ui'
import { FirstClick, StatePill, ColouredPassword, defaultUsernameOptions, generateUsername, rememberGenerated, strengthOf, usePassword, usernameKinds, useGeneratorHistory } from './shared'
import type { Forwarder, GeneratedEntry, GeneratedKind, UsernameOptions, VaultPreferences } from './shared'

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
  const own = useResource<VaultPreferences>(forwarders || o.kind !== 'forwarded' ? null : '/vault/preferences')
  const services = forwarders ?? own.data?.forwarders ?? []
  const chosen = services.find(f => f.service === o.forwarder)
  return (
    <div className="vault-generator-options">
      <Field label={t('Type')} htmlFor={idPrefix + '-username-kind'}>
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
            help={chosen && !chosen.token_set ? t('Save a token for {name} on the Generator page first', { name: chosen.name }) : undefined}>
            <select id={idPrefix + '-username-forwarder'} value={o.forwarder} onChange={e => onChange({ ...o, forwarder: e.target.value })}>
              <option value="">{t('Choose a service')}</option>
              {services.map(f => <option key={f.service} value={f.service}>{f.token_set ? f.name : t('{name} (no token)', { name: f.name })}</option>)}
            </select>
          </Field>
          {onWebsite && (
            <Field label={t('Website')} htmlFor={idPrefix + '-username-website'}>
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

// Strength is how hard what was made is to guess: a line filled as far as its bits reach, and a word under it, with
// what can be done beside them. A username has none, only the line.
export function Strength({ bits, children }: { bits?: number; children: ReactNode }) {
  const { t } = useI18n()
  const words = bits === undefined ? null : strengthOf(bits)
  return (
    <div className="vault-strength" data-tone={words?.tone}>
      <i aria-hidden="true"><b style={{ width: Math.min(100, Math.round((bits ?? 0) / 1.28)) + '%' }} /></i>
      {words && <><span className={'pill-status ' + words.tone}>{t(words.label)}</span><small>{t('{bits} bits', { bits: bits! })}</small></>}
      <span className="vault-strength-end">{children}</span>
    </div>
  )
}

// ForwarderSettings lists the email forwarding services; a row opens the dialog that saves the person's API token
// for it in their vault preferences. Beacon keeps each sealed and never shows it again, only whether one is saved.
export function ForwarderSettings({ preferences }: { preferences: ReturnType<typeof useResource<VaultPreferences>> }) {
  const { t } = useI18n()
  const [editing, setEditing] = useState<Forwarder | null>(null)
  return (
    <>
      <h2>{t('Forwarding services')}</h2>
      <DataTable label={t('Forwarding services')} rows={preferences.data?.forwarders} loading={preferences.loading} error={preferences.error && errorText(preferences.error)}
        rowKey={f => f.service} search={false} pageSize={0} onRowClick={setEditing}
        columns={[
          { key: 'name', header: t('Service'), primary: true, render: f => <span className="vault-name"><Mark icon="mail" size="sm" quiet /><span className="vault-name-text"><strong>{f.name}</strong>{f.domain && <small>{f.domain}</small>}</span></span> },
          { key: 'token_set', header: t('API token'), value: f => (f.token_set ? 0 : 1), render: f => <StatePill tone={f.token_set ? 'success' : 'neutral'}>{f.token_set ? t('Token saved') : t('No token')}</StatePill> },
        ]} />
      {editing && <ForwarderDialog key={editing.service} service={editing} onClose={() => setEditing(null)} onSaved={p => { preferences.setData(p); setEditing(null) }} />}
    </>
  )
}

function ForwarderDialog({ service: f, onClose, onSaved }: { service: Forwarder; onClose: () => void; onSaved: (p: VaultPreferences) => void }) {
  const { t } = useI18n()
  const [token, setToken] = useState('')
  const [domain, setDomain] = useState(f.domain ?? '')
  const [problem, setProblem] = useState('')
  const [busy, setBusy] = useState(false)
  const [unlock, passwordDialog] = usePassword()

  async function save(body: { token: string; domain?: string } | null) {
    setBusy(true)
    setProblem('')
    try {
      const out = await unlock(() => api.patch<VaultPreferences>('/vault/preferences', { forwarders: { [f.service]: body } }))
      if (!out) return setBusy(false)
      toast(body ? t('API token saved') : t('API token removed'))
      onSaved(out)
    } catch (err) {
      setBusy(false) // not after a success: the form stays shut until it is gone
      setProblem(errorText(err))
    }
  }
  const submit = (e: FormEvent) => { e.preventDefault(); void save({ token: token.trim(), ...(f.needs_domain ? { domain: domain.trim() } : {}) }) }

  return (
    <Dialog title={f.name} onClose={onClose}
      footer={(
        <>
          {f.token_set && <button type="button" className="button danger dialog-foot-start" disabled={busy} onClick={() => void save(null)}>{t('Remove token')}</button>}
          <button type="button" className="button" disabled={busy} onClick={() => leave(onClose)}>{t('Cancel')}</button>
          <button type="submit" form="vault-forwarder-form" className="button primary" disabled={busy || !token.trim() || (!!f.needs_domain && !domain.trim())}>{t('Save')}</button>
        </>
      )}>
      <FirstClick />
      <form id="vault-forwarder-form" className="ws-form" onSubmit={submit}>
        <Field label={f.token_set ? t('New API token') : t('API token')} htmlFor="fwd-token">
          <SecretInput id="fwd-token" value={token} onChange={setToken} />
        </Field>
        {f.needs_domain && (
          <Field label={t('Domain')} htmlFor="fwd-domain">
            <input id="fwd-domain" spellCheck={false} placeholder="example.com" value={domain} onChange={e => setDomain(e.target.value)} />
          </Field>
        )}
        {problem && <p className="operation-error" role="alert">{problem}</p>}
      </form>
      {passwordDialog}
    </Dialog>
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
      <output className="vault-result" data-empty={out ? undefined : 'true'}>{out?.value ?? (problem || (o.kind === 'forwarded' ? t('No alias yet') : t('Fill in the options below.')))}</output>
      <Strength>
        <button type="button" className="button btn-sm icon-only" aria-label={t('Generate again')} title={t('Generate again')} disabled={busy} onClick={again}>
          <Icon name="refresh-cw" size="xs" />
        </button>
        <button type="button" className="button btn-sm" disabled={!out}
          onClick={() => { if (out) { rememberGenerated(out.value, 'username'); onUse(out.value) } }}>{t('Use this username')}</button>
      </Strength>
      <UsernameOptionsForm o={o} onChange={setO} idPrefix="inline" onCreate={again} creating={busy} />
      <GeneratorHistory />
    </div>
  )
}

const kindLabels: Record<GeneratedKind, string> = { password: msg('Password'), passphrase: msg('Passphrase'), username: msg('Username') }

// HistoryList is what was copied or used from the generator in this tab, newest first.
function HistoryList({ list }: { list: GeneratedEntry[] }) {
  const { t, format } = useI18n()
  return (
    <ul className="vault-generated-history">
      {list.map(x => (
        <li key={x.at + x.value}>
          <span className="mono">{x.kind === 'username' ? x.value : <ColouredPassword value={x.value} />}</span>
          <small className="muted-text">{t(kindLabels[x.kind])} · <time dateTime={x.at} title={format.dateTime(x.at)}>{format.relative(x.at)}</time></small>
          <button type="button" className="icon-button" aria-label={t('Copy')} title={t('Copy')}
            onClick={() => void copyText(x.value, t('Copied for 30 seconds'), true)}>
            <Icon name="copy" size="xs" />
          </button>
        </li>
      ))}
    </ul>
  )
}

// GeneratorHistoryCard is the history on the Generator page, GeneratorHistory in the item's form.
export function GeneratorHistoryCard() {
  const { t } = useI18n()
  const [list, clear] = useGeneratorHistory()
  return (
    <Card title={t('Generator history')} actions={list.length > 0 && <button type="button" className="button btn-sm" onClick={clear}>{t('Clear history')}</button>}>
      {list.length === 0 ? <EmptyState icon="history" title={t('No history')} /> : <HistoryList list={list} />}
    </Card>
  )
}

export function GeneratorHistory() {
  const { t } = useI18n()
  const [list] = useGeneratorHistory()
  return list.length > 0 && <Fold title={t('Generator history')} count={list.length}><HistoryList list={list} /></Fold>
}
