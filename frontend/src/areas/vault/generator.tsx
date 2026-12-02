// The generator's parts that the Generator page and the item form share: usernames (a random word, a
// plus-addressed or a catch-all email, as Bitwarden's), and the history of what was generated, which
// stays in this browser tab.
import { useEffect, useState } from 'react'
import { Icon } from '../../icons'
import { errorText } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { Field, Modal, copyText } from '../../ui'
import { defaultUsernameOptions, generateUsername, historyLength, rememberGenerated, usernameKinds, useGeneratorHistory } from './shared'
import type { GeneratedKind, UsernameOptions } from './shared'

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
// asked.
export function useUsername(o: UsernameOptions): { out: { value: string; bits: number } | null; problem: string; again: () => void } {
  const [out, setOut] = useState<{ value: string; bits: number } | null>(null)
  const [problem, setProblem] = useState('')
  const [round, setRound] = useState(0)
  useEffect(() => {
    let live = true
    const id = window.setTimeout(() => {
      generateUsername(o).then(
        g => { if (live) { setOut(g); setProblem('') } },
        err => { if (live) { setOut(null); setProblem(errorText(err)) } },
      )
    }, 250)
    return () => { live = false; window.clearTimeout(id) }
  }, [o, round])
  return { out, problem, again: () => setRound(n => n + 1) }
}

export function UsernameOptionsForm({ o, onChange, idPrefix = 'gen' }: { o: UsernameOptions; onChange: (o: UsernameOptions) => void; idPrefix?: string }) {
  const { t } = useI18n()
  const kind = usernameKinds.find(k => k.kind === o.kind) ?? usernameKinds[0]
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
    </div>
  )
}

// UsernameGeneratorInline makes a username beside the item form's username field.
export function UsernameGeneratorInline({ onUse }: { onUse: (value: string) => void }) {
  const { t } = useI18n()
  const [o, setO] = useUsernameOptions()
  const { out, problem, again } = useUsername(o)
  return (
    <div className="vault-generator-inline">
      <div className="vault-generated">
        <span className="mono">{out?.value ?? (problem || t('Fill in the options below.'))}</span>
        <button type="button" className="icon-button" aria-label={t('Generate again')} title={t('Generate again')} onClick={again}>
          <Icon name="refresh-cw" size="xs" />
        </button>
      </div>
      <UsernameOptionsForm o={o} onChange={setO} idPrefix="inline" />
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
                <span className="mono">{x.value}</span>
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
