// The terminal workspace: the machines one may open a shell on, as a tree with search, and the open
// sessions as tabs, each on a machine as one of its accounts, with reconnect, paste, find and a file
// manager over SFTP. /terminal?machine=NAME&account=ACCOUNT opens a tab, and ?machine=NAME,NAME a tab on each. Each tab is a recorded session.
// Two tabs can sit side by side (split), and what is typed can go to every open tab at once, under a
// banner that says so. The font size, the font and the theme are the person's own, kept on their account, in every tab. A tab's
// session can be shared (share.tsx), and
// the toolbar says who joined it. A Telnet device opens like any machine, without an account to choose
// (the person signs in at its prompt) or a file manager. A person can make a connection token for the
// tab's machine, to connect with their own client as well (connect.tsx).
import { useEffect, useMemo, useRef, useState } from 'react'
import type { DragEvent, FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useMe } from '../../lib/session'
import { defaultFontSize, fontSizes, terminalFonts, terminalThemes, useTerminalPrefs } from '../../lib/terminal-prefs'
import type { TerminalFont, TerminalPrefs, TerminalTheme } from '../../lib/terminal-prefs'
import { Drawer, EmptyState, Field, Menu, Modal, Terminal, Tree, toast, useAsk, useConfirm } from '../../ui'
import type { TerminalEvent, TerminalHandle, TreeNode } from '../../ui'
import { ConnectWithClient } from './connect'
import { FAV, groupTree, setFavourite } from './machines'
import { ShareControls } from './share'
import { enc, isTelnet } from './types'
import type { FileEntry, Listing, Machine, MachineGroup, MachineList } from './types'

type Tab = { id: number; machine: string; account: string; key: number; event: TerminalEvent; label?: string } // label: a name the person gave it

let nextTab = 1

const shellAccounts = (m?: Machine) => (m?.access ?? []).map(a => a.account)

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
  const [connecting, setConnecting] = useState(false)
  const [find, setFind] = useState('')
  const [split, setSplit] = useState(false)
  const [panes, setPanes] = useState<[number, number]>([0, 0]) // the tabs left and right while split; 0: none
  const [broadcast, setBroadcast] = useState(false)
  // the tree of machines beside the tabs: hidden for room with the button before the tabs, and on a
  // narrow screen as soon as a tab opens
  const [tree, setTree] = useState(true)
  const handles = useRef(new Map<number, TerminalHandle>())
  const tabsRef = useRef<Tab[]>([])
  tabsRef.current = tabs
  const broadcastRef = useRef(false)
  broadcastRef.current = broadcast
  const [full, setFull] = useState(false) // the workspace fills the screen
  const workspace = useRef<HTMLDivElement>(null)
  const [ask, askDialog] = useAsk()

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
    if (window.matchMedia('(max-width: 900px)').matches) setTree(false)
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
  function typed(from: number, text: string) {
    if (!broadcastRef.current) return
    for (const x of tabsRef.current) {
      if (x.id !== from && x.event.status === 'connected') handles.current.get(x.id)?.send(text)
    }
  }

  useEffect(() => {
    if (wantMachine && list.data) {
      for (const name of wantMachine.split(',')) if (name) open(name, wantAccount) // several: a tab each, as Machines opens them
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
    try {
      const text = await navigator.clipboard.readText()
      if (current) handles.current.get(current.id)?.paste(text)
      refocus()
    } catch {
      toast(t('The browser did not let Beacon read the clipboard; paste with Ctrl+Shift+V or the context menu.'), 'info')
    }
  }

  async function renameTab(x: Tab) {
    const label = await ask({ title: t('Rename this tab'), label: t('Name of the tab'), value: x.label ?? x.machine, confirmLabel: t('Rename') })
    if (label) update(x.id, { label })
    refocus()
  }

  // The workspace fills the screen and leaves it; Escape leaves it too, as the browser has it.
  function toggleFull() {
    if (document.fullscreenElement) void document.exitFullscreen()
    else if (workspace.current?.requestFullscreen) void workspace.current.requestFullscreen().catch(() => toast(t('The browser did not let the terminal fill the screen.'), 'info'))
    else toast(t('The browser did not let the terminal fill the screen.'), 'info')
    refocus()
  }
  useEffect(() => {
    const changed = () => setFull(document.fullscreenElement === workspace.current)
    document.addEventListener('fullscreenchange', changed)
    return () => document.removeEventListener('fullscreenchange', changed)
  }, [])

  // Alt+Shift+← and → show the tab before and after, Alt+Shift+1 to 9 the tab of that place, even while
  // a terminal has the keyboard: the shell never sees them.
  const showRef = useRef(show)
  showRef.current = show
  const activeRef = useRef(active)
  activeRef.current = active
  useEffect(() => {
    const keys = (e: KeyboardEvent) => {
      const all = tabsRef.current
      if (!e.altKey || !e.shiftKey || e.ctrlKey || e.metaKey || all.length === 0 || !workspace.current?.contains(e.target as Node)) return
      const at = all.findIndex(x => x.id === activeRef.current)
      const to = e.code === 'ArrowRight' ? (at + 1) % all.length
        : e.code === 'ArrowLeft' ? (at - 1 + all.length) % all.length
          : /^Digit[1-9]$/.test(e.code) ? Number(e.code.slice(5)) - 1 : -1
      if (to < 0 || to >= all.length) return
      e.preventDefault()
      e.stopPropagation()
      const id = all[to].id
      showRef.current(id)
      window.setTimeout(() => handles.current.get(id)?.focus(), 0)
    }
    window.addEventListener('keydown', keys, true)
    return () => window.removeEventListener('keydown', keys, true)
  }, [])

  return (
    <div ref={workspace} className={'terminal-workspace' + (tree ? '' : ' no-tree')}>
      <aside className="terminal-tree" id="terminal-tree" aria-label={t('Machines you may open a shell on')}>
        <h1>{t('Terminal')}</h1>
        {list.data && reachable.length === 0
          ? <p className="muted-text">{t('You may use no machine. An access rule gives you one.')}</p>
          : <Tree key={list.data && groups.data ? 'loaded' : 'loading'} nodes={nodes} label={t('Machines')} onSelect={id => { if (id.startsWith('m:')) open(id.split(':')[1]) }} defaultExpanded={openIds} />}
      </aside>
      <section className="terminal-main">
        <div className="terminal-tabs" role="tablist" aria-label={t('Open sessions')} title={tabs.length > 1 ? t('Alt+Shift+← and → switch tabs; Alt+Shift+1 to 9 go to one') : undefined}>
          <button type="button" className="button btn-sm icon-only terminal-tree-toggle" aria-controls="terminal-tree" aria-expanded={tree}
            aria-label={tree ? t('Hide the machines') : t('Show the machines')} title={tree ? t('Hide the machines') : t('Show the machines')} onClick={() => setTree(x => !x)}>
            <Icon name={tree ? 'chevron-left' : 'server'} size="xs" />
          </button>
          {tabs.map(x => (
            <div key={x.id} role="tab" aria-selected={x.id === active} tabIndex={0} className={'terminal-tab ' + x.event.status} onClick={() => show(x.id)}
              onAuxClick={e => { if (e.button === 1) { e.preventDefault(); close(x.id) } }}
              onKeyDown={e => { if (e.key === 'Enter') show(x.id) }}>
              <span className={'dot ' + x.event.status} aria-hidden="true" />
              <span title={x.label ? x.machine : undefined}>{x.label ?? x.machine}</span><small>{isTelnet(byName.get(x.machine)) ? 'Telnet' : x.account}</small>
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
            {current.event.sessionId && <a href={href('/sessions/' + enc(current.event.sessionId))} className="muted-text terminal-session" title={current.event.sessionId}>{current.event.sessionId}</a>}
            <span className="toolbar-gap" />
            <form className="terminal-find" onSubmit={(e: FormEvent) => { e.preventDefault(); handles.current.get(current.id)?.findNext(find) }}>
              <input type="search" value={find} placeholder={t('Find')} aria-label={t('Find in the terminal')} onChange={e => setFind(e.target.value)} />
            </form>
            <span className="toolbar-group terminal-font">
              <button type="button" className="button btn-sm icon-only" aria-label={t('Smaller text')} onClick={() => keep({ ...prefs, font_size: Math.max(fontSizes.min, fontSize - 1) })}><Icon name="minus" size="xs" /></button>
              <span className="font-size" aria-live="polite">{fontSize}</span>
              <button type="button" className="button btn-sm icon-only" aria-label={t('Larger text')} onClick={() => keep({ ...prefs, font_size: Math.min(fontSizes.max, fontSize + 1) })}><Icon name="plus" size="xs" /></button>
            </span>
            <button type="button" className="button btn-sm" onClick={() => update(current.id, { key: current.key + 1, event: { status: 'connecting' } })}><Icon name="refresh-cw" size="xs" /><span>{t('Reconnect')}</span></button>
            {!currentTelnet && <button type="button" className="button btn-sm" onClick={() => setFiles(true)}><Icon name="folder" size="xs" /><span>{t('Files')}</span></button>}
            {current.event.status === 'connected' && current.event.sessionId && (
              <ShareControls id={current.event.sessionId} owner={me.username ? 'user:' + me.username : ''} participants={current.event.participants ?? []} compact />
            )}
            <Menu label={t('More for this terminal')} items={[
              { label: t('Paste'), icon: 'copy', onSelect: () => void paste() },
              { label: t('Duplicate tab'), icon: 'plus', onSelect: () => open(current.machine, current.account) },
              { label: t('Rename this tab'), icon: 'edit', onSelect: () => void renameTab(current) },
              { label: full ? t('Leave full screen') : t('Full screen'), icon: full ? 'minimize' : 'maximize', onSelect: toggleFull },
              { label: split ? t('One tab at a time') : t('Side by side'), icon: 'layout-dashboard', onSelect: () => { toggleSplit(); refocus() } },
              { label: broadcast ? t('Stop typing in all tabs') : t('Type in all tabs'), icon: 'radio-tower', disabled: !broadcast && tabs.length < 2, onSelect: () => { setBroadcast(b => !b); refocus() } },
              { label: t('Terminal appearance'), icon: 'sliders', onSelect: () => setAppearance(true) },
              ...(me.kind === 'person' ? [{ label: t('Connect with your own client'), icon: 'key-round', onSelect: () => setConnecting(true) }] : []),
            ]} />
          </div>
        )}
        {broadcast && (
          <div className="terminal-banner warning" role="status">
            <Icon name="radio-tower" size="xs" />
            <span>{t('What you type goes to every open session ({count} connected), each as its own access rules allow. Every session records it.', { count: connected })}</span>
            <button type="button" className="button btn-sm" onClick={() => setBroadcast(false)}>{t('Stop typing in all tabs')}</button>
          </div>
        )}
        {(current?.event.status === 'error' || current?.event.status === 'closed') && current.event.error && (
          <div className="terminal-banner" role="alert">
            <Icon name="circle-alert" size="xs" />
            <span>{current.event.error.text}</span>
            {current.event.error.code && <code className="mono-text">{current.event.error.code}</code>}
          </div>
        )}
        {current?.event.status === 'closed' && (
          <div className="terminal-banner info" role="status">
            <Icon name="info" size="xs" />
            <span>{t('The session has ended. Press Enter in the terminal, or Reconnect, to open a new one.')}</span>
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
                <Terminal machine={x.machine} account={x.account} csrf={csrf()} fontSize={fontSize} fontFamily={prefs.font_family} theme={prefs.theme} copyOnSelect={prefs.copy_on_select} connectKey={x.key}
                  label={isTelnet(byName.get(x.machine)) ? t('Telnet terminal on {name}', { name: x.machine }) : t('SSH terminal on {name}', { name: x.machine })}
                  failedText={t('The browser terminal could not open a session on the machine')}
                  onEvent={e => update(x.id, { event: ended(e) })}
                  onInput={text => {
                    // Enter in a tab whose session ended opens a new one there, as Reconnect does
                    const tab = tabsRef.current.find(y => y.id === x.id)
                    if (tab?.event.status === 'closed' && text === '\r') update(x.id, { key: tab.key + 1, event: { status: 'connecting' } })
                    else typed(x.id, text)
                  }}
                  onHandle={h => { if (h) handles.current.set(x.id, h); else handles.current.delete(x.id) }} />
              </div>
            )
          })}
        </div>
      </section>
      {files && current && !currentTelnet && <FileManager machine={current.machine} account={current.account} onClose={() => setFiles(false)} />}
      {connecting && current && <ConnectWithClient machine={current.machine} accounts={shellAccounts(byName.get(current.machine))} account={current.account} onClose={() => { setConnecting(false); refocus() }} />}
      {appearance && <Appearance prefs={prefs} onChange={keep} onClose={() => { setAppearance(false); refocus() }} />}
      {askDialog}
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
      <label className="choice">
        <input type="checkbox" checked={!!prefs.copy_on_select} onChange={e => onChange({ ...prefs, copy_on_select: e.target.checked || undefined })} />
        <span className="choice-text"><span>{t('Copy what you select, and paste with a right click')}</span>
          <small className="field-help">{t('As PuTTY does. The browser asks once to let Beacon read the clipboard; at an address without https it cannot, and a right click opens its own menu.')}</small></span>
      </label>
    </Modal>
  )
}

// size says how many bytes, as the file managers show it (a machine's here, a pod's in cluster.tsx).
export function size(n: number): string {
  if (n < 1024) return n + ' B'
  if (n < 1 << 20) return (n / 1024).toFixed(1) + ' KiB'
  if (n < 1 << 30) return (n / (1 << 20)).toFixed(1) + ' MiB'
  return (n / (1 << 30)).toFixed(1) + ' GiB'
}

export function join(dir: string, name: string): string {
  return (dir.endsWith('/') ? dir : dir + '/') + name
}

// octal is the permissions of a mode as ls shows it (drwxr-xr-x), in octal: 755.
function octal(mode: string): string {
  let n = 0
  for (const [i, c] of [...mode.slice(1, 10)].entries()) if (c !== '-') n |= 1 << (8 - i)
  return n.toString(8).padStart(3, '0')
}

// putFile writes body to a file of a machine or a pod's container (PUT …/files/content) and reports how much went up; abort
// stops it. It resolves when the file is written, and rejects with what Beacon said.
export function putFile(url: string, body: Blob, progress: (sent: number) => void, signal: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest()
    x.open('PUT', url)
    x.withCredentials = true
    x.setRequestHeader('X-CSRF-Token', csrf())
    x.setRequestHeader('Content-Type', 'application/octet-stream')
    x.upload.onprogress = e => progress(e.loaded)
    x.onload = () => {
      if (x.status >= 200 && x.status < 300) return resolve()
      let text = x.statusText
      try { text = (JSON.parse(x.responseText) as { error?: string }).error ?? text } catch { /* not JSON */ }
      reject(new Error(text))
    }
    x.onerror = () => reject(new Error(x.statusText || 'network error'))
    x.onabort = () => reject(new DOMException('aborted', 'AbortError'))
    signal.addEventListener('abort', () => x.abort())
    x.send(body)
  })
}

type Sending = { name: string; size: number; sent: number }

const editable = 1 << 20 // the largest file the editor opens

// newVisit names a visit of the file manager, whose operations share one connection to the machine and
// one session on record.
function newVisit(): string {
  const b = crypto.getRandomValues(new Uint8Array(12))
  return 'v-' + Array.from(b, x => x.toString(16).padStart(2, '0')).join('')
}

// FileManager browses a machine's files over SFTP as an account: open directories, download, upload
// (several files at once, chosen or dropped, each with its progress), edit a text file, make a directory,
// rename and remove; each is a file transfer on record, and a file edited keeps its diff. One visit (the
// file manager open on a machine as an account) is one session, which ends as the person leaves it.
function FileManager({ machine, account, onClose }: { machine: string; account: string; onClose: () => void }) {
  const { t, format } = useI18n()
  const [path, setPath] = useState('')
  const [listing, setListing] = useState<Listing | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [sending, setSending] = useState<Sending | null>(null)
  const [queued, setQueued] = useState(0)
  const [dropping, setDropping] = useState(false)
  const [editing, setEditing] = useState<string | null>(null) // the file open in the editor
  const stop = useRef<AbortController | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  const upload = useRef<HTMLInputElement>(null)
  const base = '/machines/' + enc(machine) + '/files'
  const visit = useMemo(newVisit, [machine, account])
  // Leaving the file manager, or the page, ends its visit: its connection closes and its session ends.
  useEffect(() => {
    const end = () => {
      void fetch(apiURL(base + '/visits/' + visit), { method: 'DELETE', keepalive: true, credentials: 'same-origin', headers: { 'X-CSRF-Token': csrf() } })
        .catch(() => undefined)
    }
    window.addEventListener('pagehide', end)
    return () => { window.removeEventListener('pagehide', end); end() }
  }, [base, visit])

  async function load(p: string) {
    setBusy(true)
    setError('')
    try {
      const l = await api.get<Listing>(base, { query: { path: p, account, visit } })
      setListing(l)
      setPath(l.path)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  useEffect(() => { void load('') }, [machine, account])

  async function op(body: Record<string, string | boolean>, done: string) {
    try {
      await api.post(base, { ...body, account, visit })
      toast(done)
      await load(path)
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  async function rename(f: FileEntry) {
    const to = await ask({ title: t('Rename {name}', { name: f.name }), label: t('New name'), value: f.name })
    if (to) void op({ op: 'rename', path: join(path, f.name), to: join(path, to) }, t('{name} renamed', { name: f.name }))
  }
  // move renames into another directory, absolute or relative to the one shown
  async function move(f: FileEntry) {
    const dest = await ask({ title: t('Move {name}', { name: f.name }), label: t('To the directory'), value: path, confirmLabel: t('Move') })
    if (!dest) return
    const dir = dest.startsWith('/') ? dest : join(path, dest)
    void op({ op: 'rename', path: join(path, f.name), to: join(dir, f.name) }, t('{name} moved to {path}', { name: f.name, path: dir }))
  }
  async function chmod(f: FileEntry) {
    const mode = await ask({ title: t('Permissions of {name}', { name: f.name }), label: t('Permissions in octal, such as 755 or 0644'), value: octal(f.mode), confirmLabel: t('Change permissions') })
    if (!mode) return
    if (!/^[0-7]{3,4}$/.test(mode)) {
      toast(t('Give the permissions in octal, such as 755 or 0644.'), 'danger')
      return
    }
    void op({ op: 'chmod', path: join(path, f.name), mode }, t('Permissions of {name} changed to {mode}', { name: f.name, mode }))
  }
  // remove deletes a file, or a directory with all it holds once the person knows how much that is
  async function remove(f: FileEntry) {
    const p = join(path, f.name)
    if (f.type !== 'dir') {
      confirm({
        title: t('Delete {name}?', { name: f.name }), consequence: t('The file is deleted from the machine; this cannot be undone.'), confirmLabel: t('Delete'),
        run: () => op({ op: 'remove', path: p }, t('{name} deleted', { name: f.name })),
      })
      return
    }
    try {
      const held = await api.get<Listing>(base, { query: { path: p, account, visit, count: true } })
      if (held.more) {
        toast(t('{name} holds more than {count} entries: delete it in a shell, where the command is on record.', { name: f.name, count: held.count ?? 0 }), 'info')
        return
      }
      confirm({
        title: t('Delete {name} and all it holds?', { name: f.name }),
        consequence: held.count
          ? t('The {count} entries in it go with it, each on record; this cannot be undone.', { count: held.count })
          : t('It is empty.'),
        confirmLabel: t('Delete'),
        run: () => op({ op: 'remove', path: p, recursive: true }, t('{name} deleted', { name: f.name })),
      })
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  // send uploads the files one after another into the directory shown, each with its progress, until one
  // fails or the person cancels.
  async function send(files: File[]) {
    if (files.length === 0 || stop.current) return
    const dir = path
    const ctl = new AbortController()
    stop.current = ctl
    let done = 0
    try {
      for (const [i, file] of files.entries()) {
        setQueued(files.length - i - 1)
        setSending({ name: file.name, size: file.size, sent: 0 })
        await putFile(apiURL(base + '/content', { path: join(dir, file.name), account, visit }), file,
          sent => setSending({ name: file.name, size: file.size, sent }), ctl.signal)
        done++
      }
      toast(files.length === 1 ? t('Uploaded {name}', { name: files[0].name }) : t('Uploaded {count} files', { count: done }))
    } catch (err) {
      toast(ctl.signal.aborted ? t('Upload cancelled; {count} files uploaded before it', { count: done }) : errorText(err), ctl.signal.aborted ? 'info' : 'danger')
    } finally {
      stop.current = null
      setSending(null)
      setQueued(0)
      await load(dir)
    }
  }
  const parent = path.replace(/\/[^/]+\/?$/, '') || '/'
  const dragging = (e: DragEvent) => e.dataTransfer.types.includes('Files')
  return (
    <Drawer open wide title={t('Files on {name}', { name: machine })} subtitle={t('As {account}; every file moved is on record.', { account })} onClose={onClose}>
      <div className={'file-drop' + (dropping ? ' over' : '')}
        onDragOver={e => { if (!dragging(e)) return; e.preventDefault(); setDropping(true) }}
        onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropping(false) }}
        onDrop={e => { if (!dragging(e)) return; e.preventDefault(); setDropping(false); void send([...e.dataTransfer.files]) }}>
        <div className="file-toolbar">
          <form onSubmit={e => { e.preventDefault(); void load(path) }} className="file-path">
            <button type="button" className="button btn-sm icon-only" aria-label={t('Up')} onClick={() => void load(parent)} disabled={path === '/'}><Icon name="arrow-up" size="xs" /></button>
            <input value={path} aria-label={t('Path')} spellCheck={false} onChange={e => setPath(e.target.value)} />
            <button type="submit" className="button btn-sm icon-only" aria-label={t('Refresh')} title={t('Refresh')} disabled={busy}><Icon name="refresh-cw" size="xs" /></button>
          </form>
          <button type="button" className="button btn-sm" onClick={async () => {
            const name = await ask({ title: t('New directory'), label: t('Name of the new directory'), confirmLabel: t('New directory') })
            if (name) void op({ op: 'mkdir', path: join(path, name) }, t('Directory {name} made', { name }))
          }}><Icon name="plus" size="xs" /><span>{t('New directory')}</span></button>
          <button type="button" className="button btn-sm" onClick={() => upload.current?.click()} disabled={!!sending} title={t('Or drop files here')}><Icon name="upload" size="xs" /><span>{t('Upload')}</span></button>
          <input ref={upload} type="file" multiple hidden onChange={e => { void send([...(e.target.files ?? [])]); e.target.value = '' }} />
        </div>
        {sending && (
          <div className="file-progress" role="status">
            <span className="file-progress-name">{t('Uploading {name}', { name: sending.name })}{queued > 0 ? ' · ' + t('{count} more to go', { count: queued }) : ''}</span>
            <progress max={sending.size || 1} value={sending.sent} />
            <span className="muted-text">{size(sending.sent)} / {size(sending.size)}</span>
            <button type="button" className="button btn-sm" onClick={() => stop.current?.abort()}>{t('Cancel')}</button>
          </div>
        )}
        {dropping && <p className="file-drop-hint">{t('Drop the files to upload them to {path}', { path })}</p>}
        {error && <p className="operation-error" role="alert">{error}</p>}
        <table className="mini-table file-table">
          <thead><tr><th>{t('Name')}</th><th>{t('Size')}</th><th className="file-wide">{t('Modified')}</th><th className="file-wide">{t('Permissions')}</th><th /></tr></thead>
          <tbody>
            {(listing?.entries ?? []).map(f => (
              <tr key={f.name}>
                <td>
                  {f.type === 'dir'
                    ? <button type="button" className="link-button" onClick={() => void load(join(path, f.name))}><Icon name="folder" size="xs" /> {f.name}</button>
                    : f.type === 'file' && f.size <= editable
                      ? <button type="button" className="link-button" title={t('Edit {name}', { name: f.name })} onClick={() => setEditing(join(path, f.name))}><Icon name="scroll-text" size="xs" /> {f.name}</button>
                      : <span><Icon name={f.type === 'link' ? 'external-link' : 'scroll-text'} size="xs" /> {f.name}</span>}
                </td>
                <td>{f.type === 'dir' ? '' : size(f.size)}</td>
                <td className="file-wide">{f.modified ? format.dateTime(f.modified) : ''}</td>
                <td className="file-wide"><code className="mono-text">{f.mode}</code></td>
                <td className="file-actions">
                  {f.type === 'file' && <a className="button btn-sm icon-only" aria-label={t('Download {name}', { name: f.name })} title={t('Download {name}', { name: f.name })} href={apiURL(base + '/content', { path: join(path, f.name), account, visit })} download={f.name}><Icon name="download" size="xs" /></a>}
                  {f.type === 'dir' && <a className="button btn-sm icon-only" aria-label={t('Download {name} as an archive', { name: f.name })} title={t('Download {name} as an archive', { name: f.name })} href={apiURL(base + '/archive', { path: join(path, f.name), account, visit })} download={f.name + '.tar.gz'}><Icon name="download" size="xs" /></a>}
                  {f.type === 'file' && f.size <= editable && <button type="button" className="button btn-sm icon-only" aria-label={t('Edit {name}', { name: f.name })} title={t('Edit {name}', { name: f.name })} onClick={() => setEditing(join(path, f.name))}><Icon name="file-text" size="xs" /></button>}
                  <Menu label={t('More for {name}', { name: f.name })} items={[
                    { label: t('Rename'), icon: 'edit', onSelect: () => void rename(f) },
                    { label: t('Move to another directory'), icon: 'folder', onSelect: () => void move(f) },
                    { label: t('Permissions'), icon: 'key-round', onSelect: () => void chmod(f) },
                    { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => void remove(f) },
                  ]} />
                </td>
              </tr>
            ))}
            {listing && listing.entries.length === 0 && <tr><td colSpan={5} className="muted-text">{t('The directory is empty.')}</td></tr>}
            {!listing && busy && <tr><td colSpan={5} className="muted-text">{t('Loading…')}</td></tr>}
          </tbody>
        </table>
      </div>
      {editing && <FileEditor url={apiURL(base + '/content', { path: editing, account, visit })} path={editing} onClose={() => setEditing(null)} onSaved={() => void load(path)} />}
      {confirmDialog}
      {askDialog}
    </Drawer>
  )
}

// FileEditor opens a text file of up to 1 MiB, as its account reads it, and saves it back whole: both are
// file transfers on record, and the save keeps a diff of what changed. A file with CRLF line ends keeps
// them. One that is not UTF-8 text is not opened.
function FileEditor({ url, path, onClose, onSaved }: { url: string; path: string; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const name = path.slice(path.lastIndexOf('/') + 1)
  const [text, setText] = useState<string | null>(null)
  const [first, setFirst] = useState('')
  const [crlf, setCRLF] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()
  useEffect(() => {
    const ctl = new AbortController()
    void (async () => {
      try {
        const r = await fetch(url, { credentials: 'same-origin', signal: ctl.signal })
        if (!r.ok) throw new Error(((await r.json().catch(() => ({}))) as { error?: string }).error ?? r.statusText)
        const bytes = new Uint8Array(await r.arrayBuffer())
        if (bytes.length > editable) throw new Error(t('Only a file of up to 1 MiB opens here; download it instead.'))
        let s: string
        try {
          s = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
        } catch {
          throw new Error(t('It is not UTF-8 text; download it instead.'))
        }
        if (s.includes('\0')) throw new Error(t('It is not UTF-8 text; download it instead.'))
        setCRLF(s.includes('\r\n'))
        const plain = s.replace(/\r\n/g, '\n')
        setFirst(plain)
        setText(plain)
      } catch (err) {
        if (!ctl.signal.aborted) setError(errorText(err))
      }
    })()
    return () => ctl.abort()
  }, [url])
  const dirty = text !== null && text !== first
  function close() {
    if (!dirty) return onClose()
    confirm({ title: t('Discard your changes to {name}?', { name }), consequence: t('What you changed is not saved on the machine.'), confirmLabel: t('Discard'), run: onClose })
  }
  async function save() {
    if (text === null) return
    setBusy(true)
    setError('')
    try {
      await putFile(url, new Blob([crlf ? text.replace(/\n/g, '\r\n') : text]), () => undefined, new AbortController().signal)
      toast(t('{name} saved', { name }))
      setFirst(text)
      onSaved()
      onClose()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open wide title={t('Edit {name}', { name })} onClose={close}
      footer={<>
        <button type="button" className="button" onClick={close} disabled={busy}>{t('Cancel')}</button>
        <button type="button" className="button primary" onClick={() => void save()} disabled={busy || !dirty}>{t('Save')}</button>
      </>}>
      <p className="muted-text mono-text">{path}</p>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {text === null
        ? !error && <p className="muted-text">{t('Loading…')}</p>
        : <textarea className="mono-textarea file-editor" value={text} spellCheck={false} aria-label={t('Edit {name}', { name })}
          onChange={e => setText(e.target.value)}
          onKeyDown={e => { if ((e.metaKey || e.ctrlKey) && e.key === 's') { e.preventDefault(); if (dirty) void save() } }} />}
      <p className="muted-text">{t('Saving writes the whole file back. Its file transfer keeps what changed, as a diff for a text file of up to 256 KiB.')}</p>
      {confirmDialog}
    </Modal>
  )
}
