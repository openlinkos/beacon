// Sharing a live terminal session, as JumpServer shares one: its own person, or a person who may end it,
// shares it with someone (an account) or makes a link any signed-in person may use, to watch or to watch
// and type, for 10 minutes to 24 hours and never beyond the session. Who joins must be able to see the
// session themselves, and types only when their own access rules give them a shell on the machine: a
// share widens nobody's access. ShareControls is the Share button with its dialog and the list of who is
// in the session with its shares; SharedWithMe lists the sessions shared with the person signed in; and
// JoinSessionPage is a shared session joined.
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { fullURL, href, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { useTerminalPrefs } from '../../lib/terminal-prefs'
import { Field, Modal, PageHeader, Tag, Terminal, copyText, toast, useConfirm } from '../../ui'
import type { TerminalEvent, TerminalPerson } from '../../ui'
import { enc } from './types'
import type { Participant, SessionShare, ShareMode } from './types'

type T = I18n['t']

// cappedText says why someone only watches though the share lets them type: their own access.
export function cappedText(t: T, code: string | undefined, yours: boolean): string {
  switch (code) {
    case 'access.denied':
      return yours ? t('The access rules do not give you a shell on this machine as this account') : t('Their access rules give them no shell on this machine as this account.')
    case 'machine.forbidden':
      return yours ? t('This machine is outside your machine access') : t('This machine is outside their machine access.')
    case 'ssh.paused':
      return t('Access to machines is paused')
  }
  return ''
}

export function modeText(t: T, mode: ShareMode | string): string {
  return mode === 'type' ? t('Watch and type') : t('Watch')
}

// useMayShare reports whether the person signed in may share a live session: theirs, or any they may end.
export function useMayShare(s?: { live?: boolean; pty?: boolean; kind?: string; principal?: string }): boolean {
  const me = useMe()
  const writer = useCan('machines:write')
  if (!s || !s.live || !s.pty || (s.kind !== 'shell' && s.kind !== 'exec') || me.kind !== 'person') return false
  return writer || s.principal === 'user:' + me.username
}

const expiries = [10, 30, 60, 120, 240, 480, 1440]

// ShareDialog makes a share of session id: with a person, or a link, to watch or to type, until a time.
function ShareDialog({ id, owner, onClose, onShared }: { id: string; owner: string; onClose: () => void; onShared: () => void }) {
  const { t, format } = useI18n()
  const admin = useCan('accounts:write')
  const people = useResource<{ users: { username: string; display_name: string; disabled?: boolean }[] }>(admin ? '/users' : null)
  const me = useMe()
  const [link, setLink] = useState(false)
  const [person, setPerson] = useState('')
  const [mode, setMode] = useState<ShareMode>('watch')
  const [minutes, setMinutes] = useState(60)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [made, setMade] = useState<SessionShare | null>(null)
  const expiryText = (m: number) => (m < 60 ? t('{count} minutes', { count: m }) : m === 60 ? t('1 hour') : t('{count} hours', { count: m / 60 }))

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const sh = await api.post<SessionShare>('/sessions/' + enc(id) + '/shares', link ? { link: true, mode, minutes } : { person: person.trim(), mode, minutes })
      setMade(sh)
      onShared()
      if (!sh.link) toast(t('Shared with {person}', { person: sh.person ?? '' }))
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={t('Share this live session')} onClose={onClose}
      footer={made
        ? <>
          {made.link && made.url && <button type="button" className="button" onClick={() => void copyText(fullURL(made.url!), t('Link copied.'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>}
          <button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>
        </>
        : <>
          <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
          <button type="submit" form="share-session" className="button primary" disabled={busy || (!link && !person.trim())}><Icon name="user-plus" size="xs" /><span>{t('Share')}</span></button>
        </>}>
      {made
        ? <div className="share-made">
          {made.link
            ? <>
              <p>{t('Anyone signed in to Beacon who opens this link joins the session, as far as their own access allows. It works until {when}, until you end it, or until the session ends.', { when: format.dateTime(made.expires) })}</p>
              <input className="mono-input" readOnly value={made.url ? fullURL(made.url) : ''} onFocus={e => e.currentTarget.select()} aria-label={t('The link')} />
              <p className="muted-text">{t('Beacon shows the link only now; it keeps no copy it could show again.')}</p>
            </>
            : <p>{t('{person} finds the session under Shared with me on the Sessions page until {when}.', { person: made.person ?? '', when: format.dateTime(made.expires) })}</p>}
          {made.capped && <p className="operation-error" role="status">{t('{person} will only watch: {reason}', { person: made.person ?? '', reason: cappedText(t, made.capped, false) })}</p>}
        </div>
        : <form id="share-session" className="ws-form" onSubmit={submit}>
          <p className="muted-text">{t('Whoever joins sees the terminal from its current screen, and everyone in the session sees who joins and leaves. To type, they also need a shell of their own on this machine: a share never gives anyone more than their own access. The recording names who typed what.')}</p>
          <Field label={t('Share with')}>
            <div className="segmented-choice">
              <label><input type="radio" name="share-with" checked={!link} onChange={() => setLink(false)} /> {t('A person')}</label>
              <label><input type="radio" name="share-with" checked={link} onChange={() => setLink(true)} /> {t('A link anyone signed in can use')}</label>
            </div>
          </Field>
          {!link && (
            <Field label={t('Username')} htmlFor="share-person">
              <input id="share-person" list="share-people" value={person} autoFocus autoComplete="off" spellCheck={false} onChange={e => setPerson(e.target.value)} />
              <datalist id="share-people">
                {(people.data?.users ?? []).filter(p => !p.disabled && p.username !== me.username && 'user:' + p.username !== owner)
                  .map(p => <option key={p.username} value={p.username}>{p.display_name}</option>)}
              </datalist>
            </Field>
          )}
          <Field label={t('They may')}>
            <div className="segmented-choice">
              <label><input type="radio" name="share-mode" checked={mode === 'watch'} onChange={() => setMode('watch')} /> {t('Watch')}</label>
              <label><input type="radio" name="share-mode" checked={mode === 'type'} onChange={() => setMode('type')} /> {t('Watch and type')}</label>
            </div>
          </Field>
          <Field label={t('For')} htmlFor="share-expiry" help={t('Never beyond the session: the share ends with it.')}>
            <select id="share-expiry" value={minutes} onChange={e => setMinutes(Number(e.target.value))}>
              {expiries.map(m => <option key={m} value={m}>{expiryText(m)}</option>)}
            </select>
          </Field>
          {error && <p className="operation-error" role="alert">{error}</p>}
        </form>}
    </Modal>
  )
}

// SessionPeople is who is in a shared session and what it is shared with, in a popover: the session's
// own person, or a person who may end it, removes someone or ends a share.
function SessionPeople({ id, participants, refresh }: { id: string; participants: TerminalPerson[] | Participant[]; refresh: number }) {
  const { t, format } = useI18n()
  const [open, setOpen] = useState(false)
  const [data, setData] = useState<{ shares: SessionShare[]; participants: Participant[] } | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const root = useRef<HTMLDivElement>(null)
  const path = '/sessions/' + enc(id)
  async function load() {
    try {
      setData(await api.get<{ shares: SessionShare[]; participants: Participant[] }>(path + '/shares'))
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  useEffect(() => { if (open) void load() }, [open, refresh, participants.length])
  useEffect(() => {
    if (!open) return
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node) && !(e.target as Element).closest?.('dialog')) setOpen(false) }
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false) }
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('pointerdown', away)
      document.removeEventListener('keydown', esc)
    }
  }, [open])
  const people = (participants as TerminalPerson[])
  const shares = data?.shares ?? []
  return (
    <div className="menu" ref={root}>
      <button type="button" className="button btn-sm" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(o => !o)}
        title={t('Who is in this session')}>
        <Icon name="users" size="xs" /><span>{people.length > 0 ? t('{count} joined', { count: people.length }) : t('Shares')}</span>
      </button>
      {open && (
        <div className="menu-list share-popover" role="dialog" aria-label={t('Who is in this session')}>
          <h3>{t('In the session')}</h3>
          {people.length === 0 && <p className="muted-text">{t('Nobody has joined.')}</p>}
          <ul>
            {people.map(p => (
              <li key={p.id}>
                <Icon name="user" size="xs" />
                <span className="share-who"><strong>{p.name}</strong> <Tag name={modeText(t, p.mode)} />
                  {p.capped && <small className="muted-text">{cappedText(t, p.capped, false)}</small>}</span>
                <button type="button" className="button btn-sm danger" onClick={() => confirm({
                  title: t('Remove {name} from the session?', { name: p.name }),
                  consequence: t('Their place closes at once, and none of this session\'s shares lets them in again.'),
                  confirmLabel: t('Remove'),
                  run: async () => {
                    await api.del(path + '/participants/' + enc(p.name))
                    toast(t('{name} removed', { name: p.name }))
                    void load()
                  },
                })}>{t('Remove')}</button>
              </li>
            ))}
          </ul>
          <h3>{t('Shares')}</h3>
          {data && shares.length === 0 && <p className="muted-text">{t('Not shared.')}</p>}
          <ul>
            {shares.map(sh => (
              <li key={sh.id}>
                <Icon name={sh.link ? 'external-link' : 'user-plus'} size="xs" />
                <span className="share-who">{sh.link ? t('A link') : sh.person} <Tag name={modeText(t, sh.mode)} />
                  <small className="muted-text">{t('Until {when}', { when: format.dateTime(sh.expires) })}</small></span>
                <button type="button" className="button btn-sm" onClick={() => confirm({
                  title: t('End this share?'),
                  consequence: t('Whoever joined through it leaves the session at once.'),
                  confirmLabel: t('End share'),
                  run: async () => {
                    await api.del(path + '/shares/' + enc(sh.id))
                    toast(t('Share ended'))
                    void load()
                  },
                })}>{t('End share')}</button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {confirmDialog}
    </div>
  )
}

// ShareControls are the Share button and who is in the session, for whoever may share it.
export function ShareControls({ id, owner, participants, compact }: { id: string; owner: string; participants: TerminalPerson[] | Participant[]; compact?: boolean }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [refresh, setRefresh] = useState(0)
  return (
    <>
      <button type="button" className={'button' + (compact ? ' btn-sm' : '')} onClick={() => setOpen(true)}><Icon name="user-plus" size="xs" /><span>{t('Share')}</span></button>
      <SessionPeople id={id} participants={participants} refresh={refresh} />
      {open && <ShareDialog id={id} owner={owner} onClose={() => setOpen(false)} onShared={() => setRefresh(n => n + 1)} />}
    </>
  )
}

// SharedWithMe lists the live sessions shared with the person signed in, to join.
export function SharedWithMe() {
  const { t, format } = useI18n()
  const me = useMe()
  const shared = useResource<{ shares: SessionShare[] }>(me.kind === 'person' && me.features.ssh ? '/shared-sessions' : null, { interval: 15_000 })
  const list = shared.data?.shares ?? []
  if (list.length === 0) return null
  return (
    <section className="shared-with-me" aria-label={t('Shared with me')}>
      <h2>{t('Shared with me')}</h2>
      <ul>
        {list.map(sh => (
          <li key={sh.id}>
            <Icon name="terminal" size="xs" />
            <span className="share-who">
              <strong>{sh.machine}</strong>{sh.account && <small className="muted-text"> {sh.account}</small>}
              <span> · {t('{owner}\'s session, shared by {by}', { owner: sh.owner, by: sh.by })}</span>
              <Tag name={modeText(t, sh.capped ? 'watch' : sh.mode)} />
              <small className="muted-text">{t('Until {when}', { when: format.dateTime(sh.expires) })}</small>
              {sh.capped && <small className="muted-text">{t('You will only watch: {reason}', { reason: cappedText(t, sh.capped, true) })}</small>}
            </span>
            <a className="button btn-sm primary" href={href('/sessions/' + enc(sh.session) + '/join/' + enc(sh.id))}><Icon name="log-in" size="xs" /><span>{t('Join')}</span></a>
          </li>
        ))}
      </ul>
    </section>
  )
}

// joinErrorText says why joining a shared session failed.
function joinErrorText(t: T, e: TerminalEvent): string {
  switch (e.error?.code) {
    case 'session.share_not_found':
      return t('This share has ended, has expired, or was made for someone else.')
    case 'session.join_forbidden':
      return t('You may not join this session: you cannot see it yourself, or you were removed from it. A share does not widen anyone\'s access.')
    case 'session.not_live':
    case 'session.not_found':
      return t('The session is not open any more.')
    case 'bad_input':
      return t('This is your own session.')
  }
  return e.error?.text ?? ''
}

// JoinSessionPage is a live session someone shared, joined: its terminal from the current screen; what
// the person types reaches the machine when the share and their own access let them type.
export function JoinSessionPage({ id, share }: { id: string; share: string }) {
  const { t } = useI18n()
  const code = useQueryParam('code')
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const [prefs] = useTerminalPrefs()
  const s = event.session
  const you = event.you
  const join = { session: id, share, code: code || undefined }
  return (
    <div className="page-stack live-page">
      <PageHeader title={s ? t('{owner}\'s session on {machine}', { owner: s.agent, machine: s.machine }) : t('Shared session')}
        subtitle={s?.account}
        badge={<span className={'pill-status ' + (event.status === 'connected' ? 'success' : 'neutral')}>{event.status === 'connected' ? t('Live') : event.status === 'closed' ? t('Ended') : event.status === 'error' ? t('Failed') : t('Connecting…')}</span>}
        actions={<a className="button" href={href('/sessions')}><Icon name="history" size="xs" /><span>{t('Sessions')}</span></a>} />
      {event.status === 'connected' && you && (
        <div className={'terminal-banner ' + (you.mode === 'type' ? 'info' : 'warning')} role="status">
          <Icon name={you.mode === 'type' ? 'terminal' : 'eye'} size="xs" />
          <span>{you.mode === 'type'
            ? t('What you type reaches the machine as {owner}\'s own input does. The recording names you.', { owner: s?.agent ?? '' })
            : you.capped
              ? t('You can only watch: {reason}. The share lets you type, but a share never gives anyone more than their own access.', { reason: cappedText(t, you.capped, true) })
              : t('You can watch this session; what you type goes nowhere.')}</span>
        </div>
      )}
      {event.status === 'connected' && event.locked && (
        <div className="terminal-banner warning" role="status">
          <Icon name="lock" size="xs" />
          <span>{t('{who} locked this session. Nothing anyone types reaches the machine until it is unlocked.', { who: event.locked.by })}</span>
        </div>
      )}
      {event.status === 'error' && <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{joinErrorText(t, event)}</span></div>}
      {event.status === 'closed' && <div className="terminal-banner info" role="status"><Icon name="info" size="xs" /><span>{t('Your place in the session has ended.')}</span></div>}
      {(event.participants?.length ?? 0) > 0 && (
        <p className="share-present muted-text"><Icon name="users" size="xs" /> {t('In the session: {names}', { names: (event.participants ?? []).map(p => p.name).join(', ') })}</p>
      )}
      <div className="terminal-stage watch">
        <Terminal machine={s?.machine ?? ''} join={join} csrf={csrf()} fontSize={prefs.font_size || undefined} fontFamily={prefs.font_family} theme={prefs.theme}
          label={t('Shared session {id}', { id })} failedText={t('The session is not open, or you may not join it.')} onEvent={setEvent} />
      </div>
    </div>
  )
}
