// Sharing a live terminal session, as JumpServer shares one: its own person, or a person who may end it,
// shares it with someone (an account) or makes a link any signed-in person may use, to watch or to watch
// and type, for 10 minutes to 24 hours and never beyond the session. Who joins must be able to see the
// session themselves, and types only when their own access rules give them a shell on the machine: a
// share widens nobody's access. ShareControls is the Share button, which opens a dialog with who is in the
// session, its shares and a form for another; SharedWithMe lists the sessions shared with the person signed
// in; JoinedSession is one of them, joined; and SessionScreen is the terminal of a session someone else opened.
import { useEffect, useId, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import type { I18n } from '../../lib/i18n'
import { fullURL, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { defaultFontSize, useTerminalPrefs } from '../../lib/terminal-prefs'
import { Card, Dialog, Field, Mark, ObjectPage, Tag, Terminal, Who, copyText, openRow, toast, useConfirm, useOpen } from '../../ui'
import type { TerminalEvent, TerminalPerson, TerminalProps } from '../../ui'
import { Target, targetOf } from './marks'
import { enc } from './types'
import type { Participant, SessionShare, ShareMode } from './types'

type T = I18n['t']

// cappedText says why someone only watches though the share lets them type: their own access.
function cappedText(t: T, code: string | undefined, yours: boolean): string {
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

// SharePanel is a live session's sharing: who is in it, removed here; what it is shared with, ended here; and a
// form that shares it with a person, or makes a link, to watch or to type, until a time.
function SharePanel({ session, owner, participants, onClose }: { session: string; owner: string; participants: TerminalPerson[]; onClose: () => void }) {
  const { t, format } = useI18n()
  const id = useId()
  const admin = useCan('accounts:write')
  const people = useResource<{ users: { username: string; display_name: string; disabled?: boolean }[] }>(admin ? '/users' : null)
  const me = useMe()
  const path = '/sessions/' + enc(session)
  const shares = useResource<{ shares: SessionShare[]; participants: Participant[] }>(path + '/shares')
  const [link, setLink] = useState(false)
  const [person, setPerson] = useState('')
  const [mode, setMode] = useState<ShareMode>('watch')
  const [minutes, setMinutes] = useState(60)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [made, setMade] = useState<SessionShare | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const expiryText = (m: number) => (m < 60 ? t('{count} minutes', { count: m }) : m === 60 ? t('1 hour') : t('{count} hours', { count: m / 60 }))
  const reload = shares.reload
  useEffect(() => { void reload() }, [reload, participants.length])

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const sh = await api.post<SessionShare>(path + '/shares', link ? { link: true, mode, minutes } : { person: person.trim(), mode, minutes })
      setMade(sh)
      setPerson('')
      if (!sh.link) toast(t('Shared with {person}', { person: sh.person ?? '' }))
      await reload()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const remove = (p: TerminalPerson) => confirm({
    title: t('Remove {name} from the session?', { name: p.name }),
    consequence: t('They leave at once and cannot join this session again.'),
    confirmLabel: t('Remove'),
    run: async () => {
      await api.del(path + '/participants/' + enc(p.name))
      toast(t('{name} removed', { name: p.name }))
      await reload()
    },
  })
  const end = (sh: SessionShare) => confirm({
    title: t('End this share?'),
    consequence: t('Whoever joined through it leaves the session at once.'),
    confirmLabel: t('End share'),
    run: async () => {
      await api.del(path + '/shares/' + enc(sh.id))
      if (made?.id === sh.id) setMade(null)
      toast(t('Share ended'))
      await reload()
    },
  })
  const list = shares.data?.shares ?? []
  return (
    <Dialog title={t('Share this live session')} onClose={onClose}
      footer={<button type="submit" form={id} className="button primary" disabled={busy || (!link && !person.trim())}><Icon name="user-plus" size="xs" /><span>{t('Share')}</span></button>}>
      {made && (
        <section className="share-made" role="status">
          {made.link && made.url
            ? <>
              <p>{t('Anyone signed in can join with this link until {when}.', { when: format.dateTime(made.expires) })}</p>
              <div className="row-editor-row">
                <input className="mono-input" readOnly value={fullURL(made.url)} onFocus={e => e.currentTarget.select()} aria-label={t('The link')} />
                <button type="button" className="button" onClick={() => void copyText(fullURL(made.url!), t('Link copied.'))}><Icon name="copy" size="xs" /><span>{t('Copy link')}</span></button>
              </div>
              <p className="muted-text">{t('Copy the link now: it is not shown again.')}</p>
            </>
            : <p>{t('{person} finds the session under Shared with me on the Sessions page until {when}.', { person: made.person ?? '', when: format.dateTime(made.expires) })}</p>}
          {made.capped && <p className="operation-error">{t('{person} will only watch: {reason}', { person: made.person ?? '', reason: cappedText(t, made.capped, false) })}</p>}
        </section>
      )}
      {participants.length > 0 && (
        <section className="dialog-section">
          <header><h3>{t('In the session')}</h3></header>
          <ul className="account-list">
            {participants.map(p => (
              <li key={p.id}>
                <span className="share-who"><Who name={p.name} /> <Tag name={modeText(t, p.mode)} />
                  {p.capped && <small className="muted-text">{cappedText(t, p.capped, false)}</small>}</span>
                <span className="account-actions"><button type="button" className="button btn-sm" onClick={() => remove(p)}>{t('Remove')}</button></span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {list.length > 0 && (
        <section className="dialog-section">
          <header><h3>{t('Shares')}</h3></header>
          <ul className="account-list">
            {list.map(sh => (
              <li key={sh.id}>
                <span className="share-who">{sh.link ? <span>{t('A link')}</span> : <Who name={sh.person ?? ''} />} <Tag name={modeText(t, sh.mode)} />
                  <small className="muted-text">{t('Until {when}', { when: format.dateTime(sh.expires) })}</small></span>
                <span className="account-actions"><button type="button" className="button btn-sm" onClick={() => end(sh)}>{t('End share')}</button></span>
              </li>
            ))}
          </ul>
        </section>
      )}
      {shares.error && <p className="operation-error" role="alert">{errorText(shares.error)}</p>}
      <form id={id} className="ws-form" onSubmit={submit}>
        <Field label={t('Share with')}>
          <div className="segmented-choice">
            <label><input type="radio" name="share-with" checked={!link} onChange={() => setLink(false)} /> {t('A person')}</label>
            <label><input type="radio" name="share-with" checked={link} onChange={() => setLink(true)} /> {t('A link')}</label>
          </div>
        </Field>
        {!link && (
          <Field label={t('Username')} htmlFor={id + '-person'}>
            <input id={id + '-person'} list={id + '-people'} value={person} autoFocus autoComplete="off" spellCheck={false} onChange={e => setPerson(e.target.value)} />
            <datalist id={id + '-people'}>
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
        <Field label={t('For')} htmlFor={id + '-expiry'} help={t('It ends with the session at the latest.')}>
          <select id={id + '-expiry'} value={minutes} onChange={e => setMinutes(Number(e.target.value))}>
            {expiries.map(m => <option key={m} value={m}>{expiryText(m)}</option>)}
          </select>
        </Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {confirmDialog}
    </Dialog>
  )
}

// ShareControls is the Share button, with how many have joined, for whoever may share the session.
export function ShareControls({ id, owner, participants, compact }: { id: string; owner: string; participants: TerminalPerson[]; compact?: boolean }) {
  const { t } = useI18n()
  const [open, toggle, close] = useOpen()
  const n = participants.length
  return (
    <>
      <button type="button" className={'button' + (compact ? ' btn-sm' : '')} aria-expanded={open !== null} title={n > 0 ? t('{count} joined', { count: n }) : undefined} onClick={() => toggle()}>
        <Icon name="user-plus" size="xs" /><span>{t('Share')}</span>{n > 0 && <b className="share-count">{n}</b>}
      </button>
      {open && <SharePanel session={id} owner={owner} participants={participants} onClose={close} />}
    </>
  )
}

// SharedWithMe lists the live sessions shared with the person signed in, to join.
export function SharedWithMe({ onJoin }: { onJoin: (session: string, share: string) => void }) {
  const { t, format } = useI18n()
  const me = useMe()
  const shared = useResource<{ shares: SessionShare[] }>(me.kind === 'person' && me.features.ssh ? '/shared-sessions' : null, { interval: 15_000 })
  const list = shared.data?.shares ?? []
  if (list.length === 0) return null
  return (
    <Card title={t('Shared with me')}>
      <ul className="session-people">
        {list.map(sh => (
          <li key={sh.id}>
            <Target machine={sh.machine} account={sh.account} icon="terminal" />
            <Who name={sh.owner} />
            <span title={sh.capped && t('You will only watch: {reason}', { reason: cappedText(t, sh.capped, true) })}><Tag name={modeText(t, sh.capped ? 'watch' : sh.mode)} /></span>
            <time className="muted-text">{t('Until {when}', { when: format.dateTime(sh.expires) })}</time>
            <button type="button" className="button btn-sm" onClick={() => openRow('open', () => onJoin(sh.session, sh.id))}><Icon name="log-in" size="xs" /><span>{t('Join')}</span></button>
          </li>
        ))}
      </ul>
    </Card>
  )
}

// joinErrorText says why joining a shared session failed.
function joinErrorText(t: T, e: TerminalEvent): string {
  switch (e.error?.code) {
    case 'session.share_not_found':
      return t('This share has ended, has expired, or was made for someone else.')
    case 'session.join_forbidden':
      return t('You may not join: you cannot see this session, or you were removed from it.')
    case 'session.not_live':
    case 'session.not_found':
      return t('The session is not open any more.')
    case 'bad_input':
      return t('This is your session.')
  }
  return e.error?.text ?? ''
}

// SessionScreen is a live session as it happens, watched or joined. Its lines are as long as those of whoever
// opened it, so its text is as large as fits them across the page, and grows with it.
export function SessionScreen(props: Pick<TerminalProps, 'machine' | 'watch' | 'join' | 'label' | 'failedText' | 'onEvent'>) {
  const [prefs] = useTerminalPrefs()
  const box = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState(prefs.font_size || defaultFontSize)
  const shown = useRef(size)
  shown.current = size
  useEffect(() => {
    const el = box.current
    if (!el) return
    const fit = () => {
      const screen = el.querySelector<HTMLElement>('.xterm-screen')
      if (!screen?.offsetWidth || !el.clientWidth) return
      const next = Math.floor(2 * shown.current * (el.clientWidth - 28) / screen.offsetWidth) / 2
      setSize(Math.min(18, Math.max(5, next)))
    }
    const sizes = new ResizeObserver(fit)
    sizes.observe(el)
    // the terminal is loaded after the page is shown
    const loaded = new MutationObserver(() => {
      const screen = el.querySelector('.xterm-screen')
      if (screen) { loaded.disconnect(); sizes.observe(screen) }
    })
    loaded.observe(el, { childList: true, subtree: true })
    return () => { sizes.disconnect(); loaded.disconnect() }
  }, [])
  return (
    <div className="session-screen" ref={box}>
      <Terminal csrf={csrf()} fontSize={size} fontFamily={prefs.font_family} theme={prefs.theme || 'dark'} copyOnSelect={prefs.copy_on_select} {...props} />
    </div>
  )
}

// JoinedSession is a live session someone shared, joined: its terminal from the current screen; what
// the person types reaches the machine when the share and their own access let them type.
export function JoinedSession({ id, share, onClose }: { id: string; share: string; onClose: () => void }) {
  const { t } = useI18n()
  const code = useQueryParam('code')
  const [event, setEvent] = useState<TerminalEvent>({ status: 'connecting' })
  const s = event.session
  const you = event.you
  const join = { session: id, share, code: code || undefined }
  return (
    <ObjectPage title={s ? targetOf(s.machine).name + (s.account ? ' · ' + s.account : '') : t('Shared session')} mark={<Mark icon="terminal" size="lg" />} onClose={onClose}
      status={<LiveState status={event.status} />} meta={s && <Who name={s.agent} />}
      tabs={[{ key: 'live', label: t('Live'), render: () => <>
        <InSession people={event.participants} />
        {event.status === 'connected' && you && (
          <div className={'terminal-banner ' + (you.mode === 'type' ? 'info' : 'warning')} role="status">
            <Icon name={you.mode === 'type' ? 'terminal' : 'eye'} size="xs" />
            <span>{you.mode === 'type'
              ? t('What you type reaches the machine as {owner}\'s own input does. The recording names you.', { owner: s?.agent ?? '' })
              : you.capped
                ? t('You can only watch: {reason}', { reason: cappedText(t, you.capped, true) })
                : t('You can only watch this session.')}</span>
          </div>
        )}
        {event.status === 'error' && <div className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{joinErrorText(t, event)}</span></div>}
        {event.status === 'closed' && <div className="terminal-banner info" role="status"><Icon name="info" size="xs" /><span>{t('Your place in the session has ended.')}</span></div>}
        <SessionScreen machine={s?.machine ?? ''} join={join} label={t('Shared session {id}', { id })} failedText={t('The session is not open, or you may not join it.')} onEvent={setEvent} />
      </> }]} />
  )
}

// InSession names who has joined a live session, and whether each types.
export function InSession({ people = [] }: { people?: TerminalPerson[] }) {
  const { t } = useI18n()
  if (people.length === 0) return null
  return (
    <ul className="session-present" aria-label={t('In the session')}>
      {people.map(p => <li key={p.id}><Who name={p.name} /><small>{modeText(t, p.mode)}</small></li>)}
    </ul>
  )
}

// LiveState is how the view of a live session stands.
export function LiveState({ status }: { status: TerminalEvent['status'] }) {
  const { t } = useI18n()
  const text = { connected: t('Live'), closed: t('Ended'), error: t('Failed'), connecting: t('Connecting…') }[status]
  return <span className="pill-status">{status === 'connected' && <span className="dot connected" />}{text}</span>
}
