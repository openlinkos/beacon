// Machines and the terminals open on them, one page. The list has the machine groups and the
// favourites at its left, once there are any, as JumpServer's has its nodes: a name shows its machines. A terminal
// has the machines themselves there, as Luna does (tree.ts has both trees): one connects, or goes to the terminal open on it, and leads back
// to the list from there. Over all of it, once a terminal is open, stand a tab for the list and one for each
// terminal (terminal.tsx has those).
// A machine's row opens its own page (/machines/:name), with tabs as JumpServer's asset has them: what it is,
// its accounts, who may use it, its sessions and its commands, how it is set up and its settings' history. One
// just added opens at what is left to do on it. A Telnet device has no host key or setup to show, says plainly
// that Telnet is not encrypted, and shows instead whether Beacon keeps the login it signs in with, which a
// person sets and nobody reads back.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, refresh, say, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { openRow, shut } from '../../lib/panels'
import { href, Link, navigate, setQuery, useFormLink, useQueryParam } from '../../lib/router'
import { listAddress } from '../../navigation'
import { openTerminal, takeScreen, toMachines, useTerminals } from '../../lib/stage'
import { useCalled, useCan, useMe } from '../../lib/session'
import { Card, DataTable, Dialog, EmptyState, Field, Fold, FormProblem, HeartbeatBar, Mark, Menu, Moment, ObjectPage, PageHeader, SkeletonRows, Tag, Tree, Who, copyText, toast, useConfirm, useDraft, useNarrow, useOpen } from '../../ui'
import type { Beat, Column, Labels, MenuItem, TreeNode } from '../../ui'
import { SecurityEventTable } from '../monitoring/security-events'
import { placeAddress } from '../platform/entries'
import { VaultSource, linkError, useVaultSource } from '../vault/link'
import { MachineMetrics } from '../monitoring/machine-metrics'
import { CollectionDialog, CollectorState, Share, collectorWord, useCollectorActions } from './collector'
import { ConnectWithClient } from './connect'
import { ImportMachines } from './import'
import { LoginKept } from './login'
import { barredBy } from './reach'
import { CommandTable } from './records'
import { SessionPage, SessionTable } from './sessions'
import { SessionTabs } from './terminal'
import { ALL, FAV, NONE, descendants, groupTree, leafOf, machineTree, tellingNotes } from './tree'
import { databaseText, enc, isTelnet, labelsText, protocolText, ruleName } from './types'
import type { AccessRule, Connectivity as ConnectivityCheck, ConnectivityRun, MachineAccount, MachineAccountView, MachineDatabase, MachineDetail, MachineGroup, MachineList, Machine, Reacher, SSHState } from './types'

// setFavourite stars a machine for the person, or takes the star away, and says so.
async function setFavourite(t: (s: string, v?: Record<string, string | number>) => string, m: Machine, on: boolean): Promise<void> {
  try {
    if (on) await api.put('/machines/' + enc(m.name) + '/favourite')
    else await api.del('/machines/' + enc(m.name) + '/favourite')
  } catch (err) {
    toast(errorText(err), 'danger')
  }
}

// MachineMark is a machine's icon: a server, or a network device on Telnet.
function MachineMark({ m, size }: { m: Machine; size: 'sm' | 'lg' }) {
  return <Mark icon={isTelnet(m) ? 'network' : 'server'} size={size} quiet={size === 'sm'} />
}

// Star is the button that stars a machine, or takes its star away.
function Star({ m, onChange }: { m: Machine; onChange: () => void }) {
  const { t } = useI18n()
  const label = m.favourite ? t('Remove from favourites') : t('Add to favourites')
  return (
    <button type="button" className={'star-button' + (m.favourite ? ' on' : '')} aria-pressed={!!m.favourite} aria-label={label} title={label}
      onClick={async e => { e.stopPropagation(); await setFavourite(t, m, !m.favourite); onChange() }}>
      <Icon name="star" size="xs" />
    </button>
  )
}

// TelnetWarning says what a Telnet device is, wherever one is added or shown.
function TelnetWarning() {
  const { t } = useI18n()
  return (
    <div className="check-result bad" role="note">
      <Icon name="circle-alert" size="xs" />
      <div className="check-result-body">
        <strong>{t('Telnet is not encrypted')}</strong>
        <p>{t('Anyone on the network path can read what passes, passwords included.')}</p>
      </div>
    </div>
  )
}

// AccountNames is a machine's accounts on one line, the first few and how many more, all on hover.
function AccountNames({ names }: { names: string[] }) {
  const shown = names.slice(0, 3).join(', ') + (names.length > 3 ? ' +' + (names.length - 3) : '')
  return <span className="account-names" title={names.join(', ')}>{shown}</span>
}

function ConnectionPill({ m }: { m: Machine }) {
  const { t } = useI18n()
  if (m.gateway) {
    return <span className="pill-status neutral" title={t('Beacon reaches it through the gateway {name}', { name: m.gateway })}><Icon name="network" size="xs" />{t('via {name}', { name: m.gateway })}</span>
  }
  if (!m.connector) return <span className="pill-status neutral"><Icon name="radio" size="xs" />{t('Direct')}</span>
  return m.connected
    ? <span className="pill-status success"><Icon name="check-circle" size="xs" />{t('Connected')}</span>
    : <span className="pill-status danger"><Icon name="circle-alert" size="xs" />{t('Disconnected')}</span>
}

// Connectivity is a machine's last check of SSH, as Beacon keeps it (its own every few minutes, or
// someone's Check SSH), with what it means and when on hover; or one running from the table now.
function Connectivity({ m, check }: { m: Machine; check?: Check | 'checking' | string }) {
  const { t } = useI18n()
  if (check === 'checking') return <span className="pill-status neutral">{t('Checking…')}</span>
  if (typeof check === 'string') return <span className="pill-status danger" title={check}>{t('Failed')}</span>
  const c = check ?? m.connectivity
  if (!c) return <span className="muted-text">{t('Not checked')}</span>
  return <CheckPill c={c} telnet={isTelnet(m)} />
}

// failing is whether a check was made and did not find the machine ready.
const failing = (c?: ConnectivityCheck) => !!c && c.status !== 'ready'

// checkName is an outcome of Check SSH in a word or two: Ready, where it stopped, or Failed for one this
// console does not know yet.
export function checkName(t: (text: string) => string, status: string): string {
  if (status === 'ready') return t('Ready')
  return checkNames[status] ? t(checkNames[status]) : t('Failed')
}

// CheckPill is a check's outcome: Ready, or where it stopped, with what it means and when on hover.
function CheckPill({ c, telnet }: { c: ConnectivityCheck; telnet?: boolean }) {
  const { t, format } = useI18n()
  const words = (telnet && telnetCheckWords[c.status]) || checkWords[c.status]
  const title = (words ? t(words) + ' ' : '') + t('Checked {when}.', { when: format.relative(c.checked_at) })
  return <span className={'pill-status ' + (c.status === 'ready' ? 'success' : 'danger')} title={title}>{checkName(t, c.status)}</span>
}

// CheckHistory is an account's checks as a bar, one mark for each run of the same outcome (the last 30, over
// 30 days), the latest on the right.
function CheckHistory({ runs }: { runs: ConnectivityRun[] }) {
  const { t, format } = useI18n()
  const word = (s: string) => checkName(t, s)
  const beats: Beat[] = runs.map(r => ({
    status: r.status === 'ready' ? 'up' : 'down', time: r.to,
    tip: r.checks === 1
      ? t('{status} at {time}', { status: word(r.status), time: format.dateTime(r.to) })
      : t('{status} from {from} to {to}, {count} checks', { status: word(r.status), from: format.dateTime(r.from), to: format.dateTime(r.to), count: r.checks }),
  }))
  return <HeartbeatBar beats={beats} max={30} label={t('Its checks: {count} runs of the same outcome', { count: runs.length })} />
}

// MachinesPage shows the list, with the machine selected in the panel, or the terminals.
export function MachinesPage({ selected, session, terminals = false }: { selected?: string; session?: string; terminals?: boolean }) {
  const { t, format } = useI18n()
  const called = useCalled()
  const manage = useCan('machines:write')
  const writer = manage
  // The accounts a machine's row names: those the person may sign in as, or all for who looks after them.
  const accountsShown = (m: Machine) => manage ? m.accounts.map(a => a.name) : m.accounts.map(a => a.name).filter(n => m.access.some(g => g.account === n))
  const ssh = useCan('machines:ssh')
  const list = useResource<MachineList>('/machines', { interval: 30_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const asked = useQueryParam('group') || ALL
  const state = useQueryParam('state')
  const label = useQueryParam('label')
  const connectivity = useQueryParam('connectivity')
  // the form open: a machine to add, a file to import, a group ('group:' and its ID, none for a
  // new one) or a change to the machines chosen in the table ('change:' and what is changed)
  const [form, toggleForm, closeForm] = useOpen<string>()
  const [confirm, confirmDialog] = useConfirm()
  const channel = useResource<SSHState>('/ssh')
  const me = useMe()
  // the outcome of Check SSH on the machines chosen in the table, by name: as it came, or what failed
  const [checks, setChecks] = useState<Record<string, Check | 'checking' | string>>({})
  // the machines chosen in the table that are being changed, and how to clear the choice after
  const [chosen, setChosen] = useState<{ names: string[]; done: () => void }>({ names: [], done: () => undefined })
  const change = (kind: BulkKind, rows: Machine[], done: () => void) => {
    setChosen({ names: rows.map(m => m.name), done })
    toggleForm('change:' + kind)
  }

  const machines = useMemo(() => list.data?.machines ?? [], [list.data])
  const allGroups = useMemo(() => groups.data?.groups ?? [], [groups.data])
  const paths = useMemo(() => new Map(allGroups.map(g => [g.id, g.path])), [allGroups])
  // a group that is no more narrows nothing
  const starless = !!list.data && asked === FAV && allGroups.length === 0 && !machines.some(m => m.favourite)
  const group = !groups.data || [ALL, NONE, FAV].includes(asked) && !starless || paths.has(asked) ? asked : ALL
  const noteOf = useMemo(() => tellingNotes(machines), [machines])
  const person = me.kind === 'person'
  // The terminals: which are open, the one shown, and the way back to the list as it was filtered.
  const mayConnect = person && ssh
  const barred = barredBy(me)
  const { open, active, waiting } = useTerminals()
  const shell = terminals ? open.find(x => x.id === active) : undefined
  const wanted = useQueryParam('machine')
  const back = useRef('')
  if (!terminals) back.current = selected ? listAddress()?.search ?? '' : location.search
  const toList = (search = back.current) => toMachines('/machines' + search)
  const nothing = terminals && open.length === 0 && !waiting && !wanted
  useEffect(() => { if (nothing) toList() }, [nothing]) // the last one closed, or none was asked for
  useEffect(() => { closeForm(); setOver(false) }, [terminals])
  useFormLink('add', () => { if (!form) toggleForm('add') }, writer)

  // The tree at the left, the list's or the terminals', each folded away with one button as the browser
  // remembers; in a narrow window over what is beside it, until something is chosen in it.
  const beside = terminals && !nothing // a terminal is on show, not the list
  const small = useNarrow()
  const [folds, setFolds] = useState(() => ({ list: localStorage.getItem('beacon-machine-groups') === 'folded', terminals: localStorage.getItem('beacon-machine-tree') === 'folded' }))
  const folded = beside ? folds.terminals : folds.list
  const [over, setOver] = useState(false)
  const fold = () => {
    if (small) return setOver(!over)
    localStorage.setItem(beside ? 'beacon-machine-tree' : 'beacon-machine-groups', folded ? 'open' : 'folded')
    setFolds({ ...folds, [beside ? 'terminals' : 'list']: !folded })
  }
  const live = useMemo(() => new Set(open.filter(x => x.event.status === 'connected' || x.event.status === 'connecting').map(x => x.machine)), [open])
  const nodes = useMemo(() => beside
    ? machineTree(t, allGroups, machines, { person, live, onStar: m => void setFavourite(t, m, !m.favourite).then(list.reload) })
    : groupTree(t, allGroups, machines, { person, empty: writer }), [beside, t, allGroups, machines, person, writer, live])
  const unfolded = useMemo(() => [FAV, ALL, ...((beside ? machines : allGroups).length <= 40 ? [NONE, ...allGroups.map(g => g.id)] : [])], [beside, machines, allGroups])
  const tree = nodes.length > 0 && (small ? over : !folded)
  const details = (name: string) => openRow('open', () => navigate(href('/machines/' + enc(name))))
  const [leaf, setLeaf] = useState('') // the leaf last chosen, of the several a machine may have
  const opened = useRef(0) // when a click last opened a terminal, which the second of a double click must not leave
  function pick(id: string) {
    const name = leafOf(id)
    setOver(false)
    if (name === undefined) {
      const next = new URLSearchParams(back.current)
      if (id === ALL || (id === group && !beside)) next.delete('group')
      else next.set('group', id)
      next.delete('page')
      const search = next.size ? '?' + next : ''
      if (beside) toList(search)
      else setQuery({ group: next.get('group'), page: null })
      return
    }
    setLeaf(id)
    if (!mayConnect || !machines.find(m => m.name === name)?.access.length) details(name)
    else if (shell?.machine !== name) { opened.current = performance.now(); openTerminal(name) }
    else if (performance.now() - opened.current > 600) toList()
  }
  // the leaf of the machine on show, or the group listed
  const marked = useMemo(() => {
    const name = shell?.machine
    if (!beside) return group
    if (name && leafOf(leaf) === name) return leaf
    const find = (ns: TreeNode[]): string | undefined => {
      for (const n of ns) {
        const at = leafOf(n.id) === name ? n.id : find(n.children ?? [])
        if (at) return at
      }
    }
    return name ? find(nodes) : undefined
  }, [beside, shell?.machine, leaf, nodes, group])

  const rows = useMemo(() => {
    const ids = group !== ALL && group !== NONE && group !== FAV ? descendants(allGroups, group) : null
    const [lk, lv] = label.split('=')
    return machines.filter(m => {
      if (group === FAV && !m.favourite) return false
      if (group === NONE && m.groups.length) return false
      if (ids && !m.groups.some(g => ids.has(g))) return false
      if (state === 'connected' && !(m.connector && m.connected)) return false
      if (state === 'disconnected' && !(m.connector && !m.connected)) return false
      if (state === 'core' && !m.critical) return false
      if (state === 'reachable' && !m.reachable) return false
      if (connectivity === 'ok' && m.connectivity?.status !== 'ready') return false
      if (connectivity === 'failed' && (!m.connectivity || m.connectivity.status === 'ready')) return false
      if (connectivity === 'unchecked' && m.connectivity) return false
      if (connectivity === 'account_failed' && !failing(m.connectivity) && !m.accounts.some(a => failing(a.connectivity))) return false
      if (lk && (m.labels[lk] === undefined || (lv !== undefined && m.labels[lk] !== lv))) return false
      return true
    })
  }, [machines, allGroups, group, state, label, connectivity])
  const current = allGroups.find(g => g.id === group)

  // The table fits its pane: a long name, address or label is cut short with the whole on hover (the name,
  // its star and its mark stay on one line), and a device's protocol is marked beside its connection only
  // when it is Telnet, SSH being every other machine's. A note is under the name where it tells the machine from
  // the others.
  const columns: Column<Machine>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '30%',
      render: m => (
        <span className="marked-name">
          <MachineMark m={m} size="sm" />
          <span className="machine-name">
            <span className="machine-title">
              {person && <Star m={m} onChange={() => void list.reload()} />}
              <strong title={m.name + (m.note && !noteOf(m) ? '\n' + m.note : '')}>{m.name}</strong>
              {m.critical && <Tag name={t('Core')} />}
            </span>
            {noteOf(m) && <small title={m.note}>{m.note}</small>}
          </span>
        </span>
      ),
      value: m => m.name + ' ' + (m.note ?? '') + ' ' + Object.entries(m.labels).map(([k, v]) => k + '=' + v).join(' '),
    },
    { key: 'address', header: t('Address'), render: m => m.connector ? <span className="muted-text nowrap">{t('Behind NAT')}</span> : <code className="mono-text cell-clip" title={m.address}>{m.address}</code>, value: m => m.address },
    {
      key: 'accounts', header: t('Accounts'), searchable: true, width: '16%',
      value: m => (isTelnet(m) ? '' : accountsShown(m).join(' ')),
      render: m => isTelnet(m)
        ? <span className="muted-text">{t('At its prompt')}</span>
        : accountsShown(m).length ? <AccountNames names={accountsShown(m)} /> : <span className="muted-text">{t('None')}</span>,
    },
    {
      key: 'labels', header: t('Labels'), className: 'col-labels', width: '16%', phone: false, value: m => Object.keys(m.labels).join(' '),
      render: m => (
        <span className="tag-list cell-fill" title={Object.entries(m.labels).map(([k, v]) => k + '=' + v).join(', ') || undefined}>
          {Object.entries(m.labels).map(([k, v]) => <Tag key={k} name={k} value={v} />)}
        </span>
      ),
    },
    {
      key: 'connection', header: t('Route'),
      value: m => (m.connector ? (m.connected ? 'connected' : 'disconnected') : m.gateway ? 'via ' + m.gateway : 'direct') + ' ' + protocolText(m.protocol),
      render: m => (
        <span className="connection-cell">
          <ConnectionPill m={m} />
          {isTelnet(m) && <span className="pill-status warning" title={t('Telnet is not encrypted')}>{protocolText(m.protocol)}</span>}
        </span>
      ),
    },
    {
      // its last check of SSH, Beacon's every few minutes or someone's, or one running from the table now
      key: 'connectivity', header: t('Last check'),
      value: m => { const c = checks[m.name] ?? m.connectivity; return typeof c === 'object' ? c.status : c ?? '' },
      render: m => <Connectivity m={m} check={checks[m.name]} />,
    },
    { key: 'collector', header: t('Collector'), searchable: false, value: m => (isTelnet(m) ? '' : collectorWord(t, m.collector)), render: m => !isTelnet(m) && <CollectorState c={m.collector} version /> },
    { key: 'cpu', header: 'CPU', phone: false, searchable: false, align: 'end', value: m => m.collector?.cpu ?? -1, render: m => !isTelnet(m) && <Share value={m.collector?.cpu} /> },
    { key: 'memory', header: t('Memory'), phone: false, searchable: false, align: 'end', value: m => m.collector?.memory ?? -1, render: m => !isTelnet(m) && <Share value={m.collector?.memory} critical /> },
    {
      key: 'last', header: t('Last session'), phone: false, className: 'col-last-session',
      value: m => m.last_session?.started ?? '',
      render: m => m.last_session
        ? <Link href={href('/sessions/' + enc(m.last_session.id))} title={called(m.last_session.actor)} onClick={e => e.stopPropagation()}>
          {m.last_session.live ? <span className="pill-status success">{t('Live')}</span> : format.relative(m.last_session.started)}
        </Link>
        : <span className="muted-text">{t('Never')}</span>,
    },
  ]
  // A column that would say the same of every machine is left out: no labels, or every one reached directly over
  // SSH. For who does not look after the machines the list is for signing in: what the machine is, and Connect.
  const routed = machines.some(m => m.connector || m.gateway || isTelnet(m))
  const labelled = machines.some(m => Object.keys(m.labels).length > 0)
  // CPU and memory only once a collector reports somewhere
  const collected = machines.some(m => m.collector && m.collector.state !== 'none')
  const shown = columns.filter(c => (c.key !== 'labels' || labelled) && (collected || !['cpu', 'memory'].includes(c.key)) && (manage ? c.key !== 'connection' || routed : !['connection', 'connectivity'].includes(c.key)))
  const collectors = useCollectorActions(confirm, () => list.reload())
  // checkAll runs Check SSH on the machines chosen, five at a time, each result in its row as it comes;
  // Beacon keeps each as the machine's connectivity, which the list then shows.
  async function checkAll(chosen: Machine[]) {
    const todo = chosen.filter(m => m.reachable)
    if (todo.length < chosen.length) toast(t('{count} of the machines chosen were left out: you may not use them.', { count: chosen.length - todo.length }), 'info')
    setChecks(cs => ({ ...cs, ...Object.fromEntries(todo.map(m => [m.name, 'checking'])) }))
    const queue = [...todo]
    const worker = async () => {
      for (let m = queue.shift(); m; m = queue.shift()) {
        const name = m.name
        try {
          const c = await api.post<Check>('/machines/' + enc(name) + '/check')
          setChecks(cs => ({ ...cs, [name]: c }))
        } catch (err) {
          setChecks(cs => ({ ...cs, [name]: errorText(err) }))
        }
      }
    }
    await Promise.all(Array.from({ length: Math.min(5, todo.length) }, worker))
    await list.reload()
    setChecks(cs => Object.fromEntries(Object.entries(cs).filter(([, c]) => typeof c === 'string' && c !== 'checking')))
  }
  // openAll opens a terminal tab on each machine chosen that one may open a shell on.
  function openAll(chosen: Machine[]) {
    const open = chosen.filter(m => m.access.length > 0)
    if (open.length < chosen.length) toast(t('{count} of the machines chosen were left out: you may not use them.', { count: chosen.length - open.length }), 'info')
    if (open.length) openTerminal(open.map(m => m.name))
  }
  // removeAll removes the machines chosen, each checked and recorded as its own, after a confirmation.
  function removeAll(chosen: Machine[], clear: () => void) {
    const one = chosen.length === 1
    confirm({
      title: one ? t('Remove the machine {name}?', { name: chosen[0].name }) : t('Remove {count} machines?', { count: chosen.length }),
      consequence: one
        ? t('Its open sessions close, and it trusts Beacon\'s CA until you remove the CA from it.')
        : t('Their open sessions close, but gateways in use stay, and core machines unless you are an owner.'),
      confirmLabel: one ? t('Remove machine') : t('Remove machines'),
      run: async () => {
        const out = await api.post<{ results: MachineResult[] }>('/machines/bulk', { machines: chosen.map(m => m.name), remove: true })
        reportChange(t, out.results)
        clear()
        await list.reload()
      },
    })
  }
  if (mayConnect) {
    shown.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '92px',
      render: m => m.access.length > 0 && <button type="button" className="button btn-sm" aria-label={t('Open a terminal on {name}', { name: m.name })} onClick={() => openTerminal(m.name)}>{t('Connect')}</button>,
    })
  }

  const chip = (value: string, text: string) => (
    <button type="button" className={'filter-chip' + (state === value ? ' active' : '')} aria-pressed={state === value}
      onClick={() => setQuery({ state: state === value ? null : value })}>{text}</button>
  )

  function removeGroup(g: MachineGroup) {
    confirm({
      title: t('Delete the machine group {name}?', { name: g.path }),
      consequence: t('Its machines leave it, and rules stop selecting it.'),
      confirmLabel: t('Delete machine group'),
      run: async () => {
        await api.del('/machine-groups/' + enc(g.id))
        toast(t('Machine group {name} deleted', { name: g.name }))
        setQuery({ group: null })
        closeForm()
        await Promise.all([groups.reload(), list.reload()])
      },
    })
  }

  // While SSH is paused (Settings has the switch) the list says so, and whoever may resumes it here; the whole
  // console shows it.
  const paused = channel.data?.paused ?? me.features.ssh_paused
  const administers = useCan('accounts:write')
  async function resume() {
    try {
      await api.post('/ssh/resume')
      await Promise.all([refresh('/me'), refresh('/ssh')])
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  const foldLabel = beside ? (tree ? t('Hide the machines') : t('Show the machines')) : tree ? t('Hide the machine groups') : t('Show the machine groups')
  const addMachine = writer && (
    <button type="button" className="button primary" aria-expanded={form === 'add'} onClick={() => toggleForm('add')}>
      <Icon name="plus" size="xs" /><span>{t('Add machine')}</span>
    </button>
  )
  const editing = form?.startsWith('group:') ? allGroups.find(g => g.id === form.slice(6)) : undefined
  return (
    <div className="machines-page">
      {mayConnect && open.length > 0 && <SessionTabs listed={!terminals} onList={() => { if (terminals) toList() }} machines={machines} />}
      <div className="machines-body" data-tree={nodes.length === 0 ? undefined : tree ? 'open' : 'folded'} data-beside={beside ? 'true' : undefined}>
      {nodes.length > 0 && <button type="button" className="icon-btn machines-fold" aria-controls="machine-tree" aria-expanded={tree} aria-label={foldLabel} title={foldLabel} onClick={fold}><Icon name="panel-left" size="sm" /></button>}
      <aside className="side-list tree-pane" id="machine-tree" aria-label={beside ? t('Machines') : t('Machine groups')} hidden={!tree}>
        {!beside && (
          <div className="tree-head">
            <h2>{t('Machine groups')}</h2>
            {writer && current && (
              <Menu label={t('Actions for {name}', { name: current.name })} items={[
                { label: t('Edit'), icon: 'edit', onSelect: () => toggleForm('group:' + current.id) },
                { label: t('Collection configuration'), icon: 'sliders', onSelect: () => toggleForm('collection:' + current.id) },
                { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => removeGroup(current) },
              ]} />
            )}
            {writer && <button type="button" className="icon-btn" aria-label={t('Add machine group')} title={t('Add machine group')} aria-expanded={form === 'group:'} onClick={() => toggleForm('group:')}><Icon name="plus" size="sm" /></button>}
          </div>
        )}
        {list.data && groups.data && <Tree key={beside ? 'machines' : 'groups'} nodes={nodes} selected={marked} label={beside ? t('Machines') : t('Machine groups')} searchable={beside} onSelect={pick} defaultExpanded={unfolded} remember={beside ? 'machines' : 'machine-groups'} />}
      </aside>
      <div className="machines-side">
      {mayConnect && <div className="machines-screen" ref={takeScreen} hidden={!beside} />}
      <div className="machines-list" hidden={beside}>
      <div className="page-stack">
      <PageHeader
        title={t('Machines')}
        meta={[!tree && (group === FAV ? t('Favourites') : current?.path), barred && (barred === 'role' ? t('Your role cannot connect') : t('No access rule lets you connect'))].filter(Boolean).join(' · ') || undefined}
        menu={writer ? [{ label: t('Collection configuration'), icon: 'sliders', onSelect: () => toggleForm('collection:') }] : undefined}
        actions={writer && (
          <>
            {addMachine}
            <button type="button" className="button icon-only" aria-label={t('Import from CSV')} aria-expanded={form === 'import'} title={t('Import from CSV')} onClick={() => toggleForm('import')}>
              <Icon name="upload" size="xs" />
            </button>
            {groups.data && nodes.length === 0 && (
              <button type="button" className="button icon-only" aria-label={t('Add machine group')} aria-expanded={form === 'group:'} title={t('Add machine group')} onClick={() => toggleForm('group:')}>
                <Icon name="folder-plus" size="xs" />
              </button>
            )}
          </>
        )}
      />
      {paused && (
        <div className="paused-banner" role="status">
          <Icon name="pause" size="sm" />
          <div>
            <strong>{t('SSH access is paused for all machines.')}</strong>
            <p>
              {[channel.data?.paused_since && t('Paused') + ' ' + format.dateTime(channel.data.paused_since), !administers && t('An owner resumes it.')].filter(Boolean).join(' · ')}
            </p>
          </div>
          {administers && me.kind === 'person' && (
            <button type="button" className="button" onClick={() => void resume()}>
              <Icon name="play" size="xs" /><span>{t('Resume SSH access')}</span>
            </button>
          )}
        </div>
      )}
        <DataTable
          label={t('Machines')}
          rows={list.data ? rows : undefined}
          loading={list.loading}
          error={list.error && errorText(list.error)}
          columns={shown}
          rowKey={m => m.name}
          urlState
          selectable={mayConnect || writer}
          bulkActions={(chosen, clear) => <>
            {ssh && manage && <button type="button" className="button btn-sm" onClick={() => void checkAll(chosen)}><Icon name="shield-check" size="xs" /><span>{t('Check SSH')}</span></button>}
            {mayConnect && <button type="button" className="button btn-sm" onClick={() => openAll(chosen)}><Icon name="terminal" size="xs" /><span>{t('Open in terminal')}</span></button>}
            {mayConnect && [['/quick-command', 'zap', t('Quick command')], ['/send-file', 'upload', t('Send a file')]].map(([to, icon, text]) => <Link key={to} className="button btn-sm" href={href(to + '?machines=' + chosen.filter(m => m.access.length > 0).map(m => enc(m.name)).join(','))}><Icon name={icon} size="xs" /><span>{text}</span></Link>)}
            {writer && <Menu label={t('Change machines')} items={[
              { label: t('Machine groups'), icon: 'folder', onSelect: () => change('groups', chosen, clear) },
              { label: t('Labels'), icon: 'layers', onSelect: () => change('labels', chosen, clear) },
              ...(person ? [{ label: t('Accounts'), icon: 'user', onSelect: () => change('accounts', chosen, clear) }] : []),
              { label: t('Note'), icon: 'edit', onSelect: () => change('note', chosen, clear) },
              { label: t('Remove'), icon: 'trash', danger: true, onSelect: () => removeAll(chosen, clear) },
            ]} />}
            {writer && ssh && <Menu named label={t('Collector')} items={collectors.items(chosen, clear)} />}
            {Object.keys(checks).length > 0 && <button type="button" className="button btn-sm" onClick={() => setChecks({})}>{t('Clear the checks')}</button>}
          </>}
          defaultSort={{ key: 'name', dir: 'asc' }}
          searchPlaceholder={t('Search machines, accounts, labels')}
          filters={(manage || mayConnect) && <>
            {chip('reachable', t('I reach'))}
            {manage && <>
            {(state === 'connected' || machines.some(m => m.connector)) && chip('connected', t('Connected'))}
            {(state === 'disconnected' || machines.some(m => m.connector)) && chip('disconnected', t('Disconnected'))}
            {(state === 'core' || machines.some(m => m.critical)) && chip('core', t('Core'))}
            {(label || labelled) && <input className="filter-input" type="search" value={label} placeholder={t('Label key=value')} aria-label={t('Filter by label')}
              onChange={e => setQuery({ label: e.target.value })} />}
            <select className="filter-input" value={connectivity} aria-label={t('Filter by last check')} onChange={e => setQuery({ connectivity: e.target.value || null })}>
              <option value="">{t('Any result')}</option>
              <option value="ok">{t('Ready')}</option>
              <option value="failed">{t('Failing')}</option>
              <option value="unchecked">{t('Not checked')}</option>
              <option value="account_failed">{t('An account failing')}</option>
            </select>
            </>}
          </>}
          onRowClick={m => navigate(href('/machines/' + enc(m.name)))}
          activeKey={selected}
          empty={machines.length === 0
            ? (
              <EmptyState icon="server" title={t('No machines')} action={addMachine} />
            )
            : current && !state && !label
              ? (
                <EmptyState icon="folder" title={t('No machines in {name}', { name: current.name })} action={addMachine} />
              )
              : <EmptyState icon="search" title={t('No machines match')} />}
        />
      </div>
      </div>
      </div>
      </div>
      {selected && list.data && (
        <MachinePage key={selected} name={selected} groups={allGroups} paths={paths} machines={machines}
          onClose={() => navigate(href('/machines'))}
          onChanged={list.reload} />
      )}
      {selected && session && list.data && <SessionPage key={session} id={session} back={selected} onClose={() => navigate(href('/machines/' + enc(selected)))} />}
      {form === 'add' && <AddMachine groups={allGroups} machines={machines} group={current?.id} onClose={closeForm} onAdded={async m => {
        await list.reload()
        closeForm()
        // what is left to do on it
        openRow('open', () => navigate(href('/machines/' + enc(m.name)) + '?tab=' + (isTelnet(m) ? 'accounts' : 'setup')))
      }} />}
      {form?.startsWith('collection:') && (
        <CollectionDialog key={form} scope={form.length > 11 ? 'group' : 'default'} name={form.slice(11) || undefined} of={paths.get(form.slice(11))} editable={writer} onClose={closeForm} />
      )}
      {form === 'import' && <ImportMachines groups={allGroups} onClose={closeForm} onDone={() => void list.reload()} />}
      {form?.startsWith('change:') && <ChangeMachines key={form} kind={form.slice(7) as BulkKind} names={chosen.names} groups={allGroups} onClose={closeForm} onGroup={groups.reload}
        onDone={async results => { closeForm(); reportChange(t, results); chosen.done(); await list.reload() }} />}
      {form?.startsWith('group:') && (
        <GroupForm key={form} group={editing} parent={editing ? undefined : current?.id} groups={allGroups} onClose={closeForm}
          onSaved={async () => { closeForm(); await groups.reload() }} />
      )}
      {confirmDialog}
    </div>
  )
}

export type MachineResult = { machine: string; ok: boolean; changed?: boolean; error?: string; code?: string }

// reportChange says what came of a change to several machines: how many changed, and each one refused
// with why.
export function reportChange(t: (s: string, v?: Record<string, string | number>) => string, results: MachineResult[]) {
  const failed = results.filter(r => !r.ok)
  const changed = results.filter(r => r.changed).length
  if (failed.length === 0) {
    toast(changed === results.length ? (changed === 1 ? t('{name} changed', { name: results[0].machine }) : t('{count} machines changed', { count: changed }))
      : changed === 0 ? t('Nothing to change on the {count} machines', { count: results.length })
        : t('{changed} of {count} machines changed, the others needed no change', { changed, count: results.length }))
    return
  }
  toast(t('{failed} of {count} machines were not changed: {why}', { failed: failed.length, count: results.length,
    why: failed.map(r => r.machine + ' (' + (r.error ? say(r.error) : r.code ?? '') + ')').join(t(', ')) }), 'danger')
}

type BulkKind = 'groups' | 'labels' | 'accounts' | 'note'

const NEW = '+' // in place of a group's ID: one to be made

// ChangeMachines puts the machines chosen in a group, there already or made with it, or takes them out of one
// (groups), gives them a label
// or takes one away (labels), gives them an account or takes one away (accounts), or sets or clears their
// note (note): one call for them all (POST /machines/bulk), each machine checked and recorded as the
// change to one machine is.
function ChangeMachines({ kind, names, groups, onClose, onGroup, onDone }: {
  kind: BulkKind
  names: string[]
  groups: MachineGroup[]
  onClose: () => void
  onGroup: () => Promise<void> // one was made
  onDone: (results: MachineResult[]) => void | Promise<void>
}) {
  const { t } = useI18n()
  const [add, setAdd] = useState(true)
  const [group, setGroup] = useState(groups[0]?.id ?? NEW)
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const making = kind === 'groups' && add && group === NEW
  const ready = kind === 'groups' ? (making ? !!key.trim() : group !== NEW) : kind === 'note' ? !add || !!value.trim() : !!key.trim() && (kind === 'accounts' || !add || !!value.trim())
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body: Record<string, unknown> = { machines: names }
    if (kind === 'note') body.note = add ? value.trim() : ''
    else if (kind === 'accounts') body[add ? 'add_accounts' : 'remove_accounts'] = add ? [{ name: key.trim(), note: value.trim() }] : [key.trim()]
    else if (kind === 'labels') body[add ? 'set_labels' : 'remove_labels'] = add ? { [key.trim()]: value.trim() } : [key.trim()]
    try {
      if (kind === 'groups') {
        let id = group
        if (making) {
          id = (await api.post<MachineGroup>('/machine-groups', { name: key.trim() })).id
          await onGroup()
          setGroup(id)
        }
        body[add ? 'add_groups' : 'remove_groups'] = [id]
      }
      const out = await api.post<{ results: MachineResult[] }>('/machines/bulk', body)
      await onDone(out.results)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const title = {
    groups: t('Groups of {count} machines', { count: names.length }),
    labels: t('Labels of {count} machines', { count: names.length }),
    accounts: t('Accounts of {count} machines', { count: names.length }),
    note: t('Note of {count} machines', { count: names.length }),
  }[kind]
  const choices = {
    groups: [t('Add to group'), t('Remove from group')],
    labels: [t('Add label'), t('Remove label')],
    accounts: [t('Add account'), t('Remove account')],
    note: [t('Set note'), t('Clear note')],
  }[kind]
  return (
    <Dialog title={title} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="machines-change-form" className="button primary" disabled={busy || !ready}>{t('Change machines')}</button>
      </>}>
      <form id="machines-change-form" className="ws-form" onSubmit={save}>
        <p className="muted-text">{names.join(t(', '))}</p>
        <div className="segmented-choice" role="radiogroup" aria-label={title}>
          <label><input type="radio" name="mc-add" checked={add} onChange={() => setAdd(true)} /> {choices[0]}</label>
          <label><input type="radio" name="mc-add" checked={!add} onChange={() => { setAdd(false); if (group === NEW && groups[0]) setGroup(groups[0].id) }} /> {choices[1]}</label>
        </div>
        {kind === 'groups' && (
          <>
            {groups.length > 0 && (
              <Field label={t('Machine group')} htmlFor="mc-group">
                <select id="mc-group" value={group} onChange={e => setGroup(e.target.value)}>
                  {groups.map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
                  {add && <option value={NEW}>{t('New machine group')}</option>}
                </select>
              </Field>
            )}
            {groups.length === 0 && !add && <p className="muted-text">{t('No machine groups')}</p>}
            {making && <Field label={groups.length > 0 ? t('Name') : t('New machine group')} htmlFor="mc-key"><input id="mc-key" value={key} autoFocus maxLength={64} onChange={e => setKey(e.target.value)} /></Field>}
          </>
        )}
        {kind === 'labels' && (
          <>
            <Field label={t('Key')} htmlFor="mc-key"><input id="mc-key" value={key} autoFocus maxLength={63} spellCheck={false} onChange={e => setKey(e.target.value)} /></Field>
            {add && <Field label={t('Value')} htmlFor="mc-value"><input id="mc-value" value={value} maxLength={63} spellCheck={false} onChange={e => setValue(e.target.value)} /></Field>}
          </>
        )}
        {kind === 'accounts' && (
          <>
            <Field label={t('Account')} htmlFor="mc-key"><input id="mc-key" value={key} autoFocus maxLength={32} placeholder="deploy" spellCheck={false} onChange={e => setKey(e.target.value.trim())} /></Field>
            {add && <Field label={t('What it may do')} htmlFor="mc-value"><input id="mc-value" value={value} maxLength={200} placeholder={t('What it may do there')} onChange={e => setValue(e.target.value)} /></Field>}
            <p className="field-help">{add
              ? t('Each machine needs this account and must trust Beacon\'s CA for it.')
              : t('A machine keeps at least one account, and the first left becomes its default.')}</p>
          </>
        )}
        {kind === 'note' && add && (
          <Field label={t('Note')} htmlFor="mc-value"><input id="mc-value" value={value} autoFocus maxLength={500} onChange={e => setValue(e.target.value)} /></Field>
        )}
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}

function GroupForm({ group, parent, groups, onClose, onSaved }: {
  group?: MachineGroup
  parent?: string
  groups: MachineGroup[]
  onClose: () => void
  onSaved: (g: MachineGroup) => void | Promise<void>
}) {
  const { t } = useI18n()
  const draft = useDraft({ name: group?.name ?? '', parent: group?.parent ?? parent ?? '', note: group?.note ?? '' }, group?.version)
  const { value: v, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const below = group ? descendants(groups, group.id) : new Set<string>()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const saved = await draft.save((own, version) => group
        ? api.patch<MachineGroup>('/machine-groups/' + enc(group.id), { ...own, if_version: version })
        : api.post<MachineGroup>('/machine-groups', v))
      toast(group ? t('Machine group {name} saved', { name: saved.name }) : t('Machine group {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={group ? t('Edit {name}', { name: group.name }) : t('Add machine group')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="machine-group-form" className="button primary" disabled={busy || !v.name.trim()}>{group ? t('Save') : t('Add machine group')}</button>
      </>}>
      <form id="machine-group-form" className="ws-form" onSubmit={save}>
        <Field label={t('Name')} htmlFor="mg-name"><input id="mg-name" value={v.name} autoFocus maxLength={64} onChange={e => set({ name: e.target.value })} /></Field>
        <Field label={t('Under')} htmlFor="mg-parent">
          <select id="mg-parent" value={v.parent} onChange={e => set({ parent: e.target.value })}>
            <option value="">{t('The top of the tree')}</option>
            {groups.filter(g => !below.has(g.id)).map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
          </select>
        </Field>
        <Field label={t('Note')} htmlFor="mg-note"><input id="mg-note" value={v.note} maxLength={500} onChange={e => set({ note: e.target.value })} /></Field>
        <FormProblem draft={draft} labels={{ name: t('Name'), parent: [t('Under'), id => groups.find(g => g.id === id)?.path ?? id], note: t('Note') }} error={error} />
      </form>
    </Dialog>
  )
}

type Revision = {
  version: number; time: string; actor: string; via: string; action: string; restored_version?: number
  metadata: { user: string; critical?: boolean; note?: string; accounts?: MachineAccount[]; labels?: Record<string, string>; groups?: string[]; gateway?: string; platform?: string; databases?: MachineDatabase[] }
}
type History = { version: number; revisions: Revision[] }
type Check = { status: string; route: string; gateway?: string; checked_at: string; account?: string; accounts?: Check[] }

// checkNames are the outcomes of Check SSH in a word or two, as the table shows them; checkWords say more
// on hover.
const checkNames: Record<string, string> = {
  connector_disconnected: msg('Connector offline'),
  connector_busy: msg('Connector busy'),
  connector_forward_failed: msg('Forward failed'),
  gateway_unreachable: msg('Gateway unreachable'),
  gateway_host_key_mismatch: msg('Gateway key changed'),
  gateway_refused: msg('Gateway refused'),
  gateway_forward_failed: msg('Gateway forward failed'),
  unreachable: msg('Unreachable'),
  host_key_unavailable: msg('No host key'),
  host_key_mismatch: msg('Host key changed'),
  handshake_failed: msg('Handshake failed'),
  authentication_incomplete: msg('Login failed'),
  authentication_skipped: msg('No certificate used'),
  timed_out: msg('Timed out'),
  telnet_silent: msg('No answer'),
  telnet_closed: msg('Closed at once'),
}

// What each outcome of Check SSH (POST /machines/{name}/check) means, and what to look at.
const checkWords: Record<string, string> = {
  ready: msg('The host key matched and the machine accepted Beacon\'s certificate.'),
  connector_disconnected: msg('The connector is offline. Check that its SSH process is running on the machine.'),
  connector_busy: msg('The connector is still handling an earlier check. Try again shortly.'),
  connector_forward_failed: msg('The connector could not reach sshd. Check that it listens on the forwarded port.'),
  gateway_unreachable: msg('Could not connect to the gateway. Check its address, firewall, SSH service or connector.'),
  gateway_host_key_mismatch: msg('The gateway\'s host key changed. Verify its fingerprint on the gateway before changing the pin.'),
  gateway_refused: msg('The gateway refused the certificate. Check its default account and that sshd trusts Beacon\'s CA.'),
  gateway_forward_failed: msg('The gateway could not reach the machine. Check AllowTcpForwarding, PermitOpen and the address.'),
  unreachable: msg('Could not connect to the address. Check the machine\'s address, firewall and SSH service.'),
  host_key_unavailable: msg('No usable pinned host key. Check the machine\'s host key setup.'),
  host_key_mismatch: msg('The machine\'s host key changed. Verify its fingerprint on the machine before changing the pin.'),
  handshake_failed: msg('The SSH handshake ended before Beacon could authenticate. Check the SSH service and its logs.'),
  authentication_incomplete: msg('Certificate login did not complete. Check the account, TrustedUserCAKeys and the sshd logs.'),
  authentication_skipped: msg('The machine let Beacon in without its certificate. Check sshd\'s authentication settings.'),
  timed_out: msg('The machine did not finish the check in 8 seconds. Check the connection and the SSH service.'),
  telnet_silent: msg('The device sent nothing in 5 seconds: it may wait for a key, or not speak Telnet.'),
  telnet_closed: msg('The device closed the connection at once: it may take no more sessions, or none from this address.'),
}

// What Check connection's outcomes mean on a Telnet device, where they differ.
const telnetCheckWords: Record<string, string> = {
  ready: msg('The device answered. Nothing verifies which device it is: Telnet has no host key.'),
  unreachable: msg('Could not connect to the device. Check its address, the firewall and its Telnet service.'),
  timed_out: msg('The device did not answer in 8 seconds. Check the connection and its Telnet service.'),
}

function CheckResult({ check, telnet }: { check: Check; telnet?: boolean }) {
  const { t, format } = useI18n()
  const ready = check.status === 'ready'
  const words = (telnet && telnetCheckWords[check.status]) || checkWords[check.status]
  const title = telnet
    ? (ready ? t('The device answered') : t('The device needs attention'))
    : (ready ? t('Machine SSH is ready') : t('Machine SSH needs attention'))
  return (
    <div className={'check-result ' + (ready ? 'ok' : 'bad')} role="status">
      <Icon name={ready ? 'check-circle' : 'circle-alert'} size="xs" />
      <div className="check-result-body">
        <strong>{title}</strong>
        <p>{words ? t(words) : t('The check stopped at: {status}', { status: check.status })}</p>
        <small>{[check.account && !telnet && t('Account {account}', { account: check.account }), format.dateTime(check.checked_at)].filter(Boolean).join(' · ')}</small>
      </div>
    </div>
  )
}

// CheckSummary is what came of checking a machine as each of its accounts at once: whether all are ready,
// and each one's outcome, whose meaning its pill gives on hover.
function CheckSummary({ checks }: { checks: Check[] }) {
  const { t, format } = useI18n()
  const failed = checks.filter(c => c.status !== 'ready').length
  return (
    <div className={'check-result ' + (failed ? 'bad' : 'ok')} role="status">
      <Icon name={failed ? 'circle-alert' : 'check-circle'} size="xs" />
      <div className="check-result-body">
        <strong>{failed
          ? t('Machine SSH needs attention as {failed} of its {count} accounts', { failed, count: checks.length })
          : t('Machine SSH is ready as each of its {count} accounts', { count: checks.length })}</strong>
        <p className="tag-list">{checks.map(c => <span key={c.account} className="check-account"><code>{c.account}</code> <CheckPill c={c} /></span>)}</p>
        <small>{format.dateTime(checks[checks.length - 1].checked_at)}</small>
      </div>
    </div>
  )
}

function MachinePage({ name, groups, paths, machines, onClose, onChanged }: {
  name: string
  groups: MachineGroup[]
  paths: Map<string, string>
  machines: Machine[]
  onClose: () => void
  onChanged: () => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write')
  const ssh = useCan('machines:ssh')
  const path = '/machines/' + enc(name)
  const detail = useResource<MachineDetail>(path)
  const reachers = useResource<{ reachers: Reacher[] }>(me.kind === 'person' || writer ? '/machines/' + enc(name) + '/access' : null)
  const records = useCan('sessions:read|machines:ssh')
  // what is open over it: its settings (edit), the setup with a login given once, the users found on it
  // (discover), a connection token, an account ('account:' and its name, none for a new one), or the login of a
  // device's account ('login:' and the account)
  const [form, toggleForm, closeForm] = useOpen<string>()
  const [problem, setProblem] = useState<Check | null>(null) // what the last check made here found wrong
  // what is being checked: '' the default account, '*' each account, or the account named
  const [checking, setChecking] = useState<string | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const metrics = useCan('metrics:read|status:read')
  const collectors = useCollectorActions(confirm, async () => { await Promise.all([detail.reload(), onChanged()]) })

  if (detail.error?.code === 'machine.not_found') {
    return (
      <ObjectPage title={name} onClose={onClose}>
        <EmptyState icon="search" title={t('No machine called {name}', { name })} />
      </ObjectPage>
    )
  }
  const m = detail.data?.machine
  const changed = async () => { await Promise.all([detail.reload(), onChanged()]) }
  // found takes over what a check found, and says whether all is well
  const found = (c?: Check) => {
    const well = !c || [c, ...(c.accounts ?? [])].every(x => x.status === 'ready')
    setProblem(well ? null : c)
    return well
  }
  // runCheck checks the machine's SSH as the default account, as one account, or as each ('*'); each
  // account's last check and its history then show what came of it, and a failure what to look at
  async function runCheck(account = '') {
    setChecking(account)
    try {
      const c = await api.post<Check>('/machines/' + enc(name) + '/check', undefined, { query: account === '*' ? { all: true } : account ? { account } : undefined })
      if (found(c)) toast(isTelnet(m) ? t('The device answered') : t('Machine SSH is ready'))
      await changed()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setChecking(null)
    }
  }
  function remove() {
    const through = m?.gateway_for ?? []
    confirm({
      title: t('Remove the machine {name}?', { name }),
      consequence: through.length
        ? t('Machines go through it as their gateway ({names}): change their gateway first.', { names: through.join(t(', ')) })
        : t('Its open sessions close, and it trusts Beacon\'s CA until you remove the CA from it.'),
      confirmLabel: t('Remove machine'),
      run: async () => {
        await api.del('/machines/' + enc(name))
        toast(t('Machine {name} removed', { name }))
        await onChanged()
        onClose()
      },
    })
  }
  const shell = me.kind === 'person' && ssh ? m?.access[0] : undefined // the account Connect uses
  const barred = m && me.kind === 'person' && !shell && (barredBy(me) === 'role' ? t('Your role cannot connect') : t('No access rule lets you connect')) // why Connect is missing
  const telnet = isTelnet(m)
  const script = writer ? detail.data?.connector?.script ?? detail.data?.setup : undefined
  const ready = m?.connectivity?.status === 'ready'
  const wrong = problem ?? (failing(m?.connectivity) ? { ...m!.connectivity!, route: '' } : null)
  const several = (wrong?.accounts?.length ?? 0) > 1
  const basic = m && (
    <Card>
      <dl className="facts">
        <div><dt>{t('Address')}</dt><dd className="fact-mono">{m.connector ? t('Behind NAT') : m.address}</dd></div>
        <div><dt>{t('Protocol')}</dt><dd>{protocolText(m.protocol)}</dd></div>
        {(m.connector || m.gateway) && <div><dt>{t('Route')}</dt><dd>{m.gateway
          ? <>{t('via {name}', { name: '' })}<Link href={href('/machines/' + enc(m.gateway))}>{m.gateway}</Link></>
          : <ConnectionPill m={m} />}</dd></div>}
        {!telnet && <div><dt>{t('Operating system')}</dt><dd>{m.platform === 'linux' ? 'Linux' : t('Other')}</dd></div>}
        {telnet && <div><dt>{t('Sign-in')}</dt><dd>{m.accounts.find(a => a.name === m.user)?.login_set
          ? t('By Beacon, as {account}', { account: m.user })
          : t('At its prompt, which agents cannot answer')}</dd></div>}
        <div><dt>{t('Machine groups')}</dt><dd className="tag-list">
          {m.groups.length ? m.groups.map(g => <Tag key={g} name={paths.get(g) ?? g} />) : <span className="muted-text">{t('Not in a group')}</span>}
        </dd></div>
        <div><dt>{t('Labels')}</dt><dd className="tag-list">
          {Object.keys(m.labels).length ? Object.entries(m.labels).map(([k, v]) => <Tag key={k} name={k} value={v} />) : <span className="muted-text">{t('No labels')}</span>}
        </dd></div>
        {!!m.databases?.length && <div><dt>{t('Database ports')}</dt><dd>{portsText(m.databases)}</dd></div>}
        <div><dt>{t('Added')}</dt><dd>{format.dateTime(m.added)}</dd></div>
        {m.added_by && <div><dt>{t('Creator')}</dt><dd><Who name={m.added_by} /></dd></div>}
        {!telnet && <div className="fact-wide"><dt>{t('Host key')}</dt><dd className={m.host_key_fingerprint ? 'fact-mono' : undefined}>{m.host_key_fingerprint || t('Learned when it first connects')}</dd></div>}
        {!!m.gateway_for?.length && (
          <div className="fact-wide"><dt>{t('Gateway for')}</dt><dd className="tag-list">
            {m.gateway_for.map(x => <Link key={x} href={href('/machines/' + enc(x))}>{x}</Link>)}
          </dd></div>
        )}
      </dl>
    </Card>
  )
  // The script stands first until the machine has answered once.
  const setup = [
    script && (
      <Card key="script" title={t('Setup script')} actions={<>
        <button type="button" className="button btn-sm" onClick={() => void copyText(script, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
        {!detail.data?.connector && <button type="button" className="button btn-sm" aria-expanded={form === 'setup'} onClick={() => toggleForm('setup')}><Icon name="terminal" size="xs" /><span>{t('Run setup')}</span></button>}
      </>}>
        <p className="muted-text">{t('Run it as root on the machine.')}</p>
        <pre className="mono-block">{script}</pre>
      </Card>
    ),
    detail.data?.ssh_config && (
      <Card key="config" title={t('SSH config')} actions={<button type="button" className="button btn-sm" onClick={() => void copyText(detail.data!.ssh_config!, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>}>
        <pre className="mono-block">{detail.data.ssh_config}</pre>
      </Card>
    ),
  ].filter(Boolean)
  const login = form?.startsWith('login:') ? m?.accounts.find(a => a.name === form.slice(6)) : undefined
  const installs = writer && ssh
  const hasCollector = !!m?.collector && m.collector.state !== 'none'
  const configure = { label: t('Collection configuration'), icon: 'sliders', onSelect: () => toggleForm('collection') }
  return (
    <ObjectPage title={name} at={path} onClose={onClose} mark={m && <MachineMark m={m} size="lg" />}
      status={m && <>{m.critical && <span title={t('Core machine: only an owner changes it')}><Tag name={t('Core')} /></span>}<Connectivity m={m} /></>}
      meta={m?.note}
      menu={m && writer ? [
        ...(telnet ? [] : [configure]),
        ...(installs && !telnet ? collectors.items([m]).filter((_, i) => (hasCollector ? i > 0 : i === 0)) : []),
        { label: t('Remove'), icon: 'trash', danger: true, onSelect: remove },
      ] : undefined}
      actions={m && <>
        {m.reachable && <button type="button" className="button" onClick={() => void runCheck()} disabled={checking !== null}><Icon name="shield-check" size="xs" /><span>{checking === '' ? t('Checking…') : telnet ? t('Check connection') : t('Check SSH')}</span></button>}
        {shell && <button type="button" className="button" aria-expanded={form === 'token'} onClick={() => toggleForm('token')}><Icon name="key-round" size="xs" /><span>{t('Get connection token')}</span></button>}
        {writer && <button type="button" className="button" aria-expanded={form === 'edit'} onClick={() => toggleForm('edit')}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
        {shell && <button type="button" className="button primary" onClick={() => openTerminal(name, shell.account)}><Icon name="terminal" size="xs" /><span>{t('Connect')}</span></button>}
        {barred && <span className="muted-text">{barred}</span>}
      </>}
      tabs={m && [
        { key: 'basic', label: t('Basic'), render: () => basic },
        { key: 'metrics', label: t('Monitoring'), hidden: telnet || !metrics, render: () => (
          <MachineMetrics host={name} collector={m.collector} state={<CollectorState c={m.collector} />}
            install={installs && <button type="button" className="button primary" onClick={() => collectors.run('install', [m])}><Icon name="download" size="xs" /><span>{t('Install collector')}</span></button>}
            configure={writer && <button type="button" className="button" aria-expanded={form === 'collection'} onClick={() => toggleForm('collection')}><Icon name="sliders" size="xs" /><span>{t('Collection configuration')}</span></button>} />
        ) },
        { key: 'accounts', label: t('Accounts'), count: m.accounts.length, render: () => (telnet
          ? <DeviceAccounts m={m} editable={writer && me.kind === 'person'} onLogin={a => toggleForm('login:' + a)} onChanged={changed} />
          : <Accounts m={m} editable={writer && me.kind === 'person'} connects={!!shell} checking={checking} onCheck={a => void runCheck(a)}
            onDiscover={() => toggleForm('discover')} onForm={a => toggleForm('account:' + a)} onChanged={changed} />) },
        { key: 'users', label: t('Authorised users'), count: reachers.data?.reachers.length, hidden: !reachers.data, render: () => <Reachers reachers={reachers.data!.reachers} /> },
        { key: 'sessions', label: t('Sessions'), hidden: !records, render: () => <SessionTable machine={name} from={path} /> },
        { key: 'commands', label: t('Command records'), hidden: !records, render: () => <CommandTable machine={name} from={path} /> },
        { key: 'security-events', label: t('Security events'), hidden: !records, render: () => <SecurityEventTable machine={name} /> },
        { key: 'setup', label: t('Setup'), hidden: setup.length === 0, render: () => <>{ready ? [...setup].reverse() : setup}</> },
        { key: 'history', label: t('Settings history'), render: () => <SettingsHistory name={name} version={m.metadata_version} paths={paths} editable={writer} onChanged={changed} /> },
      ]}>
      {!m && <SkeletonRows rows={4} />}
      {telnet && <TelnetWarning />}
      {wrong && (several ? <CheckSummary checks={wrong.accounts!} /> : <CheckResult check={wrong} telnet={telnet} />)}
      {form === 'setup' && m && <SetupMachine name={m.name} onClose={() => { closeForm(); void changed() }} onDone={async c => { found(c); await changed() }} />}
      {form === 'token' && m && <ConnectWithClient machine={m.name} accounts={m.access.map(a => a.account)} onClose={closeForm} />}
      {form === 'discover' && m && <DiscoverAccounts name={m.name} canAdd={writer && me.kind === 'person'} onClose={closeForm} onAdded={changed} />}
      {form?.startsWith('account:') && m && <AccountForm key={form} m={m} account={m.accounts.find(a => a.name === form.slice(8))} onClose={closeForm} onSaved={async () => { closeForm(); await changed() }} />}
      {login && m && <DeviceLogin machine={m} account={login} onClose={closeForm} onSaved={async () => { closeForm(); await changed() }} />}
      {form === 'collection' && m && <CollectionDialog scope="machine" name={m.name} editable={writer} onClose={closeForm} />}
      {form === 'edit' && m && <EditMachine machine={m} groups={groups} machines={machines} onClose={closeForm} onSaved={async () => { closeForm(); await changed() }} />}
      {confirmDialog}
    </ObjectPage>
  )
}

const portsText = (d: MachineDatabase[]) => d.map(x => x.port + ' ' + databaseText(x.kind)).join(', ')

// saveAccounts writes a machine's accounts, the default first, unless someone changed the machine meanwhile.
// The default is named as well: the order of the accounts alone does not change it.
async function saveAccounts(m: Machine, accounts: MachineAccount[], version = m.metadata_version) {
  await api.patch('/machines/' + enc(m.name), { accounts: accounts.map(a => ({ name: a.name, note: a.note })), user: accounts[0].name, if_version: version })
}

// Accounts lists a machine's accounts, as JumpServer's asset has them: what each is for, its last check of SSH
// and those before it, and connecting as it. A person who may change the machine adds, changes and removes them.
function Accounts({ m, editable, connects, checking, onCheck, onDiscover, onForm, onChanged }: {
  m: Machine
  editable: boolean
  connects: boolean
  checking: string | null
  onCheck: (account: string) => void
  onDiscover: () => void
  onForm: (account: string) => void // '' for a new one
  onChanged: () => Promise<void>
}) {
  const { t, format } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  const usable = (a: MachineAccountView) => m.access.some(g => g.account === a.name)
  const makeDefault = async (a: MachineAccountView) => {
    try {
      await saveAccounts(m, [a, ...m.accounts.filter(x => x !== a)])
      toast(t('{account} is the default account now', { account: a.name }))
      await onChanged()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const remove = (a: MachineAccountView) => confirm({
    title: t('Remove the account {account} from {name}?', { account: a.name, name: m.name }),
    consequence: t('Its open sessions close, and the account itself stays on the machine.'),
    confirmLabel: t('Remove account'),
    run: async () => {
      await saveAccounts(m, m.accounts.filter(x => x !== a))
      toast(t('{name} removed', { name: a.name }))
      await onChanged()
    },
  })
  const columns: Column<MachineAccountView>[] = [
    {
      key: 'name', header: t('Account'), primary: true, width: '22%',
      render: a => <span className="machine-title"><strong>{a.name}</strong>{a.name === m.accounts[0].name && <Tag name={t('Default')} />}</span>,
    },
    { key: 'note', header: t('Note'), render: a => a.note ? <span className="cell-clip" title={a.note}>{a.note}</span> : null },
    {
      key: 'state', header: t('Last check'), width: '180px', value: a => a.connectivity?.status,
      render: a => checking === a.name || checking === '*' && usable(a) ? <span className="pill-status neutral">{t('Checking…')}</span>
        : a.connectivity ? <span className="check-cell"><CheckPill c={a.connectivity} /><small>{format.relative(a.connectivity.checked_at)}</small></span>
          : <span className="muted-text">{t('Not checked')}</span>,
    },
    { key: 'history', header: t('History'), width: '26%', phone: false, className: 'col-checks', sortable: false, searchable: false, render: a => a.connectivity_history?.length ? <CheckHistory runs={a.connectivity_history} /> : null },
    {
      key: 'actions', header: '', align: 'end', width: '130px', sortable: false, searchable: false, className: 'row-does',
      render: a => {
        const items: MenuItem[] = []
        if (usable(a) && m.reachable) items.push({ label: t('Check SSH'), icon: 'shield-check', disabled: checking !== null, onSelect: () => onCheck(a.name) })
        if (editable) {
          items.push({ label: t('Edit'), icon: 'edit', onSelect: () => onForm(a.name) })
          if (m.accounts.length > 1) {
            if (a !== m.accounts[0]) items.push({ label: t('Make default'), icon: 'check', onSelect: () => void makeDefault(a) })
            items.push({ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(a) })
          }
        }
        return <>
          {usable(a) ? connects && <button type="button" className="button btn-sm" aria-label={t('Connect as {account}', { account: a.name })} onClick={() => openTerminal(m.name, a.name)}>{t('Connect')}</button>
            : <small className="muted-text">{t('Not usable')}</small>}
          {items.length > 0 && <Menu label={t('Actions for {name}', { name: a.name })} items={items} />}
        </>
      },
    },
  ]
  return (
    <>
      <DataTable label={t('Accounts')} rows={m.accounts} columns={columns} rowKey={a => a.name} pageSize={0} search={false}
        actions={<>
          {editable && <button type="button" className="button" onClick={() => onForm('')}><Icon name="plus" size="xs" /><span>{t('Add account')}</span></button>}
          {m.reachable && m.access.length > 0 && <button type="button" className="button" onClick={onDiscover}><Icon name="search" size="xs" /><span>{t('Discover accounts')}</span></button>}
          {m.reachable && m.access.length > 1 && (
            <button type="button" className="button" onClick={() => onCheck('*')} disabled={checking !== null}><Icon name="shield-check" size="xs" /><span>{t('Check all accounts')}</span></button>
          )}
        </>} />
      {confirmDialog}
    </>
  )
}

// AccountForm adds an account to a machine, or changes one.
function AccountForm({ m, account, onClose, onSaved }: { m: Machine; account?: MachineAccount; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const draft = useDraft({ name: account?.name ?? '', note: account?.note ?? '' }, m.metadata_version)
  const { value: { name, note }, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const next = { name, note: note.trim() }
    try {
      await draft.save((_, version) => saveAccounts(m, account ? m.accounts.map(a => (a.name === account.name ? next : a)) : [...m.accounts, next], version))
      toast(t('{name} saved', { name }))
      await onSaved()
    } catch (err) {
      setError(problemText(t, err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={account ? t('Edit {name}', { name: account.name }) : t('Add account')} subtitle={m.name} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="machine-account" className="button primary" disabled={busy || !name}>{account ? t('Save') : t('Add account')}</button>
      </>}>
      <form id="machine-account" className="ws-form" onSubmit={save}>
        <Field label={t('Account')} htmlFor="ma-name" help={t('It must exist on the machine and trust Beacon\'s CA.')}>
          <input id="ma-name" value={name} maxLength={32} placeholder="deploy" spellCheck={false} autoComplete="off" onChange={e => set({ name: e.target.value.trim() })} />
        </Field>
        <Field label={t('Note')} htmlFor="ma-note"><input id="ma-note" value={note} maxLength={200} onChange={e => set({ note: e.target.value })} /></Field>
        <FormProblem draft={draft} labels={{ name: t('Account'), note: t('Note') }} error={error} />
      </form>
    </Dialog>
  )
}

// DeviceAccounts lists a Telnet device's accounts, each with whether Beacon keeps its login.
function DeviceAccounts({ m, editable, onLogin, onChanged }: { m: Machine; editable: boolean; onLogin: (account: string) => void; onChanged: () => Promise<void> }) {
  const { t } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  const forget = (account: string) => confirm({
    title: t('Forget the login of {account} on {name}?', { account, name: m.name }),
    consequence: t('People then sign in at its prompt, and agents cannot if it asks for a login.'),
    confirmLabel: t('Forget login'),
    run: async () => {
      await api.del('/machines/' + enc(m.name) + '/accounts/' + enc(account) + '/login')
      toast(t('Beacon keeps no login for {account} now', { account }))
      await onChanged()
    },
  })
  const columns: Column<MachineAccountView>[] = [
    { key: 'name', header: t('Account'), primary: true, render: a => <strong>{a.name}</strong> },
    { key: 'note', header: t('Note'), render: a => a.note ?? null },
    { key: 'state', header: t('Login'), value: a => (a.login_set ? 'kept' : ''), render: a => <LoginKept login={a} /> },
    ...(editable ? [{
      key: 'actions', header: '', align: 'end', width: '210px', sortable: false, searchable: false, className: 'row-does',
      render: a => <>
        <button type="button" className="button btn-sm" onClick={() => onLogin(a.name)}>{a.login_set ? t('Change login') : t('Set login')}</button>
        {a.login_set && <button type="button" className="button btn-sm" onClick={() => forget(a.name)}>{t('Forget login')}</button>}
      </>,
    } as Column<MachineAccountView>] : []),
  ]
  return <><DataTable label={t('Accounts')} rows={m.accounts} columns={columns} rowKey={a => a.name} pageSize={0} search={false} />{confirmDialog}</>
}

// Reachers lists who may use a machine: as which accounts, and the access rules that say so.
function Reachers({ reachers }: { reachers: Reacher[] }) {
  const { t } = useI18n()
  const rules = useResource<{ rules: AccessRule[] }>(useCan('status:read') ? '/access-rules' : null) // for their names
  const byID = useMemo(() => new Map((rules.data?.rules ?? []).map(r => [r.id, r])), [rules.data])
  const names = (r: Reacher) => r.rules.map(id => ruleName(t, id, byID.get(id)))
  const columns: Column<Reacher>[] = [
    { key: 'name', header: t('Name'), primary: true, render: r => <Who name={r.name} kind={r.kind} /> },
    { key: 'accounts', header: t('Accounts'), value: r => r.access.map(a => a.account).join(', '), render: r => <span className="tag-list">{r.access.map(a => <Tag key={a.account} name={a.account} />)}</span> },
    {
      key: 'rules', header: t('Access rules'), value: r => (r.owner ? t('Owner') : names(r).join(', ')),
      render: r => r.owner ? <span className="muted-text">{t('Owner')}</span>
        : <span className="links-line">{r.rules.map(id => <Link key={id} href={href('/access-rules?rule=' + enc(id))}>{ruleName(t, id, byID.get(id))}</Link>)}</span>,
    },
  ]
  return <DataTable label={t('Authorised users')} rows={reachers} columns={columns} rowKey={r => r.subject} search={reachers.length > 8} defaultSort={{ key: 'name', dir: 'asc' }}
    empty={<EmptyState icon="users" title={t('Nobody yet')} />} />
}

// SettingsHistory lists the versions of a machine's settings; a row unfolds what it changed, and an older one
// can be brought back.
function SettingsHistory({ name, version, paths, editable, onChanged }: { name: string; version: number; paths: Map<string, string>; editable: boolean; onChanged: () => Promise<void> }) {
  const { t } = useI18n()
  const history = useResource<History>('/machines/' + enc(name) + '/history')
  useEffect(() => { void history.reload() }, [version])
  const all = history.data?.revisions // the latest first
  const facts = (md: Revision['metadata']): Record<string, string> => ({
    [t('Accounts')]: (md.accounts ?? [{ name: md.user }]).map(a => a.name + (a.note ? ' (' + a.note + ')' : '')).join(', '),
    [t('Note')]: md.note ?? '',
    [t('Machine groups')]: (md.groups ?? []).map(g => paths.get(g) ?? g).join(', '),
    [t('Labels')]: Object.entries(md.labels ?? {}).map(([k, v]) => k + '=' + v).join(', '),
    [t('Gateway')]: md.gateway ?? '',
    [t('Operating system')]: !md.platform || md.platform === 'linux' ? 'Linux' : t('Other'), // none said is Linux
    [t('Database ports')]: portsText(md.databases ?? []),
    [t('Core')]: md.critical ? t('Yes') : '',
  })
  // changes are what a version set, as from and to; of the oldest one, all it had
  const changes = (r: Revision) => {
    const before = all?.[all.indexOf(r) + 1]
    const was = before && facts(before.metadata)
    return Object.entries(facts(r.metadata)).filter(([k, v]) => (was ? was[k] !== v : v)).map(([k, v]) => ({ what: k, from: was?.[k], to: v }))
  }
  async function restore(v: number) {
    try {
      await api.post('/machines/' + enc(name) + '/restore', { version: v, if_version: history.data!.version })
      toast(t('Settings of version {version} restored', { version: v }))
      await Promise.all([history.reload(), onChanged()])
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const action = (r: Revision) => (r.action === 'registered' ? t('Machine added') : r.action === 'restored' ? t('Restored version {version}', { version: r.restored_version ?? '' }) : changes(r).map(c => c.what).join(t(', ')))
  const columns: Column<Revision>[] = [
    { key: 'action', header: t('Change'), primary: true, render: r => <span>{action(r)}</span> },
    { key: 'actor', header: t('Done by'), render: r => r.actor ? <Who name={r.actor} /> : null },
    { key: 'time', header: t('Time'), render: r => <Moment at={r.time} /> },
    {
      key: 'restore', header: '', align: 'end', width: '110px', sortable: false, className: 'row-does',
      render: r => r.version === history.data?.version ? <span className="pill-status success">{t('Current')}</span>
        : editable ? <button type="button" className="button btn-sm" onClick={() => void restore(r.version)}>{t('Restore')}</button> : null,
    },
  ]
  return (
    <DataTable label={t('Settings history')} rows={all} loading={history.loading} error={history.error && errorText(history.error)} columns={columns} rowKey={r => String(r.version)} search={false}
      expand={r => (
        <dl className="facts">
          {changes(r).map(c => <div key={c.what}><dt>{c.what}</dt><dd>{c.from !== undefined && <><del>{c.from || t('None')}</del> → </>}{c.to || t('None')}</dd></div>)}
        </dl>
      )} />
  )
}

// AccountsEditor edits a machine's accounts, the default first.
function AccountsEditor({ accounts, onChange }: { accounts: MachineAccount[]; onChange: (a: MachineAccount[]) => void }) {
  const { t } = useI18n()
  const set = (i: number, a: MachineAccount) => onChange(accounts.map((x, k) => (k === i ? a : x)))
  return (
    <div className="row-editor">
      {accounts.map((a, i) => (
        <div key={i} className="row-editor-row">
          <input aria-label={t('Account')} value={a.name} placeholder="deploy" spellCheck={false} onChange={e => set(i, { ...a, name: e.target.value.trim() })} />
          <input aria-label={t('What it may do')} value={a.note ?? ''} placeholder={t('What it may do there')} onChange={e => set(i, { ...a, note: e.target.value })} />
          <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: a.name })} disabled={accounts.length === 1} onClick={() => onChange(accounts.filter((_, k) => k !== i))}><Icon name="x" size="xs" /></button>
        </div>
      ))}
      <button type="button" className="button btn-sm" onClick={() => onChange([...accounts, { name: '' }])}><Icon name="plus" size="xs" /><span>{t('Add account')}</span></button>
    </div>
  )
}

function LabelsEditor({ labels, onChange }: { labels: [string, string][]; onChange: (l: [string, string][]) => void }) {
  const { t } = useI18n()
  return (
    <div className="row-editor">
      {labels.map(([k, v], i) => (
        <div key={i} className="row-editor-row">
          <input aria-label={t('Label key')} value={k} placeholder="env" spellCheck={false} onChange={e => onChange(labels.map((x, n) => (n === i ? [e.target.value.trim().toLowerCase(), x[1]] : x)))} />
          <input aria-label={t('Label value')} value={v} placeholder="prod" onChange={e => onChange(labels.map((x, n) => (n === i ? [x[0], e.target.value] : x)))} />
          <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: k })} onClick={() => onChange(labels.filter((_, n) => n !== i))}><Icon name="x" size="xs" /></button>
        </div>
      ))}
      <button type="button" className="button btn-sm" onClick={() => onChange([...labels, ['', '']])}><Icon name="plus" size="xs" /><span>{t('Add label')}</span></button>
    </div>
  )
}

// DatabasesEditor lists the ports behind a machine that are databases', each with its kind.
function DatabasesEditor({ databases, onChange }: { databases: MachineDatabase[]; onChange: (d: MachineDatabase[]) => void }) {
  const { t } = useI18n()
  return (
    <div className="row-editor">
      {databases.map((d, i) => (
        <div key={i} className="row-editor-row">
          <input aria-label={t('Port')} type="number" min={1} max={65535} value={d.port || ''} placeholder="5432"
            onChange={e => onChange(databases.map((x, n) => (n === i ? { ...x, port: Number(e.target.value) } : x)))} />
          <select aria-label={t('Kind')} value={d.kind} onChange={e => onChange(databases.map((x, n) => (n === i ? { ...x, kind: e.target.value } : x)))}>
            <option value="postgres">PostgreSQL</option>
            <option value="mysql">MySQL</option>
          </select>
          <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: String(d.port) })} onClick={() => onChange(databases.filter((_, n) => n !== i))}><Icon name="x" size="xs" /></button>
        </div>
      ))}
      <button type="button" className="button btn-sm" onClick={() => onChange([...databases, { port: 0, kind: 'postgres' }])}><Icon name="plus" size="xs" /><span>{t('Add database port')}</span></button>
    </div>
  )
}

// GroupPicker ticks the machine groups something is in.
export function GroupPicker({ groups, value, onChange }: { groups: MachineGroup[]; value: string[]; onChange: (v: string[]) => void }) {
  const { t } = useI18n()
  if (groups.length === 0) return <p className="muted-text">{t('No machine groups')}</p>
  return (
    <ul className="group-picks">
      {groups.map(g => (
        <li key={g.id}>
          <label>
            <input type="checkbox" checked={value.includes(g.id)} onChange={e => onChange(e.target.checked ? [...value, g.id] : value.filter(x => x !== g.id))} />
            <span>{g.path}</span>
          </label>
        </li>
      ))}
    </ul>
  )
}

function problemText(t: (s: string, v?: Record<string, string | number>) => string, err: unknown): string {
  if (err instanceof ApiError && err.code === 'machine.alias') return t('Another machine has this address or host key.')
  return errorText(err)
}

// GatewaySelect picks the machine Beacon reaches another through, as ssh -J does: none, or a machine
// Beacon reaches over SSH at its address or through its own connector (behind no gateway itself: one
// hop; a Telnet device is nobody's gateway).
function GatewaySelect({ id, machines, self, value, disabled, onChange }: {
  id: string
  machines: Machine[]
  self?: string
  value: string
  disabled?: boolean
  onChange: (v: string) => void
}) {
  const { t } = useI18n()
  const candidates = machines.filter(m => !m.gateway && m.name !== self && !isTelnet(m))
  return (
    <select id={id} value={value} disabled={disabled} onChange={e => onChange(e.target.value)}>
      <option value="">{t('Direct')}</option>
      {candidates.map(m => <option key={m.name} value={m.name}>{m.connector ? t('{name} (behind NAT)', { name: m.name }) : m.name + ' · ' + m.address}</option>)}
    </select>
  )
}

function EditMachine({ machine, groups, machines, onClose, onSaved }: { machine: Machine; groups: MachineGroup[]; machines: Machine[]; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const me = useMe()
  const draft = useDraft({
    note: machine.note ?? '', gateway: machine.gateway ?? '', platform: machine.platform, groups: machine.groups, labels: Object.entries(machine.labels), databases: machine.databases ?? [],
    critical: !!machine.critical,
  }, machine.metadata_version)
  const { value: v, own, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const telnet = isTelnet(machine)
  const forgets = telnet && 'gateway' in own && machine.accounts.some(a => a.login_set) // another machine would see it typed
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await draft.save(({ labels, databases, ...own }, version) => api.patch('/machines/' + enc(machine.name), {
        ...own, labels: labels && Object.fromEntries(labels.filter(([k]) => k)), databases: databases?.filter(d => d.port), if_version: version,
      }))
      toast(t('Machine {name} saved', { name: machine.name }))
      await onSaved()
    } catch (err) {
      setError(problemText(t, err))
    } finally {
      setBusy(false)
    }
  }
  const words: Labels<typeof v> = {
    note: t('Note'), gateway: t('Gateway'), platform: t('Operating system'), critical: t('Core'), databases: [t('Database ports'), portsText],
    groups: [t('Machine groups'), ids => ids.map(id => groups.find(g => g.id === id)?.path ?? id).join(t(', '))], labels: [t('Labels'), l => labelsText(Object.fromEntries(l))],
  }
  return (
    <Dialog wide title={t('Edit {name}', { name: machine.name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="edit-machine" className="button primary" disabled={busy}>{t('Save')}</button>
      </>}>
      <form id="edit-machine" className="ws-form" onSubmit={save}>
        <Field label={t('Note')} htmlFor="em-note"><input id="em-note" value={v.note} onChange={e => set({ note: e.target.value })} /></Field>
        <div className="field-pair">
          {!machine.connector && (
            <Field label={t('Gateway')} htmlFor="em-gateway"
              help={machine.gateway_for?.length
                ? t('Machines go through this one, so it has no gateway itself.')
                : t('Changing it closes what is open on the old route.')}>
              <GatewaySelect id="em-gateway" machines={machines} self={machine.name} value={v.gateway} disabled={!!machine.gateway_for?.length} onChange={gateway => set({ gateway })} />
            </Field>
          )}
          <Field label={t('Operating system')} htmlFor="em-platform">
            <select id="em-platform" value={v.platform} onChange={e => set({ platform: e.target.value })}><option value="linux">Linux</option><option value="other">{t('Other')}</option></select>
          </Field>
        </div>
        {forgets && (
          <div className="check-result bad" role="note">
            <Icon name="circle-alert" size="xs" />
            <div className="check-result-body"><p>{t('The destination changed. Saving deletes its logins.')}</p></div>
          </div>
        )}
        <div className="field-pair">
          <Field label={t('Machine groups')}><GroupPicker groups={groups} value={v.groups} onChange={picked => set({ groups: picked })} /></Field>
          <Field label={t('Labels')}><LabelsEditor labels={v.labels} onChange={labels => set({ labels })} /></Field>
        </div>
        {!telnet && (
          <Field label={t('Database ports')} help={t('SQL forwarded to these ports through it is recorded, unless the client uses TLS.')}>
            <DatabasesEditor databases={v.databases} onChange={databases => set({ databases })} />
          </Field>
        )}
        {me.role === 'owner' && (
          <label className="check-line"><input type="checkbox" checked={v.critical} onChange={e => set({ critical: e.target.checked })} /> {t('Core machine: only an owner changes it')}</label>
        )}
        <FormProblem draft={draft} labels={words} error={error} />
      </form>
    </Dialog>
  )
}

// AddMachine adds a machine, in the group on show; its page then has the script to run on it.
function AddMachine({ groups, machines, group, onClose, onAdded }: { groups: MachineGroup[]; machines: Machine[]; group?: string; onClose: () => void; onAdded: (m: Machine) => Promise<void> }) {
  const { t } = useI18n()
  const me = useMe()
  const [name, setName] = useState('')
  const [telnet, setTelnet] = useState(false)
  const [natChosen, setNat] = useState(false)
  const nat = natChosen && !telnet // a Telnet device runs no connector
  const [address, setAddress] = useState('')
  const [gateway, setGateway] = useState('')
  const [connectorKey, setConnectorKey] = useState('')
  const [accounts, setAccounts] = useState<MachineAccount[]>([{ name: 'beacon' }])
  const [labels, setLabels] = useState<[string, string][]>([])
  const [picked, setPicked] = useState<string[]>(group ? [group] : [])
  const [platform, setPlatform] = useState('linux')
  const [critical, setCritical] = useState(false)
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const named = accounts.filter(a => a.name)
      const added = await api.post<{ machine: Machine }>('/machines', {
        name: name.trim(), address: nat ? 'connector' : address.trim(), gateway: !nat && gateway ? gateway : undefined,
        protocol: telnet ? 'telnet' : undefined, user: telnet ? undefined : named[0]?.name, accounts: telnet ? undefined : named, platform: telnet ? 'other' : platform,
        labels: Object.fromEntries(labels.filter(([k]) => k)), groups: picked, critical, note, connector_key: nat ? connectorKey.trim() : undefined,
      })
      toast(t('Machine {name} added', { name: added.machine.name }))
      await onAdded(added.machine)
    } catch (err) {
      setError(problemText(t, err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog wide title={t('Add machine')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="add-machine" className="button primary" disabled={busy || !name || (!nat && !address)}>{busy ? t('Adding…') : t('Add machine')}</button>
      </>}>
      <form id="add-machine" className="ws-form" onSubmit={save}>
        <div className="field-pair">
          <Field label={t('Name')} htmlFor="am-name" help={t('Lower-case letters, digits and dashes')}>
            <input id="am-name" value={name} autoFocus spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
          </Field>
          <Field label={t('Note')} htmlFor="am-note"><input id="am-note" value={note} onChange={e => setNote(e.target.value)} /></Field>
        </div>
        <div className="field-pair">
          <Field label={t('Protocol')}>
            <div className="segmented-choice">
              <label><input type="radio" name="am-protocol" checked={!telnet} onChange={() => setTelnet(false)} /> SSH</label>
              <label><input type="radio" name="am-protocol" checked={telnet} onChange={() => setTelnet(true)} /> {t('Telnet, for a network device')}</label>
            </div>
          </Field>
          {!telnet && (
            <Field label={t('Route')}>
              <div className="segmented-choice">
                <label><input type="radio" name="am-route" checked={!nat} onChange={() => setNat(false)} /> {t('At an address')}</label>
                <label><input type="radio" name="am-route" checked={nat} onChange={() => setNat(true)} /> {t('Behind NAT')}</label>
              </div>
            </Field>
          )}
        </div>
        {telnet && <TelnetWarning />}
        {nat
          ? <Field label={t('Connector key')} htmlFor="am-key" help={t('The machine\'s /etc/ssh/beacon_connect_key.pub, which can wait until later')}>
            <textarea id="am-key" className="mono-textarea" rows={2} value={connectorKey} onChange={e => setConnectorKey(e.target.value)} />
          </Field>
          : <div className="field-pair">
            <Field label={t('Address')} htmlFor="am-address" help={telnet
              ? (gateway
                ? t('host or host:port in the gateway\'s network, port 23 by default')
                : t('host or host:port, port 23 by default'))
              : gateway
                ? t('host or host:port in the gateway\'s network, port 22 by default')
                : t('host or host:port, port 22 by default')}>
              <input id="am-address" value={address} spellCheck={false} placeholder={gateway ? '10.0.0.12' : telnet ? 'switch-1.example.com' : 'edge-1.example.com'} onChange={e => setAddress(e.target.value)} />
            </Field>
            <Field label={t('Gateway')} htmlFor="am-gateway" help={telnet
              ? t('Keeps the plaintext in the device\'s network, if its sshd allows TCP forwarding.')
              : t('Relays SSH to it as ssh -J does, if its sshd allows TCP forwarding.')}>
              <GatewaySelect id="am-gateway" machines={machines} value={gateway} onChange={setGateway} />
            </Field>
          </div>}
        {!telnet && <Field label={t('Accounts')} help={t('The first is the default.')}><AccountsEditor accounts={accounts} onChange={setAccounts} /></Field>}
        <div className="field-pair">
          <Field label={t('Machine groups')}><GroupPicker groups={groups} value={picked} onChange={setPicked} /></Field>
          <div className="ws-form">
            {!telnet && (
              <Field label={t('Operating system')} htmlFor="am-platform">
                <select id="am-platform" value={platform} onChange={e => setPlatform(e.target.value)}><option value="linux">Linux</option><option value="other">{t('Other')}</option></select>
              </Field>
            )}
            <Field label={t('Labels')}><LabelsEditor labels={labels} onChange={setLabels} /></Field>
          </div>
        </div>
        {me.role === 'owner' && <label className="check-line"><input type="checkbox" checked={critical} onChange={e => setCritical(e.target.checked)} /> {t('Core machine: only an owner changes it')}</label>}
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}

// The prompts Beacon waits for when a login does not say otherwise (internal/sshgate/telnet_login.go).
const defaultPrompts = { login: '(?i)(login|username|user name)\\s*:\\s*$', password: '(?i)password\\s*:\\s*$', shell: '[>#$%]\\s*$' }

type MachineUsers = { machine: string; account: string; session: string; users: { name: string; uid: number; home?: string; shell?: string; system?: boolean; account?: boolean }[] }

// DiscoverAccounts lists the users that exist on a machine, as JumpServer's account discovery does:
// Beacon reads them through a session on record, as the default account the reader may use (GET
// /machines/{name}/users), and changes nothing there. The system's own users are left out until asked
// for. A person who may change the machine adds the users chosen as its accounts, as the bar over the
// machines does (POST /machines/bulk): no secret, as Beacon signs in with its certificates.
function DiscoverAccounts({ name, canAdd, onClose, onAdded }: { name: string; canAdd: boolean; onClose: () => void; onAdded: () => Promise<void> }) {
  const { t } = useI18n()
  const found = useResource<MachineUsers>('/machines/' + enc(name) + '/users')
  const [all, setAll] = useState(false)
  const [chosen, setChosen] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const users = found.data?.users ?? []
  // what a person reads beside root, with the command in its own type: the words before it, and after it
  const onlyHost = t('Only {command} on the host may add root.').split('{command}')
  const system = users.filter(u => u.system && !u.account).length
  const shown = users.filter(u => all || !u.system || u.account)
  async function add() {
    setBusy(true)
    try {
      const out = await api.post<{ results: { ok: boolean; error?: string }[] }>('/machines/bulk', { machines: [name], add_accounts: chosen.map(n => ({ name: n })) })
      const refused = out.results.find(r => !r.ok)
      if (refused) {
        toast(say(refused.error ?? ''), 'danger')
        return
      }
      toast(t('Accounts added to {name}: {accounts}', { name, accounts: chosen.join(t(', ')) }))
      if (found.data) found.setData({ ...found.data, users: found.data.users.map(u => (chosen.includes(u.name) ? { ...u, account: true } : u)) })
      setChosen([])
      await onAdded()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog wide title={t('Users on {name}', { name })} subtitle={found.data && t('Read as {account}', { account: found.data.account })} onClose={onClose}
      footer={canAdd && <button type="button" className="button primary" disabled={busy || chosen.length === 0} onClick={() => void add()}>{t('Add accounts ({count})', { count: chosen.length })}</button>}>
        {found.error ? <p className="operation-error">{errorText(found.error)}</p> : !found.data ? <SkeletonRows rows={4} /> : (
          <>
            {system > 0 && <label className="check-line"><input type="checkbox" checked={all} onChange={e => setAll(e.target.checked)} /> {t('Show system users ({count})', { count: system })}</label>}
            {shown.length === 0 ? <p className="muted-text">{t('Only system users')}</p> : (
              <table className="mini-table pick-table">
                <thead><tr><th>{t('Account')}</th><th>UID</th><th className="file-wide">{t('Shell')}</th><th className="file-wide">{t('Home directory')}</th><th /></tr></thead>
                <tbody>
                  {shown.map(u => {
                    // root is added by beacon machine on the host alone: the console offers it to nobody
                    const root = u.name === 'root' && !u.account
                    return (
                      <tr key={u.name}>
                        <td><label className="check-line">
                          <input type="checkbox" disabled={!canAdd || u.account || root} checked={u.account || chosen.includes(u.name)}
                            onChange={e => setChosen(e.target.checked ? [...chosen, u.name] : chosen.filter(x => x !== u.name))} />
                          {u.name}
                        </label></td>
                        <td>{u.uid}</td>
                        <td className="file-wide"><code className="mono-text">{u.shell}</code></td>
                        <td className="file-wide"><code className="mono-text">{u.home}</code></td>
                        <td>{u.account ? <Tag name={t('Already an account')} /> : root && canAdd
                          ? <small className="muted-text">{onlyHost[0]}<code className="mono-text">beacon machine</code>{onlyHost[1]}</small>
                          : u.system && <Tag name={t('System user')} />}</td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            )}
            {!canAdd && <p className="field-help">{t('Adding accounts takes a person who may change the machine.')}</p>}
          </>
        )}
    </Dialog>
  )
}

// DeviceLogin gives Beacon the login of a Telnet device's account, or changes it: write-only, so the
// form starts empty and a field left empty keeps what Beacon keeps. Or it comes from an item of the vault.
function DeviceLogin({ machine, account, onClose, onSaved }: { machine: Machine; account: MachineAccountView; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const kept = !!account.login_set
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [loginPrompt, setLoginPrompt] = useState(account.login_prompt ?? '')
  const [passwordPrompt, setPasswordPrompt] = useState(account.password_prompt ?? '')
  const [shellPrompt, setShellPrompt] = useState(account.shell_prompt ?? '')
  const [seen] = useState(machine) // what the form says of it, though it changes meanwhile
  const { name } = seen
  const from = useVaultSource(account.link, undefined, seen.destination)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body: Record<string, string> = { login_prompt: loginPrompt.trim(), password_prompt: passwordPrompt.trim(), shell_prompt: shellPrompt.trim() }
      if (from.typed && (!kept || username)) body.username = username
      if (from.typed && (!kept || password)) body.password = password
      await api.put('/machines/' + enc(name) + '/accounts/' + enc(account.name) + '/login', { ...body, ...from.body, ...(from.body.vault_item && { if_version: seen.metadata_version }) })
      setPassword('')
      toast(t('Beacon keeps the login for {account}', { account: account.name }))
      await onSaved()
    } catch (err) {
      setProblem(linkError(err, from))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={t('Login for {account} on {name}', { account: account.name, name })} subtitle={placeAddress(seen.destination ?? seen.address, { t })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)}>{t('Cancel')}</button>
        <button type="submit" form="device-login" className="button primary" disabled={busy || !from.ready || from.typed && !username && !password && (!kept || !!account.link)}>{t('Save')}</button>
      </>}>
      <form id="device-login" className="ws-form" onSubmit={e => void submit(e)}>
        <VaultSource from={from} id="device-login" types={['login']} disabled={busy}>
          <Field label={t('Username')} htmlFor="dl-user" help={kept ? t('Leave a field empty to keep what is saved.') : t('Empty if the device asks only for a password')}>
            <input id="dl-user" value={username} autoComplete="off" spellCheck={false} onChange={e => setUsername(e.target.value)} />
          </Field>
          <Field label={t('Password')} htmlFor="dl-pw">
            <input id="dl-pw" type="password" autoComplete="new-password" value={password} onChange={e => setPassword(e.target.value)} />
          </Field>
        </VaultSource>
        <Fold title={t('Device prompts')} open={!!(account.login_prompt || account.password_prompt || account.shell_prompt)}>
          <div className="ws-form">
          <p className="field-help">{t('Regular expressions, empty for the default shown')}</p>
          <Field label={t('Login prompt')} htmlFor="dl-lp">
            <input id="dl-lp" className="mono" value={loginPrompt} spellCheck={false} placeholder={defaultPrompts.login} onChange={e => setLoginPrompt(e.target.value)} />
          </Field>
          <Field label={t('Password prompt')} htmlFor="dl-pp">
            <input id="dl-pp" className="mono" value={passwordPrompt} spellCheck={false} placeholder={defaultPrompts.password} onChange={e => setPasswordPrompt(e.target.value)} />
          </Field>
          <Field label={t('Shell prompt')} htmlFor="dl-sp">
            <input id="dl-sp" className="mono" value={shellPrompt} spellCheck={false} placeholder={defaultPrompts.shell} onChange={e => setShellPrompt(e.target.value)} />
          </Field>
          </div>
        </Fold>
        {problem && <p className="operation-error">{problem}</p>}
      </form>
    </Dialog>
  )
}

type SetupAnswer = { machine: string; output: string; check?: Check }

// SetupMachine has Beacon set a machine up with a login on it given once, as JumpServer pushes accounts:
// it signs in with the login, checks the pinned host key, runs what the machine needs as root and checks
// SSH. Beacon keeps nothing of the login (POST /machines/{name}/setup). onDone gets what the check found, while the
// answer is still being read.
function SetupMachine({ name, onClose, onDone }: { name: string; onClose: () => void; onDone: (check?: Check) => Promise<void> }) {
  const { t } = useI18n()
  const [username, setUsername] = useState('root')
  const [method, setMethod] = useState<'password' | 'key'>('password')
  const [password, setPassword] = useState('')
  const [key, setKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [sudo, setSudo] = useState('')
  const [busy, setBusy] = useState(false)
  const [answer, setAnswer] = useState<SetupAnswer | null>(null)
  const [problem, setProblem] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const done = await api.post<SetupAnswer>('/machines/' + enc(name) + '/setup', {
        username: username.trim(),
        password: method === 'password' ? password : undefined,
        private_key: method === 'key' ? key : undefined,
        passphrase: method === 'key' && passphrase ? passphrase : undefined,
        sudo_password: username.trim() !== 'root' && sudo ? sudo : undefined,
      })
      setAnswer(done)
      void onDone(done.check)
      setPassword('')
      setKey('')
      setPassphrase('')
      setSudo('')
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={t('Set up {name}', { name })} subtitle={answer ? undefined : t('The login is used once and not kept.')} onClose={onClose}
      footer={answer ? <button type="button" className="button primary" onClick={onClose}>{t('Done')}</button> : (
        <>
          <button type="button" className="button" onClick={() => shut(onClose)}>{t('Cancel')}</button>
          <button type="submit" form="machine-setup" className="button primary" disabled={busy || !username.trim() || (method === 'password' ? !password : !key.trim())}>
            {busy ? t('Setting up…') : t('Set up')}
          </button>
        </>
      )}>
      {answer ? (
        <>
          {answer.output && <pre className="mono-block">{answer.output}</pre>}
          {answer.check && <CheckResult check={answer.check} />}
        </>
      ) : (
        <form id="machine-setup" className="ws-form" onSubmit={e => void submit(e)}>
          <Field label={t('Username')} htmlFor="setup-user" help={t('root, or an account that may use sudo.')}>
            <input id="setup-user" value={username} autoComplete="off" spellCheck={false} onChange={e => setUsername(e.target.value)} />
          </Field>
          <div className="segmented-choice" role="radiogroup" aria-label={t('Sign in with')}>
            <label><input type="radio" name="setup-with" checked={method === 'password'} onChange={() => setMethod('password')} /> {t('Password')}</label>
            <label><input type="radio" name="setup-with" checked={method === 'key'} onChange={() => setMethod('key')} /> {t('Private key')}</label>
          </div>
          {method === 'password' ? (
            <Field label={t('Password')} htmlFor="setup-pw">
              <input id="setup-pw" type="password" autoComplete="off" value={password} onChange={e => setPassword(e.target.value)} />
            </Field>
          ) : (
            <>
              <Field label={t('Private key')} htmlFor="setup-key">
                <textarea id="setup-key" className="mono" rows={5} spellCheck={false} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" value={key} onChange={e => setKey(e.target.value)} />
              </Field>
              <Field label={t('Passphrase')} htmlFor="setup-pp">
                <input id="setup-pp" type="password" autoComplete="off" value={passphrase} onChange={e => setPassphrase(e.target.value)} />
              </Field>
            </>
          )}
          {username.trim() !== 'root' && (
            <Field label={t('Sudo password')} htmlFor="setup-sudo" help={t('Only if sudo asks for a password other than the login\'s')}>
              <input id="setup-sudo" type="password" autoComplete="off" value={sudo} onChange={e => setSudo(e.target.value)} />
            </Field>
          )}
          {problem && <p className="operation-error">{problem}</p>}
        </form>
      )}
    </Dialog>
  )
}
