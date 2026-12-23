// The terminals open on machines: the tabs over the machines' page (SessionTabs), and the sessions themselves
// (TerminalWorkspace), each on a machine as one of its accounts, with reconnect, paste, find and a file
// manager over SFTP. The console's frame holds the workspace, so that the sessions and their screens stay
// while the person is on another page; lib/stage.ts keeps which are open. /terminal?machine=NAME&account=ACCOUNT
// opens one, and ?machine=NAME,NAME one on each. Each is a recorded session.
// Two can sit side by side (split), and what is typed can go to every open one at once, under a banner that
// says so. The font size, the font and the theme are the person's own, kept on their account. A session can be
// shared (share.tsx), and the toolbar says who joined it. A Telnet device opens like any machine, without an
// account to choose (the person signs in at its prompt) or a file manager. What the toolbar opens (files, a
// connection token, the appearance) opens in the panel, and closes with the page.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { DragEvent, FormEvent, KeyboardEvent as ReactKeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { Icon } from '../../icons'
import { api, ApiError, apiURL, csrf, errorText, useResource } from '../../lib/api'
import { bytesText } from '../../lib/bytes'
import { useI18n } from '../../lib/i18n'
import { href, Link, setQuery, useLocation, useQueryParam, workspacePath } from '../../lib/router'
import { closeTerminal, openTerminal, setTerminals, showTerminal, takeRequests, terminalScreen, useTerminals } from '../../lib/stage'
import type { OpenTerminal } from '../../lib/stage'
import { useCan, useMe } from '../../lib/session'
import { defaultFontSize, fontSizes, terminalFonts, terminalThemes, useTerminalPrefs } from '../../lib/terminal-prefs'
import type { TerminalFont, TerminalPrefs, TerminalTheme } from '../../lib/terminal-prefs'
import { Dialog, Field, Menu, Terminal, toast, useAsk, useConfirm, useOpen } from '../../ui'
import type { TerminalEvent, TerminalHandle } from '../../ui'
import { DialogHost } from '../../ui/Modal'
import { ConnectWithClient } from './connect'
import { ShareControls } from './share'
import { tellingNotes } from './tree'
import { enc, isTelnet } from './types'
import type { FileEntry, Listing, Machine, MachineList } from './types'

let nextTab = 1

const shellAccounts = (m?: Machine) => (m?.access ?? []).map(a => a.account)

const connecting: TerminalEvent = { status: 'connecting' }

// over is a session that ended or never began.
const over = (x: OpenTerminal) => x.event.status === 'closed' || x.event.status === 'error'

// unready are the refusals of a machine that is not set up yet, or no longer: its Setup tab has what to run on it.
const unready = new Set(['machine.auth_refused', 'machine.disconnected'])

// ended takes a session a person ended (session.terminated) as closed rather than failed: nothing went
// wrong, and the banner still says who ended it.
const ended = (e: TerminalEvent): TerminalEvent => (e.status === 'error' && e.error?.code === 'session.terminated' ? { ...e, status: 'closed' } : e)

// SessionTabs is the row over the machines' page while a terminal is open: the list, each terminal with its
// state, and the button that opens another. A middle click closes a tab.
export function SessionTabs({ listed, onList, machines }: { listed: boolean; onList: () => void; machines: Machine[] }) {
  const { t } = useI18n()
  const { open, active } = useTerminals()
  const row = useRef<HTMLDivElement>(null)
  const shown = listed ? 0 : active
  useEffect(() => { row.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' }) }, [shown, open.length])
  const byName = useMemo(() => new Map(machines.map(m => [m.name, m])), [machines])
  const press = (go: () => void, close?: () => void) => (e: ReactKeyboardEvent) => {
    if (e.target !== e.currentTarget) return
    if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go() }
    else if (e.key === 'Delete' && close) { e.preventDefault(); close() }
  }
  return (
    <div className="terminal-tabs">
      <div className="terminal-tabs-row" role="tablist" aria-label={t('Open sessions')} ref={row} title={open.length > 1 ? t('Alt+Shift+← or → switches tabs, Alt+Shift+1 to 9 goes to one') : undefined}>
        <div role="tab" className="terminal-tab" aria-selected={listed} tabIndex={0} onClick={onList} onKeyDown={press(onList)}>
          <Icon name="server" size="xs" /><span>{t('Machine list')}</span>
        </div>
        {open.map(x => (
          <div key={x.id} role="tab" className="terminal-tab" aria-selected={x.id === shown} tabIndex={0} onClick={() => showTerminal(x.id)} onKeyDown={press(() => showTerminal(x.id), () => closeTerminal(x.id))}
            onMouseDown={e => { if (e.button === 1) e.preventDefault() }} onAuxClick={e => { if (e.button === 1) { e.preventDefault(); closeTerminal(x.id) } }}>
            <span className={'dot ' + x.event.status} aria-hidden="true" />
            <span title={x.label ? x.machine : undefined}>{x.label ?? x.machine}</span><small>{isTelnet(byName.get(x.machine)) ? 'Telnet' : x.account}</small>
            <button type="button" className="tab-close" aria-label={t('Close {name}', { name: x.machine })} onClick={e => { e.stopPropagation(); closeTerminal(x.id) }}><Icon name="x" size="xs" /></button>
          </div>
        ))}
      </div>
      <NewSession machines={machines} />
    </div>
  )
}

// NewSession is the button after the tabs: a small search of the machines to connect to, each opening a tab
// of its own. The same button, Escape or a click elsewhere closes it.
function NewSession({ machines }: { machines: Machine[] }) {
  const { t } = useI18n()
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const [at, setAt] = useState(0)
  const root = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLUListElement>(null)
  const q = query.trim().toLowerCase()
  const found = useMemo(() => machines
    .filter(m => m.access.length > 0 && [m.name, m.note ?? '', m.address, ...Object.entries(m.labels).map(([k, v]) => k + '=' + v)].some(x => x.toLowerCase().includes(q)))
    .sort((a, b) => Number(!!b.favourite) - Number(!!a.favourite) || a.name.localeCompare(b.name))
    .slice(0, 50), [machines, q])
  const noteOf = useMemo(() => tellingNotes(machines), [machines])
  useEffect(() => {
    if (!open) return
    const away = (e: Event) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [open])
  // near the window's right edge it opens leftwards
  useLayoutEffect(() => {
    const el = root.current?.querySelector<HTMLElement>('.terminal-pick')
    if (open && el && el.getBoundingClientRect().right > innerWidth - 8) el.dataset.end = 'true'
  }, [open])
  useEffect(() => { list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }) }, [at])
  const toggle = () => { setOpen(o => !o); setQuery(''); setAt(0) }
  const connect = (m?: Machine) => {
    if (!m) return
    toggle()
    openTerminal(m.name, undefined, true)
  }
  const keys = (e: ReactKeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (found.length) setAt((at + (e.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length)
    } else if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
      e.preventDefault()
      connect(found[at])
    } else if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      toggle()
      root.current?.querySelector('button')?.focus()
    }
  }
  const label = t('New session')
  return (
    <div className="terminal-new" ref={root}>
      <button type="button" className="icon-btn" aria-haspopup="listbox" aria-expanded={open} aria-label={label} title={label} onClick={toggle}><Icon name="plus" size="sm" /></button>
      {open && (
        <div className="menu-list terminal-pick">
          <label className="search-input-wrap">
            <Icon name="search" size="xs" />
            <input type="search" role="combobox" aria-expanded="true" aria-controls="terminal-pick" aria-activedescendant={found[at] ? 'pick-' + found[at].name : undefined} autoFocus
              value={query} placeholder={t('Search machines')} aria-label={t('Search machines')} onChange={e => { setQuery(e.target.value); setAt(0) }} onKeyDown={keys} />
          </label>
          <ul role="listbox" id="terminal-pick" aria-label={t('Machines')} ref={list}>
            {found.map((m, i) => (
              <li key={m.name} id={'pick-' + m.name} role="option" className="menu-item" aria-selected={i === at} onMouseMove={() => setAt(i)} onClick={() => connect(m)}>
                <Icon name="server" size="xs" /><span>{m.name}</span><small>{noteOf(m) || m.address}</small>
              </li>
            ))}
            {found.length === 0 && <li role="none" className="tree-none">{t('No machines match')}</li>}
          </ul>
        </div>
      )}
    </div>
  )
}

type Tool = 'files' | 'token' | 'appearance'

export function TerminalWorkspace() {
  const { t } = useI18n()
  const me = useMe()
  const keeper = useCan('machines:write')
  const list = useResource<MachineList>('/machines', { interval: 60_000 })
  const showing = workspacePath(new URL(useLocation()).pathname) === '/terminal'
  const wantMachine = useQueryParam('machine')
  const wantAccount = useQueryParam('account')
  const { open: tabs, active, went, waiting } = useTerminals()
  const [prefs, setPrefs] = useTerminalPrefs()
  const fontSize = prefs.font_size || defaultFontSize
  const keep = (next: TerminalPrefs) => setPrefs(next, err => toast(errorText(err), 'danger'))
  const [tool, toggleTool, closeTool] = useOpen<Tool>()
  const [find, setFind] = useState('')
  const [split, setSplit] = useState(false)
  const [panes, setPanes] = useState<[number, number]>([0, 0]) // the terminals left and right while split
  const [broadcast, setBroadcast] = useState(false)
  const handles = useRef(new Map<number, TerminalHandle>())
  const tabsRef = useRef<OpenTerminal[]>([])
  tabsRef.current = tabs
  const activeRef = useRef(active)
  activeRef.current = active
  const broadcastRef = useRef(false)
  broadcastRef.current = broadcast
  const [full, setFull] = useState(false) // the tabs and the terminal fill the screen
  const [ask, askDialog] = useAsk()

  const byName = useMemo(() => new Map((list.data?.machines ?? []).map(m => [m.name, m])), [list.data])
  const [left, right] = panes.map(id => (tabs.some(x => x.id === id) ? id : 0)) // 0: none there

  // While split, the terminal gone to is put in a pane: the empty one, or the one that was in focus.
  const before = useRef(0)
  useLayoutEffect(() => {
    const was = before.current
    before.current = active
    if (!split || !active || left === active || right === active) return
    setPanes(!left ? [active, right] : !right || was === right ? [left, active] : [active, right])
  }, [active, split, left, right])

  const update = (id: number, change: Partial<OpenTerminal>) => setTerminals(now => ({ open: now.open.map(x => (x.id === id ? { ...x, ...change } : x)) }))
  const reconnect = (x: OpenTerminal) => update(x.id, { key: x.key + 1, event: connecting })

  // refocus puts the keyboard back in the terminal in focus after a button took it.
  const refocus = () => window.setTimeout(() => handles.current.get(activeRef.current)?.focus(), 0)

  function toggleSplit() {
    if (!split) {
      const at = tabs.findIndex(x => x.id === active)
      setPanes(at + 1 < tabs.length ? [active, tabs[at + 1].id] : [tabs[at - 1]?.id ?? 0, active]) // the one beside it in the row
    }
    setSplit(!split)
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
    if (!showing || !wantMachine) return
    openTerminal(wantMachine.split(',').filter(Boolean), wantAccount || undefined) // several: a tab each
    setQuery({ machine: null, account: null })
  }, [showing, wantMachine, wantAccount])

  // What was asked for: the terminal already open on that machine, connected again if its session ended, or a
  // new one, as the account named or the first the person may use.
  useEffect(() => {
    if (!waiting || !list.data) return
    const asked = takeRequests()
    setTerminals(now => {
      let { open, active } = now
      for (const x of asked) {
        const on = open.filter(y => !x.another && y.machine === x.machine && (!x.account || y.account === x.account))
        const there = on.find(y => y.id === active) ?? on[0]
        if (there) {
          if (over(there)) open = open.map(y => (y === there ? { ...y, key: y.key + 1, event: connecting } : y))
          active = there.id
          continue
        }
        const accounts = shellAccounts(byName.get(x.machine))
        active = nextTab++
        open = [...open, { id: active, machine: x.machine, account: x.account && (accounts.includes(x.account) || !accounts.length) ? x.account : accounts[0] ?? '', key: 0, event: connecting }]
      }
      return { open, active, waiting: false, went: now.went + 1 }
    })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [waiting, list.data])

  useEffect(() => { if (showing && went) handles.current.get(activeRef.current)?.focus() }, [showing, went])
  useEffect(() => { if (showing) void list.reload(); else closeTool() }, [showing])
  useEffect(() => { if (tabs.length < 2) { setSplit(false); setBroadcast(false) } }, [tabs.length])

  const connected = tabs.filter(x => x.event.status === 'connected').length
  const current = tabs.find(x => x.id === active)
  const accounts = shellAccounts(byName.get(current?.machine ?? ''))
  const currentTelnet = isTelnet(byName.get(current?.machine ?? '')) // signed in to at its prompt; no accounts, no files
  const statusText = (e: TerminalEvent) => ({ connecting: t('Connecting…'), connected: t('Connected'), closed: t('Closed'), error: t('Failed') } as Record<string, string>)[e.status]

  async function paste() {
    try {
      const text = await navigator.clipboard.readText()
      if (current) handles.current.get(current.id)?.paste(text)
      refocus()
    } catch {
      toast(t('The browser blocked the clipboard. Paste with Ctrl+Shift+V or the context menu.'), 'info')
    }
  }

  async function renameTab(x: OpenTerminal) {
    const label = await ask({ title: t('Rename this tab'), label: t('Name of the tab'), value: x.label ?? x.machine, confirmLabel: t('Rename') })
    if (label) update(x.id, { label })
    refocus()
  }

  // What opens in the panel has no place in a full screen, which it leaves first.
  function leaveFull() {
    if (document.fullscreenElement) void document.exitFullscreen()
  }
  function openTool(x: Tool) {
    leaveFull()
    toggleTool(x)
  }

  // The tabs and the terminal fill the screen and leave it; Escape leaves it too, as the browser has it.
  function toggleFull() {
    const area = terminalScreen().closest('.machines-page')
    if (document.fullscreenElement) void document.exitFullscreen()
    else if (area?.requestFullscreen) void area.requestFullscreen().catch(() => toast(t('The browser did not let the terminal fill the screen.'), 'info'))
    else toast(t('The browser did not let the terminal fill the screen.'), 'info')
    refocus()
  }
  useEffect(() => {
    const changed = () => setFull(!!document.fullscreenElement?.contains(terminalScreen()))
    document.addEventListener('fullscreenchange', changed)
    return () => document.removeEventListener('fullscreenchange', changed)
  }, [])

  // Alt+Shift+← and → show the tab before and after, Alt+Shift+1 to 9 the tab of that place, even while
  // a terminal has the keyboard: the shell never sees them.
  useEffect(() => {
    if (!showing) return
    const keys = (e: KeyboardEvent) => {
      const all = tabsRef.current
      if (!e.altKey || !e.shiftKey || e.ctrlKey || e.metaKey || all.length === 0 || !terminalScreen().closest('.machines-page')?.contains(e.target as Node)) return
      const at = all.findIndex(x => x.id === activeRef.current)
      const to = e.code === 'ArrowRight' ? (at + 1) % all.length
        : e.code === 'ArrowLeft' ? (at - 1 + all.length) % all.length
          : /^Digit[1-9]$/.test(e.code) ? Number(e.code.slice(5)) - 1 : -1
      if (to < 0 || to >= all.length) return
      e.preventDefault()
      e.stopPropagation()
      showTerminal(all[to].id)
    }
    window.addEventListener('keydown', keys, true)
    return () => window.removeEventListener('keydown', keys, true)
  }, [showing])

  const screen = (
    <DialogHost.Provider value={document.body}>
      {showing && current && (
        <div className="terminal-toolbar">
          {currentTelnet
            ? <span className="pill-status warning" title={t('Telnet is not encrypted')}>Telnet</span>
            : (
              <label>
                <span className="sr-only">{t('Account')}</span>
                <select value={current.account} aria-label={t('Account')} onChange={e => update(current.id, { account: e.target.value, key: current.key + 1, event: connecting })}>
                  {(accounts.includes(current.account) ? accounts : [current.account, ...accounts]).map(a => <option key={a} value={a}>{a}</option>)}
                </select>
              </label>
            )}
          <span className={'pill-status ' + (current.event.status === 'connected' ? 'success' : current.event.status === 'error' ? 'danger' : 'neutral')}>{statusText(current.event)}</span>
          {current.event.sessionId && <Link href={href('/sessions/' + enc(current.event.sessionId))} className="muted-text terminal-session" title={current.event.sessionId}>{current.event.sessionId}</Link>}
          <span className="toolbar-gap" />
          <form className="terminal-find" onSubmit={(e: FormEvent) => { e.preventDefault(); handles.current.get(current.id)?.findNext(find) }}>
            <input type="search" value={find} placeholder={t('Find')} aria-label={t('Find in the terminal')} onChange={e => setFind(e.target.value)} />
          </form>
          <span className="toolbar-group terminal-font">
            <button type="button" className="button btn-sm icon-only" aria-label={t('Smaller text')} onClick={() => keep({ ...prefs, font_size: Math.max(fontSizes.min, fontSize - 1) })}><Icon name="minus" size="xs" /></button>
            <span className="font-size" aria-live="polite">{fontSize}</span>
            <button type="button" className="button btn-sm icon-only" aria-label={t('Larger text')} onClick={() => keep({ ...prefs, font_size: Math.min(fontSizes.max, fontSize + 1) })}><Icon name="plus" size="xs" /></button>
          </span>
          <button type="button" className="button btn-sm" onClick={() => reconnect(current)}><Icon name="refresh-cw" size="xs" /><span>{t('Reconnect')}</span></button>
          {!currentTelnet && <button type="button" className="button btn-sm" aria-expanded={tool === 'files'} onClick={() => openTool('files')}><Icon name="folder" size="xs" /><span>{t('Files')}</span></button>}
          {current.event.status === 'connected' && current.event.sessionId && (
            <span onClickCapture={leaveFull}><ShareControls id={current.event.sessionId} owner={me.username ? 'user:' + me.username : ''} participants={current.event.participants ?? []} compact /></span>
          )}
          <Menu label={t('More for this terminal')} items={[
            { label: t('Paste'), icon: 'copy', onSelect: () => void paste() },
            { label: t('Duplicate tab'), icon: 'plus', onSelect: () => openTerminal(current.machine, current.account, true) },
            { label: t('Rename this tab'), icon: 'edit', onSelect: () => void renameTab(current) },
            { label: full ? t('Leave full screen') : t('Full screen'), icon: full ? 'minimize' : 'maximize', onSelect: toggleFull },
            { label: split ? t('One tab at a time') : t('Side by side'), icon: 'layout-dashboard', disabled: !split && tabs.length < 2, onSelect: () => { toggleSplit(); refocus() } },
            { label: broadcast ? t('Stop broadcasting') : t('Broadcast input'), icon: 'radio-tower', disabled: !broadcast && tabs.length < 2, onSelect: () => { setBroadcast(b => !b); refocus() } },
            { label: t('Terminal appearance'), icon: 'sliders', onSelect: () => openTool('appearance') },
            { label: t('Get connection token'), icon: 'key-round', onSelect: () => openTool('token') },
          ]} />
        </div>
      )}
      {broadcast && (
        <div className="terminal-banner warning" role="status">
          <Icon name="radio-tower" size="xs" />
          <span>{t('What you type goes to all {count} connected sessions.', { count: connected })}</span>
          <button type="button" className="button btn-sm" onClick={() => setBroadcast(false)}>{t('Stop broadcasting')}</button>
        </div>
      )}
      {current && over(current) && current.event.error && (
        <div className="terminal-banner" role="alert">
          <Icon name="circle-alert" size="xs" />
          <span>{current.event.error.text}</span>
          {current.event.error.code && <code className="mono-text">{current.event.error.code}</code>}
          {keeper && unready.has(current.event.error.code ?? '') && <Link className="button btn-sm" href={href('/machines/' + enc(current.machine) + '?tab=setup')} onClick={leaveFull}><span>{t('Set up machine')}</span></Link>}
        </div>
      )}
      {current?.event.status === 'closed' && (
        <div className="terminal-banner info" role="status">
          <Icon name="info" size="xs" />
          <span>{t('The session has ended. Press Enter in the terminal, or Reconnect, to open a new one.')}</span>
        </div>
      )}
      {waiting && list.error && <p className="terminal-banner" role="alert"><Icon name="circle-alert" size="xs" /><span>{errorText(list.error)}</span></p>}
      <div className={'terminal-stage' + (split ? ' split' : '')}>
        {split && !right && (
          <div className="terminal-slot right empty-pane"><p className="muted-text">{t('Choose a machine, or a tab, to show it here.')}</p></div>
        )}
        {tabs.map(x => {
          const side = split ? (x.id === left ? 'left' : x.id === right ? 'right' : '') : ''
          return (
            <div key={x.id} className={'terminal-slot' + (side ? ' ' + side : '') + (split && x.id === active ? ' focused' : '')}
              hidden={split ? !side : x.id !== active} onMouseDown={() => { if (x.id !== active) setTerminals({ active: x.id }) }}>
              <Terminal machine={x.machine} account={x.account} csrf={csrf()} fontSize={fontSize} fontFamily={prefs.font_family} theme={prefs.theme || 'dark'} copyOnSelect={prefs.copy_on_select} connectKey={x.key}
                label={isTelnet(byName.get(x.machine)) ? t('Telnet terminal on {name}', { name: x.machine }) : t('SSH terminal on {name}', { name: x.machine })}
                failedText={t('The browser terminal could not open a session on the machine')}
                onEvent={e => update(x.id, { event: ended(e) })}
                onInput={text => {
                  // Enter in a tab whose session ended opens a new one there, as Reconnect does
                  const tab = tabsRef.current.find(y => y.id === x.id)
                  if (tab?.event.status === 'closed' && text === '\r') reconnect(tab)
                  else typed(x.id, text)
                }}
                onHandle={h => { if (h) handles.current.set(x.id, h); else handles.current.delete(x.id) }} />
            </div>
          )
        })}
      </div>
      {askDialog}
    </DialogHost.Provider>
  )
  const on = current && current.machine + '/' + current.account
  return (
    <>
      {createPortal(screen, terminalScreen())}
      {showing && current && tool === 'files' && !currentTelnet && <FileManager key={on} machine={current.machine} account={current.account} onClose={() => { closeTool(); refocus() }} />}
      {showing && current && tool === 'token' && <ConnectWithClient key={on} machine={current.machine} accounts={accounts} account={current.account} onClose={() => { closeTool(); refocus() }} />}
      {showing && tool === 'appearance' && <Appearance prefs={prefs} onChange={keep} onClose={() => { closeTool(); refocus() }} />}
    </>
  )
}

// Appearance chooses the terminal's font size, font and theme: each tab shows a choice at once, and the
// person's account keeps it, for every browser they sign in to.
function Appearance({ prefs, onChange, onClose }: { prefs: TerminalPrefs; onChange: (next: TerminalPrefs) => void; onClose: () => void }) {
  const { t } = useI18n()
  const themeNames: Record<TerminalTheme, string> = {
    '': '', 'dark': t('Dark'), 'light': t('Light'), 'solarized-dark': t('Solarized dark'),
    'solarized-light': t('Solarized light'), 'high-contrast': t('High contrast'),
  }
  const sizes = Array.from({ length: fontSizes.max - fontSizes.min + 1 }, (_, i) => fontSizes.min + i)
  return (
    <Dialog title={t('Terminal appearance')} onClose={onClose}
      footer={<button type="button" className="button" onClick={() => onChange({})}>{t('Reset')}</button>}>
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
        <select id="term-theme" value={prefs.theme || 'dark'} onChange={e => onChange({ ...prefs, theme: e.target.value as TerminalTheme })}>
          {terminalThemes.filter(Boolean).map(th => <option key={th} value={th}>{themeNames[th]}</option>)}
        </select>
      </Field>
      <label className="choice">
        <input type="checkbox" checked={!!prefs.copy_on_select} onChange={e => onChange({ ...prefs, copy_on_select: e.target.checked || undefined })} />
        <span className="choice-text"><span>{t('Copy what you select, and paste with a right click')}</span>
          <small className="field-help">{t('The browser asks once for the clipboard, and only over https.')}</small></span>
      </label>
    </Dialog>
  )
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
      let said: { code?: string; error?: string } = {}
      try { said = JSON.parse(x.responseText) as typeof said } catch { /* not JSON */ }
      reject(new ApiError(x.status, said.code ?? '', said.error ?? x.statusText))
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
// file manager open on a machine as an account) is one session, which ends as the person leaves it. Everything
// is done in the directory listed, whatever is typed in the path field and not gone to.
function FileManager({ machine, account, onClose }: { machine: string; account: string; onClose: () => void }) {
  const { t, format } = useI18n()
  const [typed, setTyped] = useState('') // the path field; path is the directory listed
  const [listing, setListing] = useState<Listing | null>(null)
  const path = listing?.path ?? ''
  const here = useRef('') // path, for what ends after the person went on to another directory
  const asked = useRef(0) // the directory asked for last, whose answer counts
  const field = useRef<HTMLInputElement>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [sending, setSending] = useState<Sending | null>(null)
  const [queued, setQueued] = useState(0)
  const [dropping, setDropping] = useState(false)
  const [editing, edit, closeEditor] = useOpen<string>() // the file open in the editor
  const stop = useRef<AbortController | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const [ask, askDialog] = useAsk()
  const chooser = useRef<HTMLInputElement>(null)
  const base = '/machines/' + enc(machine) + '/files'
  const visit = useMemo(newVisit, [machine, account])
  const sent = useRef<Promise<void>>(Promise.resolve()) // the upload under way, which goes on once this is closed
  // Leaving the file manager, or the page, ends its visit: its connection closes and its session ends.
  useEffect(() => {
    const end = () => {
      void fetch(apiURL(base + '/visits/' + visit), { method: 'DELETE', keepalive: true, credentials: 'same-origin', headers: { 'X-CSRF-Token': csrf() } })
        .catch(() => undefined)
    }
    window.addEventListener('pagehide', end)
    return () => { window.removeEventListener('pagehide', end); void sent.current.then(end) }
  }, [base, visit])

  async function load(p: string) {
    const turn = ++asked.current
    const before = field.current?.value
    setBusy(true)
    setError('')
    try {
      const l = await api.get<Listing>(base, { query: { path: p, account, visit } })
      if (turn !== asked.current) return
      here.current = l.path
      setListing(l)
      setTyped(now => (now === before ? l.path : now)) // what was typed meanwhile stays
    } catch (err) {
      if (turn === asked.current) setError(errorText(err))
    } finally {
      if (turn === asked.current) setBusy(false)
    }
  }
  useEffect(() => { void load('') }, [machine, account])

  async function op(body: Record<string, string | boolean>, done: string) {
    try {
      await api.post(base, { ...body, account, visit })
      toast(done)
      await load(here.current)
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
    const mode = await ask({ title: t('Permissions of {name}', { name: f.name }), label: t('Permissions (octal)'), value: octal(f.mode), confirmLabel: t('Change permissions') })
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
        title: t('Delete {name}?', { name: f.name }), consequence: t('{path} is deleted from the machine, which cannot be undone.', { path: p }), confirmLabel: t('Delete'),
        run: () => op({ op: 'remove', path: p }, t('{name} deleted', { name: f.name })),
      })
      return
    }
    try {
      const held = await api.get<Listing>(base, { query: { path: p, account, visit, count: true } })
      if (held.more) {
        toast(t('{name} holds more than {count} entries: delete it in a shell.', { name: f.name, count: held.count ?? 0 }), 'info')
        return
      }
      confirm({
        title: t('Delete {name}?', { name: f.name }),
        consequence: held.count
          ? t('{path} and its {count} entries are deleted, which cannot be undone.', { path: p, count: held.count })
          : t('{path} is empty.', { path: p }),
        confirmLabel: t('Delete'),
        run: () => op({ op: 'remove', path: p, recursive: true }, t('{name} deleted', { name: f.name })),
      })
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  // send uploads the files one after another into the directory shown, each with its progress, until one
  // fails or the person cancels.
  function send(files: File[]) {
    if (files.length > 0 && !stop.current && listing) sent.current = upload(files)
  }
  async function upload(files: File[]) {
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
      toast(ctl.signal.aborted ? t('Upload cancelled after {count} files', { count: done }) : errorText(err), ctl.signal.aborted ? 'info' : 'danger')
    } finally {
      stop.current = null
      setSending(null)
      setQueued(0)
      await load(here.current)
    }
  }
  const parent = path.replace(/\/[^/]+\/?$/, '') || '/'
  const dragging = (e: DragEvent) => !!listing && e.dataTransfer.types.includes('Files')
  return (
    <Dialog wide tall title={t('Files on {name}', { name: machine })} subtitle={t('As {account}', { account })} onClose={onClose}>
      <div className={'file-drop' + (dropping ? ' over' : '')}
        onDragOver={e => { if (!dragging(e)) return; e.preventDefault(); setDropping(true) }}
        onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropping(false) }}
        onDrop={e => { if (!dragging(e)) return; e.preventDefault(); setDropping(false); send([...e.dataTransfer.files]) }}>
        <div className="file-toolbar">
          <form data-free onSubmit={e => { e.preventDefault(); void load(typed) }} className="file-path">
            <button type="button" className="button btn-sm icon-only" aria-label={t('Up')} onClick={() => void load(parent)} disabled={!listing || path === '/'}><Icon name="arrow-up" size="xs" /></button>
            <input ref={field} value={typed} aria-label={t('Path')} spellCheck={false} onChange={e => setTyped(e.target.value)} />
            <button type="submit" className="button btn-sm icon-only" aria-label={t('Refresh')} title={t('Refresh')} disabled={busy}><Icon name="refresh-cw" size="xs" /></button>
          </form>
          <button type="button" className="button btn-sm" disabled={!listing} onClick={async () => {
            const name = await ask({ title: t('New directory'), label: t('Name of the new directory'), confirmLabel: t('New directory') })
            if (name) void op({ op: 'mkdir', path: join(path, name) }, t('Directory {name} made', { name }))
          }}><Icon name="plus" size="xs" /><span>{t('New directory')}</span></button>
          <button type="button" className="button btn-sm" onClick={() => chooser.current?.click()} disabled={!!sending || !listing} title={t('Or drop files here')}><Icon name="upload" size="xs" /><span>{t('Upload')}</span></button>
          <input ref={chooser} type="file" multiple hidden onChange={e => { send([...(e.target.files ?? [])]); e.target.value = '' }} />
        </div>
        {sending && (
          <div className="file-progress" role="status">
            <span className="file-progress-name">{t('Uploading {name}', { name: sending.name })}{queued > 0 ? ' · ' + t('{count} more to go', { count: queued }) : ''}</span>
            <progress max={sending.size || 1} value={sending.sent} />
            <span className="muted-text">{bytesText(sending.sent)} / {bytesText(sending.size)}</span>
            <button type="button" className="button btn-sm" onClick={() => stop.current?.abort()}>{t('Cancel')}</button>
          </div>
        )}
        {dropping && <p className="file-drop-hint">{t('Drop the files to upload them to {path}', { path })}</p>}
        {error && <p className="operation-error" role="alert">{error}</p>}
        {(listing || !error) && <table className="mini-table file-table">
          <thead><tr><th>{t('Name')}</th><th>{t('Size')}</th><th className="file-wide">{t('Modified')}</th><th className="file-wide">{t('Permissions')}</th><th /></tr></thead>
          <tbody>
            {(listing?.entries ?? []).map(f => (
              <tr key={f.name}>
                <td>
                  {f.type === 'dir'
                    ? <button type="button" className="link-button" onClick={() => void load(join(path, f.name))}><Icon name="folder" size="xs" /> {f.name}</button>
                    : f.type === 'file' && f.size <= editable
                      ? <button type="button" className="link-button" title={t('Edit {name}', { name: f.name })} onClick={() => edit(join(path, f.name))}><Icon name="scroll-text" size="xs" /> {f.name}</button>
                      : <span><Icon name={f.type === 'link' ? 'external-link' : 'scroll-text'} size="xs" /> {f.name}</span>}
                </td>
                <td>{f.type === 'file' ? bytesText(f.size) : ''}</td>
                <td className="file-wide">{f.modified ? format.dateTime(f.modified) : ''}</td>
                <td className="file-wide"><code className="mono-text">{f.mode}</code></td>
                <td className="file-actions">
                  {f.type === 'file' && <a className="button btn-sm icon-only" aria-label={t('Download {name}', { name: f.name })} title={t('Download {name}', { name: f.name })} href={apiURL(base + '/content', { path: join(path, f.name), account, visit })} download={f.name}><Icon name="download" size="xs" /></a>}
                  {f.type === 'dir' && <a className="button btn-sm icon-only" aria-label={t('Download {name} as an archive', { name: f.name })} title={t('Download {name} as an archive', { name: f.name })} href={apiURL(base + '/archive', { path: join(path, f.name), account, visit })} download={f.name + '.tar.gz'}><Icon name="download" size="xs" /></a>}
                  {f.type === 'file' && f.size <= editable && <button type="button" className="button btn-sm icon-only" aria-label={t('Edit {name}', { name: f.name })} title={t('Edit {name}', { name: f.name })} onClick={() => edit(join(path, f.name))}><Icon name="file-text" size="xs" /></button>}
                  <Menu label={t('More for {name}', { name: f.name })} items={[
                    { label: t('Rename'), icon: 'edit', onSelect: () => void rename(f) },
                    { label: t('Move'), icon: 'folder', onSelect: () => void move(f) },
                    { label: t('Permissions'), icon: 'key-round', onSelect: () => void chmod(f) },
                    { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => void remove(f) },
                  ]} />
                </td>
              </tr>
            ))}
            {listing && listing.entries.length === 0 && <tr><td colSpan={5} className="muted-text">{t('The directory is empty.')}</td></tr>}
            {!listing && busy && <tr><td colSpan={5} className="muted-text">{t('Loading…')}</td></tr>}
          </tbody>
        </table>}
      </div>
      {editing && <FileEditor url={apiURL(base + '/content', { path: editing, account, visit })} path={editing} onClose={closeEditor} onSaved={() => void load(here.current)} />}
      {confirmDialog}
      {askDialog}
    </Dialog>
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
  useEffect(() => {
    const ctl = new AbortController()
    void (async () => {
      try {
        const r = await fetch(url, { credentials: 'same-origin', signal: ctl.signal })
        if (!r.ok) {
          const said = (await r.json().catch(() => ({}))) as { code?: string; error?: string }
          throw new ApiError(r.status, said.code ?? '', said.error ?? r.statusText)
        }
        const bytes = new Uint8Array(await r.arrayBuffer())
        if (bytes.length > editable) throw new Error(t('Over 1 MiB: download it instead.'))
        let s: string
        try {
          s = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
        } catch {
          throw new Error(t('Not UTF-8 text: download it instead.'))
        }
        if (s.includes('\0')) throw new Error(t('Not UTF-8 text: download it instead.'))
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
    <Dialog wide tall title={t('Edit {name}', { name })} subtitle={path} onClose={onClose}
      footer={<button type="submit" form="file-editor" className="button primary" disabled={busy || !dirty}>{t('Save')}</button>}>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {text === null
        ? !error && <p className="muted-text">{t('Loading…')}</p>
        : (
          <form id="file-editor" onSubmit={e => { e.preventDefault(); void save() }}>
            <textarea className="mono-textarea file-editor" value={text} spellCheck={false} autoFocus aria-label={t('Edit {name}', { name })}
              onChange={e => setText(e.target.value)}
              onKeyDown={e => { if ((e.metaKey || e.ctrlKey) && e.key === 's') { e.preventDefault(); if (dirty) e.currentTarget.form?.requestSubmit() } }} />
          </form>
        )}
    </Dialog>
  )
}
