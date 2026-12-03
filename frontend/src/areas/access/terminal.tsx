// The terminal workspace: the machines one may open a shell on, as a tree with search, and the open
// sessions as tabs, each on a machine as one of its accounts, with reconnect, paste, find and a file
// manager over SFTP. /terminal?machine=NAME&account=ACCOUNT opens a tab. Each tab is a recorded session.
// Two tabs can sit side by side (split), and what is typed can go to every open tab at once, under a
// banner that says so. Copying and pasting follow the access rules' copy and paste actions. The font
// size, the font and the theme are the person's own, kept on their account, in every tab. A tab whose
// session someone locked says so until it is unlocked. A tab's session can be shared (share.tsx), and
// the toolbar says who joined it. A Telnet device opens like any machine, without an account to choose
// (the person signs in at its prompt) or a file manager.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { defaultFontSize, fontSizes, terminalFonts, terminalThemes, useTerminalPrefs } from '../../lib/terminal-prefs'
import type { TerminalFont, TerminalPrefs, TerminalTheme } from '../../lib/terminal-prefs'
import { Drawer, EmptyState, Field, Modal, Terminal, Tree, toast, useAsk, useConfirm } from '../../ui'
import type { TerminalEvent, TerminalHandle, TreeNode } from '../../ui'
import { FAV, groupTree, setFavourite } from './machines'
import { ShareControls } from './share'
import { enc, isTelnet } from './types'
import type { Listing, Machine, MachineGroup, MachineList } from './types'

type Tab = { id: number; machine: string; account: string; key: number; event: TerminalEvent }

let nextTab = 1

const shellAccounts = (m?: Machine) => (m?.access ?? []).filter(a => a.actions.includes('shell')).map(a => a.account)

// ended takes a session a person ended (session.terminated) as closed rather than failed: nothing went
// wrong, and the banner still says who ended it.
const ended = (e: TerminalEvent): TerminalEvent => (e.status === 'error' && e.error?.code === 'session.terminated' ? { ...e, status: 'closed' } : e)

export function TerminalWorkspace() {
  const { t } = useI18n()
  const me = useMe()
  const list = useResource<MachineList>('/machines', { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const wantMachine = useQueryParam('machine')
  const wantAccount = useQueryParam('account')
  const [tabs, setTabs] = useState<Tab[]>([])
  const [active, setActive] = useState(0)
  const [prefs, setPrefs] = useTerminalPrefs()
  const [appearance, setAppearance] = useState(false)
  const fontSize = prefs.font_size || defaultFontSize
  const keep = (next: TerminalPrefs) => setPrefs(next, err => toast(errorText(err), 'danger'))
  const [files, setFiles] = useState(false)
  const [find, setFind] = useState('')
  const [split, setSplit] = useState(false)
  const [panes, setPanes] = useState<[number, number]>([0, 0]) // the tabs left and right while split; 0: none
  const [broadcast, setBroadcast] = useState(false)
  const handles = useRef(new Map<number, TerminalHandle>())
  const tabsRef = useRef<Tab[]>([])
  tabsRef.current = tabs
  const broadcastRef = useRef(false)
  broadcastRef.current = broadcast

  const reachable = useMemo(() => (list.data?.machines ?? []).filter(m => shellAccounts(m).length > 0), [list.data])
  const byName = useMemo(() => new Map(reachable.map(m => [m.name, m])), [reachable])
  const nodes = useMemo(() => {
    const tree = groupTree(groups.data?.groups ?? [], reachable, t('All machines'), t('Not in a group'))
    // leaves: the machines under each group, each with its star, and its gateway when it is behind one
    const leaf = (m: Machine, under: string): TreeNode => ({
      id: 'm:' + m.name + ':' + under, label: m.name, icon: 'server',
      hint: [isTelnet(m) ? 'Telnet' : '', m.gateway ? t('via {name}', { name: m.gateway }) : ''].filter(Boolean).join(' · ') || undefined,
      action: { icon: 'star', pressed: !!m.favourite, label: m.favourite ? t('Remove from favourites') : t('Add to favourites'), onClick: () => void setFavourite(t, m, !m.favourite).then(() => list.reload()) },
    })
    const attach = (n: TreeNode): TreeNode => {
      const kids = (n.children ?? []).map(attach)
      const here = n.id === '*' ? reachable.filter(m => m.groups.length === 0) : n.id === '-' ? reachable.filter(m => m.groups.length === 0) : reachable.filter(m => m.groups.includes(n.id))
      return { ...n, children: [...kids, ...(n.id === '-' ? [] : here.map(m => leaf(m, n.id)))] }
    }
    const starred = reachable.filter(m => m.favourite)
    return [{ id: FAV, label: t('Favourites'), icon: 'star', count: starred.length, children: starred.map(m => leaf(m, FAV)) },
      ...tree.filter(n => n.id !== '-').map(attach)]
  }, [groups.data, reachable, t])
  // every group open: the machines are what the tree is for
  const openIds = useMemo(() => {
    const ids: string[] = [FAV] // open even before a machine is starred
    const walk = (ns: TreeNode[]) => { for (const n of ns) if (n.children?.length) { ids.push(n.id); walk(n.children) } }
    walk(nodes)
    return ids
  }, [nodes])

  // place shows tab id in a pane while split: the empty one, or the one in focus.
  function place(id: number) {
    if (!split) return
    setPanes(([l, r]) => {
      if (l === id || r === id) return [l, r]
      if (!l) return [id, r]
      if (!r) return [l, id]
      return active === r ? [l, id] : [id, r]
    })
  }
  function show(id: number) {
    setActive(id)
    place(id)
  }

  function open(machine: string, account?: string) {
    const m = byName.get(machine)
    const acc = account && shellAccounts(m).includes(account) ? account : shellAccounts(m)[0] ?? ''
    const id = nextTab++
    setTabs(ts => [...ts, { id, machine, account: acc, key: 0, event: { status: 'connecting' } }])
    show(id)
  }

  // refocus puts the keyboard back in the terminal in focus after a toolbar button took it.
  const refocus = () => window.setTimeout(() => handles.current.get(active)?.focus(), 0)

  function toggleSplit() {
    if (split) {
      setSplit(false)
      return
    }
    setPanes([active, [...tabs].reverse().find(x => x.id !== active)?.id ?? 0])
    setSplit(true)
  }

  // typed is what the person typed or pasted in tab from: with broadcast on, every other open session
  // gets it too, each as its own access rules allow.
  function typed(from: number, text: string, paste: boolean) {
    if (!broadcastRef.current) return
    for (const x of tabsRef.current) {
      if (x.id !== from && x.event.status === 'connected') handles.current.get(x.id)?.send(text, paste)
    }
  }
  const refused = (what: 'copy' | 'paste') => toast(what === 'copy'
    ? t('The access rules do not allow copying from this terminal.')
    : t('The access rules do not allow pasting into this terminal.'), 'info')

  useEffect(() => {
    if (wantMachine && list.data) {
      open(wantMachine, wantAccount)
      setQuery({ machine: null, account: null })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wantMachine, list.data])

  const update = (id: number, change: Partial<Tab>) => setTabs(ts => ts.map(x => (x.id === id ? { ...x, ...change } : x)))
  const close = (id: number) => {
    setTabs(ts => {
      const rest = ts.filter(x => x.id !== id)
      if (active === id) setActive((split ? [panes[0], panes[1]].find(p => p && p !== id) : undefined) ?? rest[rest.length - 1]?.id ?? 0)
      return rest
    })
    setPanes(([l, r]) => [l === id ? 0 : l, r === id ? 0 : r])
    handles.current.delete(id)
  }
  const connected = tabs.filter(x => x.event.status === 'connected').length
  const current = tabs.find(x => x.id === active)
  const currentTelnet = isTelnet(byName.get(current?.machine ?? '')) // signed in to at its prompt; no accounts, no files
  const statusText = (e: TerminalEvent) => ({ connecting: t('Connecting…'), connected: t('Connected'), closed: t('Closed'), error: t('Failed') } as Record<string, string>)[e.status]

  async function paste() {
    if (current?.event.paste === false) {
      refused('paste')
      return
    }
    try {
      const text = await navigator.clipboard.readText()
      if (current) handles.current.get(current.id)?.paste(text)
    } catch {
      toast(t('The browser did not let Beacon read the clipboard; paste with Ctrl+Shift+V or the context menu.'), 'info')
    }
  }

  return (
    <div className="terminal-workspace">
      <aside className="terminal-tree" aria-label={t('Machines you may open a shell on')}>
        <h1>{t('Terminal')}</h1>
        {list.data && reachable.length === 0
          ? <p className="muted-text">{t('You may open a shell on no machine. An access rule with the shell action gives you one.')}</p>
          : <Tree key={list.data && groups.data ? 'loaded' : 'loading'} nodes={nodes} label={t('Machines')} onSelect={id => { if (id.startsWith('m:')) open(id.split(':')[1]) }} defaultExpanded={openIds} />}
      </aside>
      <section className="terminal-main">
        <div className="terminal-tabs" role="tablist" aria-label={t('Open sessions')}>
          {tabs.map(x => (
            <div key={x.id} role="tab" aria-selected={x.id === active} tabIndex={0} className={'terminal-tab ' + x.event.status} onClick={() => show(x.id)}
              onKeyDown={e => { if (e.key === 'Enter') show(x.id) }}>
              <span className={'dot ' + x.event.status} aria-hidden="true" />
              {x.event.locked && <Icon name="lock" size="xs" />}
              <span>{x.machine}</span><small>{isTelnet(byName.get(x.machine)) ? 'Telnet' : x.account}</small>
              <button type="button" className="tab-close" aria-label={t('Close {name}', { name: x.machine })} onClick={e => { e.stopPropagation(); close(x.id) }}><Icon name="x" size="xs" /></button>
            </div>
          ))}
        </div>
        {current && (
          <div className="terminal-toolbar">
            {currentTelnet
              ? <span className="pill-status warning" title={t('Telnet is not encrypted')}>Telnet</span>
              : (
                <label>
                  <span className="sr-only">{t('Account')}</span>
                  <select value={current.account} aria-label={t('Account')} onChange={e => update(current.id, { account: e.target.value, key: current.key + 1 })}>
                    {shellAccounts(byName.get(current.machine)).map(a => <option key={a} value={a}>{a}</option>)}
                  </select>
                </label>
              )}
            <span className={'pill-status ' + (current.event.status === 'connected' ? 'success' : current.event.status === 'error' ? 'danger' : 'neutral')}>{statusText(current.event)}</span>
            {current.event.sessionId && <a href={href('/sessions/' + enc(current.event.sessionId))} className="muted-text">{current.event.sessionId}</a>}
            <span className="toolbar-gap" />
            <form className="terminal-find" onSubmit={(e: FormEvent) => { e.preventDefault(); handles.current.get(current.id)?.findNext(find) }}>
              <input type="search" value={find} placeholder={t('Find')} aria-label={t('Find in the terminal')} onChange={e => setFind(e.target.value)} />
            </form>
            <button type="button" className="button btn-sm" onClick={() => void paste()} disabled={current.event.paste === false}
              title={current.event.paste === false ? t('The access rules do not allow pasting into this terminal.') : t('Paste')}><Icon name="copy" size="xs" /><span>{t('Paste')}</span></button>
            <button type="button" className="button btn-sm" aria-pressed={split} onClick={() => { toggleSplit(); refocus() }}><Icon name="layout-dashboard" size="xs" /><span>{t('Side by side')}</span></button>
            <button type="button" className="button btn-sm" aria-pressed={broadcast} onClick={() => { setBroadcast(b => !b); refocus() }} disabled={!broadcast && tabs.length < 2}>
              <Icon name="radio-tower" size="xs" /><span>{t('Type in all tabs')}</span>
            </button>
            <button type="button" className="button btn-sm icon-only" aria-label={t('Smaller text')} onClick={() => keep({ ...prefs, font_size: Math.max(fontSizes.min, fontSize - 1) })}><Icon name="minus" size="xs" /></button>
            <span className="font-size" aria-live="polite">{fontSize}</span>
            <button type="button" className="button btn-sm icon-only" aria-label={t('Larger text')} onClick={() => keep({ ...prefs, font_size: Math.min(fontSizes.max, fontSize + 1) })}><Icon name="plus" size="xs" /></button>
            <button type="button" className="button btn-sm icon-only" aria-label={t('Terminal appearance')} title={t('Terminal appearance')} onClick={() => setAppearance(true)}><Icon name="sliders" size="xs" /></button>
            <button type="button" className="button btn-sm" onClick={() => update(current.id, { key: current.key + 1, event: { status: 'connecting' } })}><Icon name="refresh-cw" size="xs" /><span>{t('Reconnect')}</span></button>
            {!currentTelnet && <button type="button" className="button btn-sm" onClick={() => setFiles(true)}><Icon name="folder" size="xs" /><span>{t('Files')}</span></button>}
            {current.event.status === 'connected' && current.event.sessionId && (
              <ShareControls id={current.event.sessionId} owner={me.username ? 'user:' + me.username : ''} participants={current.event.participants ?? []} compact />
            )}
          </div>
        )}
        {broadcast && (
          <div className="terminal-banner warning" role="status">
            <Icon name="radio-tower" size="xs" />
            <span>{t('What you type goes to every open session ({count} connected), each as its own access rules allow. Every session records it.', { count: connected })}</span>
            <button type="button" className="button btn-sm" onClick={() => setBroadcast(false)}>{t('Stop typing in all tabs')}</button>
          </div>
        )}
        {current?.event.status === 'connected' && current.event.locked && (
          <div className="terminal-banner warning" role="status">
            <Icon name="lock" size="xs" />
            <span>{t('{who} locked this session. Nothing you type reaches the machine, and you see nothing it prints, until it is unlocked.', { who: current.event.locked.by })}{current.event.locked.reason ? ' ' + t('Reason: {reason}', { reason: current.event.locked.reason }) : ''}</span>
          </div>
        )}
        {(current?.event.status === 'error' || current?.event.status === 'closed') && current.event.error && (
          <div className="terminal-banner" role="alert">
            <Icon name="circle-alert" size="xs" />
            <span>{current.event.error.text}</span>
            {current.event.error.code && <code className="mono-text">{current.event.error.code}</code>}
          </div>
        )}
        <div className={'terminal-stage' + (split ? ' split' : '')}>
          {tabs.length === 0 && (
            <EmptyState icon="terminal" title={t('No session open')}>{t('Choose a machine in the list of machines to open a shell on it. Every session is recorded and can be replayed.')}</EmptyState>
          )}
          {split && tabs.length > 0 && !panes[1] && (
            <div className="terminal-slot right empty-pane"><p className="muted-text">{t('Choose a machine, or a tab, to show it here.')}</p></div>
          )}
          {tabs.map(x => {
            const side = split ? (x.id === panes[0] ? 'left' : x.id === panes[1] ? 'right' : '') : ''
            return (
              <div key={x.id} className={'terminal-slot' + (side ? ' ' + side : '') + (split && x.id === active ? ' focused' : '')}
                hidden={split ? !side : x.id !== active} onMouseDown={() => { if (x.id !== active) setActive(x.id) }}>
                <Terminal machine={x.machine} account={x.account} csrf={csrf()} fontSize={fontSize} fontFamily={prefs.font_family} theme={prefs.theme} connectKey={x.key}
                  label={isTelnet(byName.get(x.machine)) ? t('Telnet terminal on {name}', { name: x.machine }) : t('SSH terminal on {name}', { name: x.machine })}
                  failedText={t('The browser terminal could not open a session on the machine')}
                  onEvent={e => update(x.id, { event: ended(e) })}
                  onInput={(text, paste) => typed(x.id, text, paste)}
                  onRefused={refused}
                  onHandle={h => { if (h) handles.current.set(x.id, h); else handles.current.delete(x.id) }} />
              </div>
            )
          })}
        </div>
      </section>
      {files && current && !currentTelnet && <FileManager machine={current.machine} account={current.account} onClose={() => setFiles(false)} />}
      {appearance && <Appearance prefs={prefs} onChange={keep} onClose={() => { setAppearance(false); refocus() }} />}
    </div>
  )
}

// Appearance chooses the terminal's font size, font and theme: each tab shows a choice at once, and the
// person's account keeps it, for every browser they sign in to.
function Appearance({ prefs, onChange, onClose }: { prefs: TerminalPrefs; onChange: (next: TerminalPrefs) => void; onClose: () => void }) {
  const { t } = useI18n()
  const themeNames: Record<TerminalTheme, string> = {
    '': t('Follow the console'), 'dark': t('Dark'), 'light': t('Light'), 'solarized-dark': t('Solarized dark'),
    'solarized-light': t('Solarized light'), 'high-contrast': t('High contrast'),
  }
  const sizes = Array.from({ length: fontSizes.max - fontSizes.min + 1 }, (_, i) => fontSizes.min + i)
  return (
    <Modal open title={t('Terminal appearance')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => onChange({})}>{t('Reset')}</button>
        <button type="button" className="button primary" onClick={onClose}>{t('Done')}</button>
      </>}>
      <p className="muted-text">{t('Every tab shows it at once, and your account keeps it for every browser you sign in to. A font that is not installed on this computer falls back to the console\'s.')}</p>
      <Field label={t('Font size')} htmlFor="term-font-size">
        <select id="term-font-size" value={prefs.font_size || defaultFontSize} onChange={e => onChange({ ...prefs, font_size: Number(e.target.value) })}>
          {sizes.map(n => <option key={n} value={n}>{n}</option>)}
        </select>
      </Field>
      <Field label={t('Font')} htmlFor="term-font">
        <select id="term-font" value={prefs.font_family ?? ''} onChange={e => onChange({ ...prefs, font_family: e.target.value as TerminalFont })}>
          <option value="">{t('The console\'s monospace')}</option>
          {terminalFonts.map(f => <option key={f.value} value={f.value}>{f.name}</option>)}
        </select>
      </Field>
      <Field label={t('Theme')} htmlFor="term-theme">
        <select id="term-theme" value={prefs.theme ?? ''} onChange={e => onChange({ ...prefs, theme: e.target.value as TerminalTheme })}>
          {terminalThemes.map(th => <option key={th} value={th}>{themeNames[th]}</option>)}
        </select>
      </Field>
    </Modal>
  )
}

function size(n: number): string {
  if (n < 1024) return n + ' B'
  if (n < 1 << 20) return (n / 1024).toFixed(1) + ' KiB'
  if (n < 1 << 30) return (n / (1 << 20)).toFixed(1) + ' MiB'
  return (n / (1 << 30)).toFixed(1) + ' GiB'
}

function join(dir: string, name: string): string {
  return (dir.endsWith('/') ? dir : dir + '/') + name
}

// FileManager browses a machine's files over SFTP as an account: open directories, download, upload,
// make a directory, rename and remove; each is a file transfer on record.
function FileManager({ machine, account, onClose }: { machine: string; account: string; onClose: () => void }) {
  const { t, format } = useI18n()
  const [path, setPath] = useState('')
  const [listing, setListing] = useState<Listing | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  const upload = useRef<HTMLInputElement>(null)
  const base = '/machines/' + enc(machine) + '/files'

  async function load(p: string) {
    setBusy(true)
    setError('')
    try {
      const l = await api.get<Listing>(base, { query: { path: p, account } })
      setListing(l)
      setPath(l.path)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => { void load('') }, [machine, account])

  async function op(body: Record<string, string>, done: string) {
    try {
      await api.post(base, { ...body, account })
      toast(done)
      await load(path)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  async function send(file: File) {
    setBusy(true)
    try {
      const r = await fetch(apiURL(base + '/content', { path: join(path, file.name), account }), {
        method: 'PUT', body: file, credentials: 'same-origin', headers: { 'X-CSRF-Token': csrf(), 'Content-Type': 'application/octet-stream' },
      })
      if (!r.ok) throw new Error(((await r.json().catch(() => ({}))) as { error?: string }).error ?? r.statusText)
      toast(t('Uploaded {name}', { name: file.name }))
      await load(path)
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  const parent = path.replace(/\/[^/]+\/?$/, '') || '/'
  return (
    <Drawer open wide title={t('Files on {name}', { name: machine })} subtitle={t('As {account}; every file moved is on record.', { account })} onClose={onClose}>
      <div className="file-toolbar">
        <form onSubmit={e => { e.preventDefault(); void load(path) }} className="file-path">
          <button type="button" className="button btn-sm icon-only" aria-label={t('Up')} onClick={() => void load(parent)} disabled={path === '/'}><Icon name="arrow-up" size="xs" /></button>
          <input value={path} aria-label={t('Path')} spellCheck={false} onChange={e => setPath(e.target.value)} />
        </form>
        <button type="button" className="button btn-sm" onClick={async () => {
          const name = await ask({ title: t('New directory'), label: t('Name of the new directory'), confirmLabel: t('New directory') })
          if (name) void op({ op: 'mkdir', path: join(path, name) }, t('Directory {name} made', { name }))
        }}><Icon name="plus" size="xs" /><span>{t('New directory')}</span></button>
        <button type="button" className="button btn-sm" onClick={() => upload.current?.click()} disabled={busy}><Icon name="arrow-up" size="xs" /><span>{t('Upload')}</span></button>
        <input ref={upload} type="file" hidden onChange={e => { const f = e.target.files?.[0]; if (f) void send(f); e.target.value = '' }} />
      </div>
      {error && <p className="operation-error" role="alert">{error}</p>}
      <table className="mini-table file-table">
        <thead><tr><th>{t('Name')}</th><th>{t('Size')}</th><th>{t('Modified')}</th><th>{t('Permissions')}</th><th /></tr></thead>
        <tbody>
          {(listing?.entries ?? []).map(f => (
            <tr key={f.name}>
              <td>
                {f.type === 'dir'
                  ? <button type="button" className="link-button" onClick={() => void load(join(path, f.name))}><Icon name="folder" size="xs" /> {f.name}</button>
                  : <span><Icon name={f.type === 'link' ? 'external-link' : 'scroll-text'} size="xs" /> {f.name}</span>}
              </td>
              <td>{f.type === 'dir' ? '' : size(f.size)}</td>
              <td>{f.modified ? format.dateTime(f.modified) : ''}</td>
              <td><code className="mono-text">{f.mode}</code></td>
              <td className="file-actions">
                {f.type === 'file' && <a className="button btn-sm icon-only" aria-label={t('Download {name}', { name: f.name })} href={apiURL(base + '/content', { path: join(path, f.name), account })} download={f.name}><Icon name="download" size="xs" /></a>}
                <button type="button" className="button btn-sm icon-only" aria-label={t('Rename {name}', { name: f.name })} onClick={async () => {
                  const to = await ask({ title: t('Rename {name}', { name: f.name }), label: t('New name'), value: f.name })
                  if (to) void op({ op: 'rename', path: join(path, f.name), to: join(path, to) }, t('{name} renamed', { name: f.name }))
                }}><Icon name="edit" size="xs" /></button>
                <button type="button" className="button btn-sm icon-only danger" aria-label={t('Delete {name}', { name: f.name })} onClick={() => confirm({
                  title: t('Delete {name}?', { name: f.name }),
                  consequence: f.type === 'dir' ? t('Only an empty directory is deleted.') : t('The file is deleted from the machine; this cannot be undone.'),
                  confirmLabel: t('Delete'),
                  run: () => op({ op: 'remove', path: join(path, f.name) }, t('{name} deleted', { name: f.name })),
                })}><Icon name="trash" size="xs" /></button>
              </td>
            </tr>
          ))}
          {listing && listing.entries.length === 0 && <tr><td colSpan={5} className="muted-text">{t('The directory is empty.')}</td></tr>}
          {!listing && busy && <tr><td colSpan={5} className="muted-text">{t('Loading…')}</td></tr>}
        </tbody>
      </table>
      {confirmDialog}
      {askDialog}
    </Drawer>
  )
}
