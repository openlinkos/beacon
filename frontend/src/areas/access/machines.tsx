// Machines: the tree of machine groups on the left, the machines in a table on the right, and a drawer
// with one machine (/machines/:name): its accounts, groups and labels, who reaches it, what it needs to
// trust Beacon, a check of its SSH and its settings' history. A Telnet device has no host key or setup
// to show, says plainly that Telnet is not encrypted, and shows instead whether Beacon keeps the login it
// signs in with, which a person sets and nobody reads back. Everything goes through the REST API.
import { useMemo, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { Icon } from '../../icons'
import { api, ApiError, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { href, navigate, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, HeartbeatBar, Menu, Modal, PageHeader, Tag, Tree, copyText, toast, useConfirm } from '../../ui'
import type { Beat, Column, TreeNode } from '../../ui'
import { ConnectWithClient } from './connect'
import { ImportMachines } from './import'
import { databaseText, enc, isTelnet, protocolText, ruleName } from './types'
import type { AccessRule, AccountTemplate, Connectivity as ConnectivityCheck, ConnectivityRun, MachineAccount, MachineAccountView, MachineDatabase, MachineDetail, MachineGroup, MachineList, Machine, Reacher, SSHState } from './types'

const ALL = '*'
const NONE = '-'
export const FAV = '+favourites'

// setFavourite stars a machine for the person, or takes the star away, and says so.
export async function setFavourite(t: (s: string, v?: Record<string, string | number>) => string, m: Machine, on: boolean): Promise<void> {
  try {
    if (on) await api.put('/machines/' + enc(m.name) + '/favourite')
    else await api.del('/machines/' + enc(m.name) + '/favourite')
  } catch (err) {
    toast(errorText(err), 'danger')
  }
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

// groupTree builds the tree of groups, each with the machines in it and under it.
export function groupTree(groups: MachineGroup[], machines: Machine[], allLabel: string, noneLabel: string): TreeNode[] {
  const byParent = new Map<string, MachineGroup[]>()
  for (const g of groups) byParent.set(g.parent ?? '', [...(byParent.get(g.parent ?? '') ?? []), g])
  const under = (id: string): Set<string> => {
    const ids = new Set([id])
    for (const c of byParent.get(id) ?? []) for (const x of under(c.id)) ids.add(x)
    return ids
  }
  const node = (g: MachineGroup): TreeNode => {
    const ids = under(g.id)
    return {
      id: g.id, label: g.name, icon: 'folder',
      count: machines.filter(m => m.groups.some(x => ids.has(x))).length,
      children: (byParent.get(g.id) ?? []).sort((a, b) => a.name.localeCompare(b.name)).map(node),
    }
  }
  const top = (byParent.get('') ?? []).sort((a, b) => a.name.localeCompare(b.name)).map(node)
  const loose = machines.filter(m => m.groups.length === 0).length
  return [{ id: ALL, label: allLabel, icon: 'server', count: machines.length, children: top },
    ...(loose ? [{ id: NONE, label: noneLabel, icon: 'inbox', count: loose }] : [])]
}

// descendants are a group's ID and those under it.
function descendants(groups: MachineGroup[], id: string): Set<string> {
  const out = new Set([id])
  let grew = true
  while (grew) {
    grew = false
    for (const g of groups) if (g.parent && out.has(g.parent) && !out.has(g.id)) { out.add(g.id); grew = true }
  }
  return out
}

// TelnetWarning says what a Telnet device is, wherever one is added or shown.
function TelnetWarning() {
  const { t } = useI18n()
  return (
    <div className="check-result bad" role="note">
      <Icon name="circle-alert" size="xs" />
      <div className="check-result-body">
        <strong>{t('Telnet is not encrypted')}</strong>
        <p>{t('Beacon cannot verify the device, and anyone on the way can read what passes, passwords included. Use it only on networks you trust, or through a gateway in the device\'s network. Beacon signs in with the login it keeps for the device, for people and agents alike; without one, people sign in at its prompt. It has a shell and no files.')}</p>
      </div>
    </div>
  )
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

// CheckPill is a check's outcome: Ready, or where it stopped, with what it means and when on hover.
function CheckPill({ c, telnet }: { c: ConnectivityCheck; telnet?: boolean }) {
  const { t, format } = useI18n()
  const words = (telnet && telnetCheckWords[c.status]) || checkWords[c.status]
  const title = (words ? t(words) + ' ' : '') + t('Checked {when}.', { when: format.relative(c.checked_at) })
  return <span className={'pill-status ' + (c.status === 'ready' ? 'success' : 'danger')} title={title}>{c.status === 'ready' ? t('Ready') : c.status}</span>
}

// CheckHistory is an account's checks as a bar, one mark for each run of the same outcome (at most 50,
// over 30 days), the latest on the right, with since when it has been as it is.
function CheckHistory({ runs }: { runs: ConnectivityRun[] }) {
  const { t, format } = useI18n()
  const word = (s: string) => (s === 'ready' ? t('Ready') : s)
  const beats: Beat[] = runs.map(r => ({
    status: r.status === 'ready' ? 'up' : 'down', time: r.to,
    tip: r.checks === 1
      ? t('{status} at {time}', { status: word(r.status), time: format.dateTime(r.to) })
      : t('{status} from {from} to {to}, {count} checks', { status: word(r.status), from: format.dateTime(r.from), to: format.dateTime(r.to), count: r.checks }),
  }))
  const last = runs[runs.length - 1]
  return (
    <div className="account-history">
      <HeartbeatBar beats={beats} max={50} label={t('Its checks: {count} runs of the same outcome', { count: runs.length })} />
      <small className="muted-text">{t('{status} since {when}', { status: word(last.status), when: format.relative(last.from) })}</small>
    </div>
  )
}

export function MachinesPage({ selected }: { selected?: string }) {
  const { t, format } = useI18n()
  const writer = useCan('machines:write')
  const ssh = useCan('machines:ssh')
  const list = useResource<MachineList>('/machines', { interval: 30_000 })
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const group = useQueryParam('group') || ALL
  const state = useQueryParam('state')
  const label = useQueryParam('label')
  const connectivity = useQueryParam('connectivity')
  const [adding, setAdding] = useState(false)
  const [importing, setImporting] = useState(false)
  const [groupForm, setGroupForm] = useState<MachineGroup | 'new' | null>(null)
  const [confirm, confirmDialog] = useConfirm()
  const channel = useResource<SSHState>('/ssh')
  const me = useMe()
  // the outcome of Check SSH on the machines chosen in the table, by name: as it came, or what failed
  const [checks, setChecks] = useState<Record<string, Check | 'checking' | string>>({})
  // the machines chosen in the table whose groups, labels, accounts or note are being changed, and how to clear the choice after
  const [bulk, setBulk] = useState<{ kind: BulkKind; names: string[]; done: () => void } | null>(null)

  const machines = list.data?.machines ?? []
  const allGroups = groups.data?.groups ?? []
  const paths = useMemo(() => new Map(allGroups.map(g => [g.id, g.path])), [allGroups])
  const person = me.kind === 'person'
  const nodes = useMemo(() => [
    ...(person ? [{ id: FAV, label: t('Favourites'), icon: 'star', count: machines.filter(m => m.favourite).length }] : []),
    ...groupTree(allGroups, machines, t('All machines'), t('Not in a group')),
  ], [allGroups, machines, t, person])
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
  // when it is Telnet, SSH being every other machine's.
  const columns: Column<Machine>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '30%',
      render: m => (
        <span className="machine-name">
          <span className="machine-title">
            {person && <Star m={m} onChange={() => void list.reload()} />}
            <strong title={m.name}>{m.name}</strong>
            {m.critical && <span className="pill-status warning">{t('Core')}</span>}
          </span>
          {m.note && <small title={m.note}>{m.note}</small>}
        </span>
      ),
      value: m => m.name + ' ' + (m.note ?? '') + ' ' + Object.entries(m.labels).map(([k, v]) => k + '=' + v).join(' '),
    },
    { key: 'address', header: t('Address'), render: m => m.connector ? <span className="muted-text nowrap">{t('Behind NAT')}</span> : <code className="mono-text cell-clip" title={m.address}>{m.address}</code>, value: m => m.address },
    {
      key: 'accounts', header: t('Accounts'), searchable: true,
      value: m => (isTelnet(m) ? '' : m.accounts.map(a => a.name).join(' ')),
      render: m => isTelnet(m)
        ? <span className="muted-text">{t('At its prompt')}</span>
        : (
          <span className="account-names">
            {m.accounts.map(a => <code key={a.name} className={m.access.some(g => g.account === a.name) ? undefined : 'muted-text'} title={a.note}>{a.name}</code>)}
          </span>
        ),
    },
    {
      key: 'labels', header: t('Labels'), width: '16%', phone: false, value: m => Object.keys(m.labels).join(' '),
      render: m => (
        <span className="tag-list cell-fill" title={Object.entries(m.labels).map(([k, v]) => k + '=' + v).join(', ') || undefined}>
          {Object.entries(m.labels).map(([k, v]) => <Tag key={k} name={k} value={v} />)}
        </span>
      ),
    },
    {
      key: 'connection', header: t('Connection'),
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
      key: 'connectivity', header: t('Connectivity'),
      value: m => { const c = checks[m.name] ?? m.connectivity; return typeof c === 'object' ? c.status : c ?? '' },
      render: m => <Connectivity m={m} check={checks[m.name]} />,
    },
    {
      key: 'last', header: t('Last session'), phone: false, className: 'col-last-session',
      value: m => m.last_session?.started ?? '',
      render: m => m.last_session
        ? <a href={href('/sessions/' + enc(m.last_session.id))} title={m.last_session.actor} onClick={e => e.stopPropagation()}>
          {m.last_session.live ? <span className="pill-status success">{t('Live')}</span> : format.relative(m.last_session.started)}
        </a>
        : <span className="muted-text">{t('Never')}</span>,
    },
  ]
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
    if (open.length) navigate(href('/terminal?machine=' + open.map(m => enc(m.name)).join(',')))
  }
  // removeAll removes the machines chosen, each checked and recorded as its own, after a confirmation.
  function removeAll(chosen: Machine[], clear: () => void) {
    const one = chosen.length === 1
    confirm({
      title: one ? t('Remove the machine {name}?', { name: chosen[0].name }) : t('Remove {count} machines?', { count: chosen.length }),
      consequence: one
        ? t('Beacon forgets it and closes what is open on it; its sessions stay on record. Remove Beacon\'s certificate authority from the machine as well, so that nobody can add it again and reach it.')
        : t('Beacon forgets them and closes what is open on them; their sessions stay on record. A core machine is removed only by an owner, and a gateway other machines go through stays.'),
      confirmLabel: one ? t('Remove machine') : t('Remove machines'),
      run: async () => {
        const out = await api.post<{ results: MachineResult[] }>('/machines/bulk', { machines: chosen.map(m => m.name), remove: true })
        reportChange(t, out.results)
        clear()
        await list.reload()
      },
    })
  }
  if (ssh) {
    columns.push({
      key: 'actions', header: '', sortable: false, searchable: false, align: 'end', width: '48px',
      render: m => m.access.length > 0
        ? <a className="button btn-sm icon-only" href={href('/terminal?machine=' + enc(m.name))} title={t('Open a terminal')} aria-label={t('Open a terminal on {name}', { name: m.name })} onClick={e => e.stopPropagation()}><Icon name="terminal" size="xs" /></a>
        : null,
    })
  }

  const chip = (value: string, text: string) => (
    <button type="button" className={'filter-chip' + (state === value ? ' active' : '')} aria-pressed={state === value}
      onClick={() => setQuery({ state: state === value ? null : value })}>{text}</button>
  )

  function removeGroup(g: MachineGroup) {
    confirm({
      title: t('Delete the machine group {name}?', { name: g.path }),
      consequence: t('Its machines leave it, and rules that select it stop doing so. A group with groups under it cannot be deleted.'),
      confirmLabel: t('Delete machine group'),
      run: async () => {
        await api.del('/machine-groups/' + enc(g.id))
        toast(t('Machine group {name} deleted', { name: g.name }))
        setQuery({ group: null })
        await Promise.all([groups.reload(), list.reload()])
      },
    })
  }

  // The pause switch closes what is open on every machine and refuses new sessions; only a person resumes.
  // The whole console shows it, so the page reloads once it is thrown.
  const paused = channel.data?.paused ?? me.features.ssh_paused
  function pause() {
    confirm({
      title: t('Pause all SSH access'),
      consequence: t('Closes every open session and refuses new ones until a person resumes access.'),
      confirmLabel: t('Pause'),
      run: async () => {
        await api.post('/ssh/pause')
        location.reload()
      },
    })
  }
  async function resume() {
    try {
      await api.post('/ssh/resume')
      location.reload()
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }

  return (
    <div className="page-stack">
      <PageHeader
        title={t('Machines')}
        subtitle={t('The machines people and agents reach through the bastion, by group.')}
        actions={writer && (
          <>
            {!paused && channel.data?.enabled && (
              <button type="button" className="button" onClick={pause}>
                <Icon name="pause" size="xs" /><span>{t('Pause all SSH access')}</span>
              </button>
            )}
            <Menu label={t('More actions')} items={[
              { label: t('Import machines from a CSV file'), icon: 'upload', onSelect: () => setImporting(true) },
            ]} />
            <button type="button" className="button primary" onClick={() => setAdding(true)}>
              <Icon name="plus" size="xs" /><span>{t('Add machine')}</span>
            </button>
          </>
        )}
      />
      {importing && <ImportMachines groups={allGroups} onClose={() => setImporting(false)} onDone={() => void list.reload()} />}
      {paused && (
        <div className="paused-banner" role="status">
          <Icon name="pause" size="sm" />
          <div>
            <strong>{t('SSH access is paused for all machines.')}</strong>
            <p>
              {channel.data?.paused_since && <>{t('Paused')} {format.dateTime(channel.data.paused_since)} · </>}
              {t('Only a person, or beacon ssh resume on the host, resumes SSH access.')}
            </p>
          </div>
          {writer && me.kind === 'person' && (
            <button type="button" className="button" onClick={() => void resume()}>
              <Icon name="play" size="xs" /><span>{t('Resume SSH access')}</span>
            </button>
          )}
        </div>
      )}
      <div className="tree-table">
        <aside className="tree-pane" aria-label={t('Machine groups')}>
          <label className="tree-select">
            <span className="sr-only">{t('Machine groups')}</span>
            <select value={group} onChange={e => setQuery({ group: e.target.value === ALL ? null : e.target.value })}>
              {person && <option value={FAV}>{t('Favourites')}</option>}
              <option value={ALL}>{t('All machines')}</option>
              {allGroups.map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
            </select>
          </label>
          <Tree nodes={nodes} selected={group} label={t('Machine groups')} onSelect={id => setQuery({ group: id === ALL ? null : id })} defaultExpanded={[ALL]} />
          {writer && (
            <div className="tree-actions">
              <button type="button" className="button btn-sm" onClick={() => setGroupForm('new')}><Icon name="plus" size="xs" /><span>{t('Add machine group')}</span></button>
              {current && (
                <Menu label={t('Actions for {name}', { name: current.name })} items={[
                  { label: t('Rename or move'), icon: 'edit', onSelect: () => setGroupForm(current) },
                  { label: t('Delete'), icon: 'trash', danger: true, onSelect: () => removeGroup(current) },
                ]} />
              )}
            </div>
          )}
        </aside>
        <div className="table-pane">
          <DataTable
            label={t('Machines')}
            rows={list.data ? rows : undefined}
            loading={list.loading}
            error={list.error && errorText(list.error)}
            columns={columns}
            rowKey={m => m.name}
            urlState
            selectable={ssh || writer}
            bulkActions={(chosen, clear) => <>
              {ssh && <button type="button" className="button btn-sm" onClick={() => void checkAll(chosen)}><Icon name="shield-check" size="xs" /><span>{t('Check SSH')}</span></button>}
              {ssh && <button type="button" className="button btn-sm" onClick={() => openAll(chosen)}><Icon name="terminal" size="xs" /><span>{t('Open in the terminal')}</span></button>}
              {writer && <button type="button" className="button btn-sm" onClick={() => setBulk({ kind: 'groups', names: chosen.map(m => m.name), done: clear })}><Icon name="folder" size="xs" /><span>{t('Machine groups')}</span></button>}
              {writer && <button type="button" className="button btn-sm" onClick={() => setBulk({ kind: 'labels', names: chosen.map(m => m.name), done: clear })}><Icon name="layers" size="xs" /><span>{t('Labels')}</span></button>}
              {writer && person && <button type="button" className="button btn-sm" onClick={() => setBulk({ kind: 'accounts', names: chosen.map(m => m.name), done: clear })}><Icon name="user" size="xs" /><span>{t('Accounts')}</span></button>}
              {writer && <button type="button" className="button btn-sm" onClick={() => setBulk({ kind: 'note', names: chosen.map(m => m.name), done: clear })}><Icon name="edit" size="xs" /><span>{t('Note')}</span></button>}
              {writer && <button type="button" className="button btn-sm danger" onClick={() => removeAll(chosen, clear)}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>}
              {Object.keys(checks).length > 0 && <button type="button" className="button btn-sm" onClick={() => setChecks({})}>{t('Clear the checks')}</button>}
            </>}
            defaultSort={{ key: 'name', dir: 'asc' }}
            searchPlaceholder={t('Search machines, accounts, labels')}
            filters={<>
              {chip('reachable', t('I reach'))}
              {chip('connected', t('Connected'))}
              {chip('disconnected', t('Disconnected'))}
              {chip('core', t('Core'))}
              <input className="filter-input" type="search" value={label} placeholder={t('Label key=value')} aria-label={t('Filter by label')}
                onChange={e => setQuery({ label: e.target.value })} />
              <select className="filter-input" value={connectivity} aria-label={t('Filter by connectivity')} onChange={e => setQuery({ connectivity: e.target.value || null })}>
                <option value="">{t('Any connectivity')}</option>
                <option value="ok">{t('Ready')}</option>
                <option value="failed">{t('Failing')}</option>
                <option value="unchecked">{t('Not checked')}</option>
                <option value="account_failed">{t('An account failing')}</option>
              </select>
            </>}
            onRowClick={m => navigate(href('/machines/' + enc(m.name)) + location.search)}
            activeKey={selected}
            empty={machines.length === 0
              ? (
                <EmptyState icon="server" title={t('No machines yet')}>
                  {t('Add a machine for people and agents to reach it through Beacon, with certificates valid for minutes and every session recorded.')}
                </EmptyState>
              )
              : current && !state && !label
                ? (
                  <EmptyState icon="folder" title={t('No machines in {name}', { name: current.name })}>
                    {t('Put a machine in this group with Edit on the machine\'s page.')}
                  </EmptyState>
                )
                : <EmptyState icon="search" title={t('No machines match')}>{t('Clear the filters to see every machine.')}</EmptyState>}
          />
        </div>
      </div>
      {selected && list.data && (
        <MachineDrawer key={selected} name={selected} groups={allGroups} paths={paths} machines={machines}
          onClose={() => navigate(href('/machines') + location.search)}
          onChanged={async () => { await list.reload() }} />
      )}
      {adding && <AddMachine groups={allGroups} machines={machines} onClose={() => setAdding(false)} onAdded={async name => { await list.reload(); navigate(href('/machines/' + enc(name))) }} />}
      {bulk && <ChangeMachines kind={bulk.kind} names={bulk.names} groups={allGroups} onClose={() => setBulk(null)}
        onDone={async results => { setBulk(null); reportChange(t, results); bulk.done(); await list.reload() }} />}
      {groupForm && (
        <GroupForm group={groupForm === 'new' ? undefined : groupForm} parent={groupForm === 'new' && current ? current.id : undefined} groups={allGroups}
          onClose={() => setGroupForm(null)}
          onSaved={async g => { setGroupForm(null); await groups.reload(); setQuery({ group: g.id }) }} />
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
      : changed === 0 ? t('Nothing changed: the {count} machines were already so.', { count: results.length })
        : t('{changed} of {count} machines changed; the others were already so.', { changed, count: results.length }))
    return
  }
  toast(t('{failed} of {count} machines were not changed: {why}', { failed: failed.length, count: results.length,
    why: failed.map(r => r.machine + ' (' + (r.error ?? r.code ?? '') + ')').join(t(', ')) }), 'danger')
}

type BulkKind = 'groups' | 'labels' | 'accounts' | 'note'

// ChangeMachines puts the machines chosen in a group or takes them out of one (groups), gives them a label
// or takes one away (labels), gives them an account or takes one away (accounts), or sets or clears their
// note (note): one call for them all (POST /machines/bulk), each machine checked and recorded as the
// change to one machine is.
function ChangeMachines({ kind, names, groups, onClose, onDone }: {
  kind: BulkKind
  names: string[]
  groups: MachineGroup[]
  onClose: () => void
  onDone: (results: MachineResult[]) => void | Promise<void>
}) {
  const { t } = useI18n()
  const [add, setAdd] = useState(true)
  const [group, setGroup] = useState(groups[0]?.id ?? '')
  const [key, setKey] = useState('')
  const [value, setValue] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  // an account template chosen fills the account and its note; the change then names the template
  const templates = useResource<{ templates: AccountTemplate[] }>(kind === 'accounts' ? '/account-templates' : null)
  const [template, setTemplate] = useState('')
  const ready = kind === 'groups' ? !!group : kind === 'note' ? !add || !!value.trim() : !!key.trim() && (kind === 'accounts' || !add || !!value.trim())
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body: Record<string, unknown> = { machines: names }
    if (kind === 'groups') body[add ? 'add_groups' : 'remove_groups'] = [group]
    else if (kind === 'note') body.note = add ? value.trim() : ''
    else if (kind === 'accounts' && add && template) body.template = template
    else if (kind === 'accounts') body[add ? 'add_accounts' : 'remove_accounts'] = add ? [{ name: key.trim(), note: value.trim() }] : [key.trim()]
    else if (add) body.set_labels = { [key.trim()]: value.trim() }
    else body.remove_labels = [key.trim()]
    try {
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
    groups: [t('Put them in a group'), t('Take them out of a group')],
    labels: [t('Give them a label'), t('Take a label away')],
    accounts: [t('Give them an account'), t('Take an account away')],
    note: [t('Give them a note'), t('Clear their notes')],
  }[kind]
  return (
    <Modal open title={title} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="machines-change-form" className="button primary" disabled={busy || !ready}>{t('Change machines')}</button>
      </>}>
      <form id="machines-change-form" className="ws-form" onSubmit={save}>
        <p className="muted-text">{names.join(t(', '))}</p>
        <div className="segmented-choice" role="radiogroup" aria-label={title}>
          <label><input type="radio" name="mc-add" checked={add} onChange={() => setAdd(true)} /> {choices[0]}</label>
          <label><input type="radio" name="mc-add" checked={!add} onChange={() => setAdd(false)} /> {choices[1]}</label>
        </div>
        {kind === 'groups' && (
          <Field label={t('Machine group')} htmlFor="mc-group">
            {groups.length === 0
              ? <p className="muted-text">{t('There are no machine groups yet.')}</p>
              : (
                <select id="mc-group" value={group} onChange={e => setGroup(e.target.value)}>
                  {groups.map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
                </select>
              )}
          </Field>
        )}
        {kind === 'labels' && (
          <>
            <Field label={t('Key')} htmlFor="mc-key"><input id="mc-key" value={key} autoFocus maxLength={63} spellCheck={false} onChange={e => setKey(e.target.value)} /></Field>
            {add && <Field label={t('Value')} htmlFor="mc-value"><input id="mc-value" value={value} maxLength={63} spellCheck={false} onChange={e => setValue(e.target.value)} /></Field>}
          </>
        )}
        {kind === 'accounts' && (
          <>
            {add && !!templates.data?.templates.length && (
              <Field label={t('From an account template')} htmlFor="mc-template">
                <select id="mc-template" value={template} onChange={e => {
                  const x = templates.data?.templates.find(y => y.name === e.target.value)
                  setTemplate(x?.name ?? '')
                  if (x) { setKey(x.name); setValue(x.note ?? '') }
                }}>
                  <option value="">{t('None: give the account here')}</option>
                  {templates.data.templates.map(x => <option key={x.name} value={x.name}>{x.name}{x.note ? ' · ' + x.note : ''}</option>)}
                </select>
              </Field>
            )}
            <Field label={t('Account')} htmlFor="mc-key"><input id="mc-key" value={key} autoFocus maxLength={32} placeholder="deploy" spellCheck={false} disabled={add && !!template} onChange={e => setKey(e.target.value.trim())} /></Field>
            {add && <Field label={t('What it may do')} htmlFor="mc-value"><input id="mc-value" value={value} maxLength={200} placeholder={t('What it may do there')} disabled={!!template} onChange={e => setValue(e.target.value)} /></Field>}
            <p className="field-help">{add
              ? t('A machine that has the account already keeps it as it is. Each machine must have the account and trust Beacon\'s certificate authority for it: What the machine needs, on its page, says how.')
              : t('A machine keeps at least one account; when its default goes, the first account left is its default.')}</p>
          </>
        )}
        {kind === 'note' && add && (
          <Field label={t('Note')} htmlFor="mc-value"><input id="mc-value" value={value} autoFocus maxLength={500} onChange={e => setValue(e.target.value)} /></Field>
        )}
        <p className="field-help">{kind === 'accounts'
          ? t('Each machine is checked and recorded as its own change: a core machine is changed only by an owner, and accounts only by a person.')
          : t('Each machine is checked and recorded as its own change: a core machine is changed only by an owner.')}</p>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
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
  const [name, setName] = useState(group?.name ?? '')
  const [under, setUnder] = useState(group?.parent ?? parent ?? '')
  const [note, setNote] = useState(group?.note ?? '')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const below = group ? descendants(groups, group.id) : new Set<string>()
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const body = { name, parent: under, note }
      const saved = group ? await api.patch<MachineGroup>('/machine-groups/' + enc(group.id), body) : await api.post<MachineGroup>('/machine-groups', body)
      toast(group ? t('Machine group {name} saved', { name: saved.name }) : t('Machine group {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={group ? t('Rename or move {name}', { name: group.name }) : t('Add machine group')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="machine-group-form" className="button primary" disabled={busy || !name.trim()}>{group ? t('Save') : t('Add machine group')}</button>
      </>}>
      <form id="machine-group-form" className="ws-form" onSubmit={save}>
        <Field label={t('Name')} htmlFor="mg-name"><input id="mg-name" value={name} autoFocus maxLength={64} onChange={e => setName(e.target.value)} /></Field>
        <Field label={t('Under')} htmlFor="mg-parent">
          <select id="mg-parent" value={under} onChange={e => setUnder(e.target.value)}>
            <option value="">{t('The top of the tree')}</option>
            {groups.filter(g => !below.has(g.id)).map(g => <option key={g.id} value={g.id}>{g.path}</option>)}
          </select>
        </Field>
        <Field label={t('Note')} htmlFor="mg-note"><input id="mg-note" value={note} maxLength={500} onChange={e => setNote(e.target.value)} /></Field>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
  )
}

type History = { version: number; revisions: { version: number; time: string; actor: string; via: string; action: string; restored_version?: number; metadata: { user: string; critical: boolean; note: string; accounts?: MachineAccount[]; labels?: Record<string, string>; groups?: string[]; gateway?: string } }[] }
type Check = { status: string; route: string; gateway?: string; checked_at: string; account?: string; accounts?: Check[] }

// What each outcome of Check SSH (POST /machines/{name}/check) means, and what to look at.
const checkWords: Record<string, string> = {
  ready: msg('The host key matched and the machine accepted Beacon\'s certificate.'),
  connector_disconnected: msg('The connector is offline. Check that its SSH process is running on the machine.'),
  connector_busy: msg('The connector is still handling an earlier check. Try again shortly.'),
  connector_forward_failed: msg('The connector did not open the configured route to the machine\'s SSH service. Check that sshd is listening on the forwarded port.'),
  gateway_unreachable: msg('Beacon could not connect to the machine\'s gateway. Check the gateway\'s address, firewall and SSH service, or its connector.'),
  gateway_host_key_mismatch: msg('The gateway presented a different host key. Verify its fingerprint on the gateway before changing its pin.'),
  gateway_refused: msg('The gateway did not accept Beacon\'s certificate. Check the gateway\'s default account and that its sshd trusts Beacon\'s certificate authority.'),
  gateway_forward_failed: msg('The gateway could not reach the machine\'s address. Check that its sshd lets its default account forward TCP (AllowTcpForwarding, PermitOpen) and that the address is right in the gateway\'s network.'),
  unreachable: msg('Beacon could not connect to the registered address. Check the machine\'s address, firewall and SSH service.'),
  host_key_unavailable: msg('Beacon has no usable pinned host key. Check the machine\'s registration and host key setup.'),
  host_key_mismatch: msg('The machine presented a different host key. Verify its fingerprint on the machine before changing the pin.'),
  handshake_failed: msg('The SSH handshake ended before Beacon could authenticate. Check the SSH service and its logs.'),
  authentication_incomplete: msg('The host key matched, but certificate login did not complete. Check the machine account, TrustedUserCAKeys and sshd logs.'),
  authentication_skipped: msg('The machine let Beacon in without using its certificate. Check the SSH service\'s authentication settings.'),
  timed_out: msg('The machine did not finish the check in 8 seconds. Check the connection and the SSH service.'),
  telnet_silent: msg('The device took the connection but sent nothing within 5 seconds: it may wait for a key, or not speak Telnet.'),
  telnet_closed: msg('The device closed the connection at once: it may take no more sessions, or none from this address.'),
}

// What Check connection's outcomes mean on a Telnet device, where they differ.
const telnetCheckWords: Record<string, string> = {
  ready: msg('The device answered. Nothing verifies which device it is: Telnet has no host key.'),
  unreachable: msg('Beacon could not connect to the device\'s address. Check the address, the firewall and its Telnet service.'),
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
        <small><code>{check.status}</code>{check.account && !telnet && <> · {t('as {account}', { account: check.account })}</>} · {format.dateTime(check.checked_at)}</small>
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

function Section({ title, actions, children }: { title: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="drawer-section">
      <header><h3>{title}</h3>{actions}</header>
      {children}
    </section>
  )
}

function MachineDrawer({ name, groups, paths, machines, onClose, onChanged }: {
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
  const detail = useResource<MachineDetail>('/machines/' + enc(name))
  const reachers = useResource<{ reachers: Reacher[] }>(me.kind === 'person' || writer ? '/machines/' + enc(name) + '/access' : null)
  const rulesRead = useCan('status:read')
  const rules = useResource<{ rules: AccessRule[] }>(reachers.data && rulesRead ? '/access-rules' : null) // to name the rules it reaches through
  const ruleById = useMemo(() => new Map((rules.data?.rules ?? []).map(r => [r.id, r])), [rules.data])
  const [showHistory, setShowHistory] = useState(false)
  const history = useResource<History>(showHistory ? '/machines/' + enc(name) + '/history' : null)
  const [editing, setEditing] = useState(false)
  const [settingUp, setSettingUp] = useState(false)
  const [loginFor, setLoginFor] = useState<MachineAccountView | null>(null)
  const [discovering, setDiscovering] = useState(false)
  const [connecting, setConnecting] = useState(false)
  const [check, setCheck] = useState<Check | null>(null)
  // what is being checked: '' the default account, '*' each account, or the account named
  const [checking, setChecking] = useState<string | null>(null)
  const [confirm, confirmDialog] = useConfirm()

  if (detail.error?.code === 'machine.not_found') {
    return (
      <Drawer open title={name} onClose={onClose}>
        <EmptyState icon="search" title={t('There is no machine called {name}.', { name })}>{t('It may have been removed.')}</EmptyState>
      </Drawer>
    )
  }
  const m = detail.data?.machine
  // runCheck checks the machine's SSH as the default account, as one account, or as each ('*'); each
  // account's last check and its history then show what came of it
  async function runCheck(account = '') {
    setChecking(account)
    try {
      setCheck(await api.post<Check>('/machines/' + enc(name) + '/check', undefined, { query: account === '*' ? { all: true } : account ? { account } : undefined }))
      await Promise.all([detail.reload(), onChanged()])
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setChecking(null)
    }
  }
  function remove() {
    const through = detail.data?.machine.gateway_for ?? []
    confirm({
      title: t('Remove the machine {name}?', { name }),
      consequence: through.length
        ? t('Other machines go through it as their gateway ({names}): give them another gateway, or none, before removing it.', { names: through.join(t(', ')) })
        : t('Beacon forgets it and closes what is open on it; its sessions stay on record. Remove Beacon\'s certificate authority from the machine as well, so that nobody can add it again and reach it.'),
      confirmLabel: t('Remove machine'),
      run: async () => {
        await api.del('/machines/' + enc(name))
        toast(t('Machine {name} removed', { name }))
        await onChanged()
        onClose()
      },
    })
  }
  function forgetLogin(account: string) {
    confirm({
      title: t('Forget the login of {account} on {name}?', { account, name }),
      consequence: t('Beacon no longer signs in to the device as this account: people type the login at its prompt, and agents reach it only if it asks for none.'),
      confirmLabel: t('Forget login'),
      run: async () => {
        await api.del('/machines/' + enc(name) + '/accounts/' + enc(account) + '/login')
        toast(t('Beacon keeps no login for {account} now', { account }))
        await Promise.all([detail.reload(), onChanged()])
      },
    })
  }
  async function restore(version: number) {
    if (!history.data) return
    try {
      await api.post('/machines/' + enc(name) + '/restore', { version, if_version: history.data.version })
      toast(t('Settings of version {version} restored', { version }))
      await Promise.all([detail.reload(), history.reload(), onChanged()])
    } catch (err) {
      toast(errorText(err), 'danger')
    }
  }
  const shell = m?.access[0]
  const telnet = isTelnet(m)
  return (
    <Drawer open wide title={name} subtitle={m?.note} onClose={onClose}
      footer={m && <>
        {writer && <button type="button" className="button danger drawer-foot-start" onClick={remove}><Icon name="trash" size="xs" /><span>{t('Remove')}</span></button>}
        {writer && <button type="button" className="button" onClick={() => setEditing(true)}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
        {m.reachable && <button type="button" className="button" onClick={() => void runCheck()} disabled={checking !== null}><Icon name="shield-check" size="xs" /><span>{checking === '' ? t('Checking…') : telnet ? t('Check connection') : t('Check SSH')}</span></button>}
        {shell && me.kind === 'person' && <button type="button" className="button" onClick={() => setConnecting(true)}><Icon name="key-round" size="xs" /><span>{t('Connect with your own client')}</span></button>}
        {shell && <a className="button primary" href={href('/terminal?machine=' + enc(name) + '&account=' + enc(shell.account))}><Icon name="terminal" size="xs" /><span>{t('Open terminal')}</span></a>}
      </>}>
      {!m ? <p className="muted-text">{t('Loading…')}</p> : (
        <>
          {telnet && <TelnetWarning />}
          <dl className="facts">
            <div><dt>{t('Address')}</dt><dd className="fact-mono">{m.connector ? t('Behind NAT') : m.address}</dd></div>
            <div><dt>{t('Protocol')}</dt><dd>{protocolText(m.protocol)}</dd></div>
            <div><dt>{t('Connection')}</dt><dd><ConnectionPill m={m} /></dd></div>
            {m.gateway && (
              <div><dt>{t('Gateway')}</dt><dd><a href={href('/machines/' + enc(m.gateway)) + location.search}>{m.gateway}</a> <small className="muted-text">{t('reaches {address} in its network', { address: m.address })}</small></dd></div>
            )}
            {!!m.gateway_for?.length && (
              <div className="fact-wide"><dt>{t('Gateway for')}</dt><dd className="tag-list">
                {m.gateway_for.map(x => <a key={x} href={href('/machines/' + enc(x)) + location.search}>{x}</a>)}
              </dd></div>
            )}
            <div><dt>{t('Operating system')}</dt><dd>{m.platform === 'linux' ? 'Linux' : t('Other')}</dd></div>
            <div><dt>{t('Core')}</dt><dd>{m.critical ? t('Yes: only an owner changes it') : t('No')}</dd></div>
            <div className="fact-wide"><dt>{t('Host key')}</dt><dd className={telnet ? undefined : 'fact-mono'}>{telnet ? t('None: Telnet does not identify the device') : m.host_key_fingerprint || t('Learned when it first connects')}</dd></div>
            {!telnet && <div className="fact-wide"><dt>{t('Database ports')}</dt><dd>{m.databases?.length
              ? m.databases.map(d => d.port + ' ' + databaseText(d.kind)).join(', ')
              : t('None declared: 5432 is read as PostgreSQL and 3306 as MySQL')}</dd></div>}
            {telnet && <div className="fact-wide"><dt>{t('Sign-in')}</dt><dd>{m.accounts.find(a => a.name === m.user)?.login_set
              ? t('Beacon signs in with the login it keeps for {account}, for people and agents alike; nobody sees it, and recordings do not hold the password.', { account: m.user })
              : t('Beacon keeps no login for {account}: a person types it at the device\'s prompt (what is typed at a password prompt is not recorded), and agents reach the device only if it asks for none.', { account: m.user })}</dd></div>}
            <div><dt>{t('Added')}</dt><dd>{format.dateTime(m.added)}{m.added_by ? ' · ' + m.added_by : ''}</dd></div>
          </dl>
          {check
            ? (check.accounts?.length ?? 0) > 1 ? <CheckSummary checks={check.accounts!} /> : <CheckResult check={check} telnet={telnet} />
            : m.connectivity && <CheckResult check={{ ...m.connectivity, route: '' }} telnet={telnet} />}
          {telnet && (
            <Section title={t('Device login')}>
              <ul className="account-list">
                {m.accounts.map(a => (
                  <li key={a.name}>
                    <code className="mono-text">{a.name}</code>
                    {a.login_set ? <span className="pill-status success">{t('Kept by Beacon')}</span> : <span className="pill-status neutral">{t('Not kept')}</span>}
                    {a.note && <span className="muted-text">{a.note}</span>}
                    {writer && me.kind === 'person' && (
                      <span className="account-actions">
                        <button type="button" className="button btn-sm" onClick={() => setLoginFor(a)}><Icon name="key-round" size="xs" /><span>{a.login_set ? t('Change login') : t('Set login')}</span></button>
                        {a.login_set && <button type="button" className="button btn-sm" onClick={() => forgetLogin(a.name)}><Icon name="trash" size="xs" /><span>{t('Forget login')}</span></button>}
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            </Section>
          )}
          {!telnet && <Section title={t('Accounts')} actions={m.reachable && m.access.length > 0 && <>
            <button type="button" className="button btn-sm" onClick={() => setDiscovering(true)}>
              <Icon name="search" size="xs" /><span>{t('Discover accounts')}</span>
            </button>
            {m.access.length > 1 && (
              <button type="button" className="button btn-sm" onClick={() => void runCheck('*')} disabled={checking !== null}>
                <Icon name="shield-check" size="xs" /><span>{checking === '*' ? t('Checking…') : t('Check SSH as each')}</span>
              </button>
            )}
          </>}>
            <ul className="account-list">
              {m.accounts.map((a, i) => {
                const g = m.access.find(x => x.account === a.name)
                return (
                  <li key={a.name}>
                    <code className="mono-text">{a.name}</code>
                    {i === 0 && <Tag name={t('Default')} />}
                    {a.note && <span className="muted-text">{a.note}</span>}
                    <span className="account-actions">
                      {a.connectivity ? <CheckPill c={a.connectivity} /> : <span className="muted-text">{t('Not checked')}</span>}
                      {g && m.reachable && (
                        <button type="button" className="button btn-sm" onClick={() => void runCheck(a.name)} disabled={checking !== null}
                          aria-label={t('Check SSH as {account}', { account: a.name })} title={t('Check SSH as {account}', { account: a.name })}>
                          {checking === a.name ? t('Checking…') : t('Check')}
                        </button>
                      )}
                      {g ? <Tag name={t('You may use it')} /> : <span className="muted-text">{t('You may not use it')}</span>}
                    </span>
                    {!!a.connectivity_history?.length && <CheckHistory runs={a.connectivity_history} />}
                  </li>
                )
              })}
            </ul>
          </Section>}
          <Section title={t('Groups and labels')}>
            <p className="tag-list">
              {m.groups.length ? m.groups.map(g => <Tag key={g} name={paths.get(g) ?? g} />) : <span className="muted-text">{t('Not in a group')}</span>}
            </p>
            <p className="tag-list">
              {Object.keys(m.labels).length ? Object.entries(m.labels).map(([k, v]) => <Tag key={k} name={k} value={v} />) : <span className="muted-text">{t('No labels')}</span>}
            </p>
          </Section>
          {reachers.data && (
            <Section title={t('Who can reach it')}>
              <table className="mini-table">
                <thead><tr><th>{t('Who')}</th><th>{t('As')}</th><th>{t('Through')}</th></tr></thead>
                <tbody>
                  {reachers.data.reachers.map(r => (
                    <tr key={r.subject}>
                      <td><Icon name={r.kind === 'agent' ? 'bot' : r.kind === 'token' ? 'key-round' : 'user'} size="xs" /> {r.name}</td>
                      <td>{r.access.map(a => <div key={a.account}><code className="mono-text">{a.account}</code></div>)}</td>
                      <td>{r.owner ? t('Owner') : r.rules.map(id => <div key={id}><a href={href('/access-rules?rule=' + enc(id))}>{ruleName(t, id, ruleById.get(id))}</a></div>)}</td>
                    </tr>
                  ))}
                  {reachers.data.reachers.length === 0 && <tr><td colSpan={3} className="muted-text">{t('Nobody reaches it yet.')}</td></tr>}
                </tbody>
              </table>
            </Section>
          )}
          {detail.data?.ssh_config && (
            <Section title={t('Your own ssh')} actions={<button type="button" className="button btn-sm" onClick={() => void copyText(detail.data!.ssh_config!, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>}>
              <pre className="mono-block">{detail.data.ssh_config}</pre>
            </Section>
          )}
          {writer && (detail.data?.connector?.script || detail.data?.setup) && (
            <Section title={t('What the machine needs')} actions={<button type="button" className="button btn-sm" onClick={() => void copyText(detail.data!.connector?.script ?? detail.data!.setup!, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>}>
              <p className="muted-text">{t('Run as root on the machine: it trusts Beacon\'s certificate authority for its accounts alone.')}</p>
              <pre className="mono-block">{detail.data?.connector?.script ?? detail.data?.setup}</pre>
              {!detail.data?.connector && m && (
                <button type="button" className="button btn-sm" onClick={() => setSettingUp(true)}><Icon name="terminal" size="xs" /><span>{t('Set it up for me')}</span></button>
              )}
            </Section>
          )}
          <Section title={t('Settings history')} actions={!showHistory && <button type="button" className="button btn-sm" onClick={() => setShowHistory(true)}><Icon name="history" size="xs" /><span>{t('Show')}</span></button>}>
            {showHistory && history.data && (
              <ol className="history-list">
                {history.data.revisions.map(r => (
                  <li key={r.version}>
                    <strong>v{r.version}</strong> <span className="muted-text">{format.dateTime(r.time)} · {r.actor || '–'} · {r.action}</span>
                    <div className="muted-text">{(r.metadata.accounts?.map(a => a.name) ?? [r.metadata.user]).join(', ')}{r.metadata.critical ? ' · ' + t('Core') : ''}{r.metadata.gateway ? ' · ' + t('via {name}', { name: r.metadata.gateway }) : ''}{r.metadata.note ? ' · ' + r.metadata.note : ''}</div>
                    {writer && r.version !== history.data!.version && <button type="button" className="button btn-sm" onClick={() => void restore(r.version)}>{t('Restore')}</button>}
                  </li>
                ))}
              </ol>
            )}
          </Section>
        </>
      )}
      {settingUp && m && <SetupMachine name={m.name} onClose={() => setSettingUp(false)} />}
      {connecting && m && <ConnectWithClient machine={m.name} accounts={m.access.map(a => a.account)} onClose={() => setConnecting(false)} />}
      {discovering && m && <DiscoverAccounts name={m.name} canAdd={writer && me.kind === 'person'} onClose={() => setDiscovering(false)}
        onAdded={async () => { await Promise.all([detail.reload(), onChanged()]) }} />}
      {loginFor && m && <DeviceLogin name={m.name} account={loginFor} onClose={() => setLoginFor(null)} onSaved={async () => { setLoginFor(null); await Promise.all([detail.reload(), onChanged()]) }} />}
      {editing && m && <EditMachine machine={m} groups={groups} machines={machines} onClose={() => setEditing(false)} onSaved={async () => { setEditing(false); await Promise.all([detail.reload(), onChanged()]) }} />}
      {confirmDialog}
    </Drawer>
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

function GroupPicker({ groups, value, onChange }: { groups: MachineGroup[]; value: string[]; onChange: (v: string[]) => void }) {
  const { t } = useI18n()
  if (groups.length === 0) return <p className="muted-text">{t('No machine groups yet: add one beside the tree.')}</p>
  return (
    <ul className="member-list">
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
  if (err instanceof ApiError && err.code === 'machine.forbidden') return err.message
  if (err instanceof ApiError && err.code === 'machine.alias') return t('Another machine has this address or host key: one machine has one record.')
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
      <option value="">{t('None: Beacon connects to it itself')}</option>
      {candidates.map(m => <option key={m.name} value={m.name}>{m.connector ? t('{name} (behind NAT)', { name: m.name }) : m.name + ' · ' + m.address}</option>)}
    </select>
  )
}

function EditMachine({ machine, groups, machines, onClose, onSaved }: { machine: Machine; groups: MachineGroup[]; machines: Machine[]; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const me = useMe()
  const [gateway, setGateway] = useState(machine.gateway ?? '')
  const [note, setNote] = useState(machine.note ?? '')
  const [critical, setCritical] = useState(!!machine.critical)
  const [platform, setPlatform] = useState(machine.platform)
  const [accounts, setAccounts] = useState<MachineAccount[]>(machine.accounts)
  const [labels, setLabels] = useState<[string, string][]>(Object.entries(machine.labels))
  const [picked, setPicked] = useState<string[]>(machine.groups)
  const [databases, setDatabases] = useState<MachineDatabase[]>(machine.databases ?? [])
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const telnet = isTelnet(machine)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body: Record<string, unknown> = {
      note, platform, labels: Object.fromEntries(labels.filter(([k]) => k)), groups: picked, databases: databases.filter(d => d.port),
      if_version: machine.metadata_version,
    }
    if (critical !== !!machine.critical) body.critical = critical
    if (gateway !== (machine.gateway ?? '')) body.gateway = gateway
    const named = accounts.filter(a => a.name)
    if (!telnet && JSON.stringify(named) !== JSON.stringify(machine.accounts)) body.accounts = named
    if (telnet) delete body.databases
    try {
      await api.patch('/machines/' + enc(machine.name), body)
      toast(t('Machine {name} saved', { name: machine.name }))
      await onSaved()
    } catch (err) {
      setError(err instanceof ApiError && err.code === 'machine.changed' ? t('Someone changed this machine meanwhile; close and open it again.') : problemText(t, err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open wide title={t('Edit {name}', { name: machine.name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="edit-machine" className="button primary" disabled={busy}>{t('Save')}</button>
      </>}>
      <form id="edit-machine" className="ws-form" onSubmit={save}>
        <Field label={t('Note')} htmlFor="em-note"><input id="em-note" value={note} onChange={e => setNote(e.target.value)} /></Field>
        {!machine.connector && (
          <Field label={t('Gateway')} htmlFor="em-gateway"
            help={machine.gateway_for?.length
              ? t('Other machines go through this one, so it goes through no gateway itself.')
              : t('The machine Beacon reaches it through, at {address} in the gateway\'s network. Changing it changes the machine\'s route: what is open on the old route closes.', { address: machine.address })}>
            <GatewaySelect id="em-gateway" machines={machines} self={machine.name} value={gateway} disabled={!!machine.gateway_for?.length} onChange={setGateway} />
          </Field>
        )}
        {!telnet && (
          <Field label={t('Accounts')} help={t('The first is the default. Changing accounts takes a person; the machine must trust Beacon for each (see what the machine needs).')}>
            <AccountsEditor accounts={accounts} onChange={setAccounts} />
          </Field>
        )}
        <Field label={t('Machine groups')}><GroupPicker groups={groups} value={picked} onChange={setPicked} /></Field>
        <Field label={t('Labels')}><LabelsEditor labels={labels} onChange={setLabels} /></Field>
        {!telnet && (
          <Field label={t('Database ports')} help={t('Forwards through this machine to these ports, on any host, have their SQL statements recorded, unless the client uses TLS. With none listed, 5432 is read as PostgreSQL and 3306 as MySQL.')}>
            <DatabasesEditor databases={databases} onChange={setDatabases} />
          </Field>
        )}
        <Field label={t('Operating system')} htmlFor="em-platform">
          <select id="em-platform" value={platform} onChange={e => setPlatform(e.target.value)}><option value="linux">Linux</option><option value="other">{t('Other')}</option></select>
        </Field>
        {me.role === 'owner' && (
          <label className="check-line"><input type="checkbox" checked={critical} onChange={e => setCritical(e.target.checked)} /> {t('Core machine: only an owner changes it')}</label>
        )}
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Modal>
  )
}

function AddMachine({ groups, machines, onClose, onAdded }: { groups: MachineGroup[]; machines: Machine[]; onClose: () => void; onAdded: (name: string) => void | Promise<void> }) {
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
  const [picked, setPicked] = useState<string[]>([])
  const [platform, setPlatform] = useState('linux')
  const [critical, setCritical] = useState(false)
  const [note, setNote] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [setup, setSetup] = useState<{ name: string; script: string } | null>(null)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const named = accounts.filter(a => a.name)
      const added = await api.post<{ machine: Machine; setup?: string; connector?: { script: string } }>('/machines', {
        name: name.trim(), address: nat ? 'connector' : address.trim(), gateway: !nat && gateway ? gateway : undefined,
        protocol: telnet ? 'telnet' : undefined, user: telnet ? undefined : named[0]?.name, accounts: telnet ? undefined : named, platform: telnet ? 'other' : platform,
        labels: Object.fromEntries(labels.filter(([k]) => k)), groups: picked, critical, note, connector_key: nat ? connectorKey.trim() : undefined,
      })
      toast(t('Machine {name} added', { name: added.machine.name }))
      if (telnet) { // nothing to run on a Telnet device
        await onAdded(added.machine.name)
        return
      }
      setSetup({ name: added.machine.name, script: added.connector?.script ?? added.setup ?? '' })
    } catch (err) {
      setError(problemText(t, err))
    } finally {
      setBusy(false)
    }
  }
  if (setup) {
    return (
      <Drawer open wide title={t('Machine {name} added', { name: setup.name })} onClose={() => void onAdded(setup.name)}
        footer={<button type="button" className="button primary" onClick={() => void onAdded(setup.name)}>{t('Done')}</button>}>
        <p>{t('Run this as root on the machine: it trusts Beacon\'s certificate authority for the machine\'s accounts alone.')}</p>
        <pre className="mono-block">{setup.script}</pre>
        <button type="button" className="button" onClick={() => void copyText(setup.script, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
      </Drawer>
    )
  }
  return (
    <Drawer open wide title={t('Add machine')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="add-machine" className="button primary" disabled={busy || !name || (!nat && !address)}>{busy ? t('Adding…') : t('Add machine')}</button>
      </>}>
      <form id="add-machine" className="ws-form" onSubmit={save}>
        <Field label={t('Name')} htmlFor="am-name" help={t('Its host name: lower-case letters, digits and dashes.')}>
          <input id="am-name" value={name} autoFocus spellCheck={false} onChange={e => setName(e.target.value.toLowerCase())} />
        </Field>
        <Field label={t('Protocol')}>
          <div className="segmented-choice">
            <label><input type="radio" checked={!telnet} onChange={() => setTelnet(false)} /> SSH</label>
            <label><input type="radio" checked={telnet} onChange={() => setTelnet(true)} /> {t('Telnet, for a network device')}</label>
          </div>
        </Field>
        {telnet && <TelnetWarning />}
        {!telnet && (
          <Field label={t('How Beacon reaches it')}>
            <div className="segmented-choice">
              <label><input type="radio" checked={!nat} onChange={() => setNat(false)} /> {t('At an address')}</label>
              <label><input type="radio" checked={nat} onChange={() => setNat(true)} /> {t('Behind NAT: it connects out')}</label>
            </div>
          </Field>
        )}
        {nat
          ? <Field label={t('Key it connects out with')} htmlFor="am-key" help={t('The content of /etc/ssh/beacon_connect_key.pub on the machine; it can be set later.')}>
            <textarea id="am-key" className="mono-textarea" rows={2} value={connectorKey} onChange={e => setConnectorKey(e.target.value)} />
          </Field>
          : <>
            <Field label={t('Gateway')} htmlFor="am-gateway" help={telnet
              ? t('Recommended: a machine in the device\'s network that Beacon reaches over SSH opens the Telnet connection, so the plaintext stays in that network. Its sshd must let its default account forward TCP.')
              : t('For a machine in a network Beacon cannot reach: another machine there that Beacon reaches relays SSH to it, as ssh -J does. Its sshd must let its default account forward TCP.')}>
              <GatewaySelect id="am-gateway" machines={machines} value={gateway} onChange={setGateway} />
            </Field>
            <Field label={t('Address')} htmlFor="am-address" help={telnet
              ? (gateway
                ? t('Its address in the gateway\'s network: host or host:port, port 23 by default.')
                : t('host or host:port; port 23 by default. Beacon does not connect to add it: Check connection does.'))
              : gateway
                ? t('Its address in the gateway\'s network: host or host:port, port 22 by default. Beacon connects through the gateway once to pin its host key.')
                : t('host or host:port; port 22 by default. Beacon connects once to pin its host key.')}>
              <input id="am-address" value={address} spellCheck={false} placeholder={gateway ? '10.0.0.12' : telnet ? 'switch-1.example.com' : 'edge-1.example.com'} onChange={e => setAddress(e.target.value)} />
            </Field>
          </>}
        {!telnet && <Field label={t('Accounts')} help={t('The first is the default. An account other than beacon takes a person.')}><AccountsEditor accounts={accounts} onChange={setAccounts} /></Field>}
        <Field label={t('Machine groups')}><GroupPicker groups={groups} value={picked} onChange={setPicked} /></Field>
        <Field label={t('Labels')}><LabelsEditor labels={labels} onChange={setLabels} /></Field>
        {!telnet && (
          <Field label={t('Operating system')} htmlFor="am-platform">
            <select id="am-platform" value={platform} onChange={e => setPlatform(e.target.value)}><option value="linux">Linux</option><option value="other">{t('Other')}</option></select>
          </Field>
        )}
        <Field label={t('Note')} htmlFor="am-note"><input id="am-note" value={note} onChange={e => setNote(e.target.value)} /></Field>
        {me.role === 'owner' && <label className="check-line"><input type="checkbox" checked={critical} onChange={e => setCritical(e.target.checked)} /> {t('Core machine: only an owner changes it')}</label>}
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Drawer>
  )
}

type SetupAnswer = { machine: string; output: string; check?: Check }

// SetupMachine has Beacon set a machine up with a login on it given once, as JumpServer pushes accounts:
// it signs in with the login, checks the pinned host key, runs what the machine needs as root and checks
// SSH. Beacon keeps nothing of the login (POST /machines/{name}/setup).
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
        toast(refused.error ?? '', 'danger')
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
    <Modal open title={t('Users on {name}', { name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose}>{t('Close')}</button>
        {canAdd && <button type="button" className="button primary" disabled={busy || chosen.length === 0} onClick={() => void add()}>{t('Add the accounts chosen ({count})', { count: chosen.length })}</button>}
      </>}>
      <div className="page-stack">
        {found.error ? <p className="operation-error">{errorText(found.error)}</p> : !found.data ? <p className="muted-text">{t('Reading the users…')}</p> : (
          <>
            <p className="muted-text">
              {t('Read as {account} in a session on record, like any command run there; Beacon changes nothing on the machine.', { account: found.data.account })}{' '}
              <a href={href('/sessions/' + enc(found.data.session))}>{t('The session that read it')}</a>
            </p>
            {system > 0 && <label className="check-line"><input type="checkbox" checked={all} onChange={e => setAll(e.target.checked)} /> {t('Show system users ({count})', { count: system })}</label>}
            {shown.length === 0 ? <p className="muted-text">{t('No users but the system\'s own.')}</p> : (
              <ul className="account-list">
                {shown.map(u => {
                  // root is added by beacon machine on the host alone: the console offers it to nobody
                  const root = u.name === 'root' && !u.account
                  return (
                    <li key={u.name}>
                      <label className="check-line">
                        <input type="checkbox" disabled={!canAdd || u.account || root} checked={u.account || chosen.includes(u.name)}
                          onChange={e => setChosen(e.target.checked ? [...chosen, u.name] : chosen.filter(x => x !== u.name))} />
                        <code className="mono-text">{u.name}</code>
                      </label>
                      <span className="muted-text">UID {u.uid}{u.shell ? ' · ' + u.shell : ''}{u.home ? ' · ' + u.home : ''}</span>
                      <span className="account-actions">
                        {u.account && <Tag name={t('Already an account')} />}
                        {u.system && <Tag name={t('System user')} />}
                      </span>
                      {root && canAdd && <small className="field-help account-note">{onlyHost[0]}<code className="mono-text">beacon machine</code>{onlyHost[1]}</small>}
                    </li>
                  )
                })}
              </ul>
            )}
            <p className="field-help">{canAdd
              ? t('An account added needs no password: Beacon signs in with its certificates, and the machine\'s own sshd decides whom it lets in.')
              : t('Adding accounts takes a person who may change the machine.')}</p>
          </>
        )}
      </div>
    </Modal>
  )
}

// DeviceLogin gives Beacon the login of a Telnet device's account, or changes it: write-only, so the
// form starts empty and a field left empty keeps what Beacon keeps.
function DeviceLogin({ name, account, onClose, onSaved }: { name: string; account: MachineAccountView; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const kept = !!account.login_set
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [loginPrompt, setLoginPrompt] = useState(account.login_prompt ?? '')
  const [passwordPrompt, setPasswordPrompt] = useState(account.password_prompt ?? '')
  const [shellPrompt, setShellPrompt] = useState(account.shell_prompt ?? '')
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState('')
  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setProblem('')
    try {
      const body: Record<string, string> = { login_prompt: loginPrompt.trim(), password_prompt: passwordPrompt.trim(), shell_prompt: shellPrompt.trim() }
      if (!kept || username) body.username = username
      if (!kept || password) body.password = password
      await api.put('/machines/' + enc(name) + '/accounts/' + enc(account.name) + '/login', body)
      setPassword('')
      toast(t('Beacon keeps the login for {account}', { account: account.name }))
      await onSaved()
    } catch (err) {
      setProblem(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal open title={t('Login for {account} on {name}', { account: account.name, name })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={onClose}>{t('Cancel')}</button>
        <button type="submit" form="device-login" className="button primary" disabled={busy || (!kept && !username && !password)}>{t('Save')}</button>
      </>}>
      <form id="device-login" className="ws-form" onSubmit={e => void submit(e)}>
        <p className="muted-text">{t('Beacon keeps the device\'s user name and password sealed, types them at its prompts for whoever opens its shell or runs a command there, people and agents alike, and never shows them again: not here, not in a recording.')}</p>
        <Field label={t('Username')} htmlFor="dl-user" help={kept ? t('Leave a field empty to keep what Beacon keeps for it.') : t('Leave it empty for a device that asks for a password alone.')}>
          <input id="dl-user" value={username} autoComplete="off" spellCheck={false} onChange={e => setUsername(e.target.value)} />
        </Field>
        <Field label={t('Password')} htmlFor="dl-pw">
          <input id="dl-pw" type="password" autoComplete="new-password" value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
        <details open={!!(account.login_prompt || account.password_prompt || account.shell_prompt)}>
          <summary>{t('Device prompts')}</summary>
          <p className="muted-text">{t('Regular expressions matched against the line the device is printing; empty for the default shown.')}</p>
          <Field label={t('Login prompt')} htmlFor="dl-lp">
            <input id="dl-lp" className="mono" value={loginPrompt} spellCheck={false} placeholder={defaultPrompts.login} onChange={e => setLoginPrompt(e.target.value)} />
          </Field>
          <Field label={t('Password prompt')} htmlFor="dl-pp">
            <input id="dl-pp" className="mono" value={passwordPrompt} spellCheck={false} placeholder={defaultPrompts.password} onChange={e => setPasswordPrompt(e.target.value)} />
          </Field>
          <Field label={t('Shell prompt')} htmlFor="dl-sp">
            <input id="dl-sp" className="mono" value={shellPrompt} spellCheck={false} placeholder={defaultPrompts.shell} onChange={e => setShellPrompt(e.target.value)} />
          </Field>
        </details>
        {problem && <p className="operation-error">{problem}</p>}
      </form>
    </Modal>
  )
}

function SetupMachine({ name, onClose }: { name: string; onClose: () => void }) {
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
      setAnswer(await api.post<SetupAnswer>('/machines/' + enc(name) + '/setup', {
        username: username.trim(),
        password: method === 'password' ? password : undefined,
        private_key: method === 'key' ? key : undefined,
        passphrase: method === 'key' && passphrase ? passphrase : undefined,
        sudo_password: username.trim() !== 'root' && sudo ? sudo : undefined,
      }))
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
    <Modal open title={t('Set up {name}', { name })} onClose={onClose}
      footer={answer ? <button type="button" className="button primary" onClick={onClose}>{t('Done')}</button> : (
        <>
          <button type="button" className="button" onClick={onClose}>{t('Cancel')}</button>
          <button type="submit" form="machine-setup" className="button primary" disabled={busy || !username.trim() || (method === 'password' ? !password : !key.trim())}>
            {busy ? t('Setting up…') : t('Set up')}
          </button>
        </>
      )}>
      {answer ? (
        <div className="page-stack">
          {answer.output && <pre className="mono-block">{answer.output}</pre>}
          {answer.check && <CheckResult check={answer.check} />}
        </div>
      ) : (
        <form id="machine-setup" className="ws-form" onSubmit={e => void submit(e)}>
          <p className="muted-text">{t('Beacon signs in once with a login on the machine that may act as root, checks the host key it pinned, and runs the lines above as root. It keeps nothing of the login.')}</p>
          <Field label={t('Username')} htmlFor="setup-user" help={t('root, or an account that may use sudo.')}>
            <input id="setup-user" value={username} autoComplete="off" spellCheck={false} onChange={e => setUsername(e.target.value)} />
          </Field>
          <div className="segmented" role="radiogroup" aria-label={t('Sign in with')}>
            <button type="button" role="radio" aria-checked={method === 'password'} className={method === 'password' ? 'active' : ''} onClick={() => setMethod('password')}>{t('Password')}</button>
            <button type="button" role="radio" aria-checked={method === 'key'} className={method === 'key' ? 'active' : ''} onClick={() => setMethod('key')}>{t('Private key')}</button>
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
            <Field label={t('Sudo password')} htmlFor="setup-sudo" help={t('When sudo asks for a password other than the login\'s. Leave it empty if sudo asks for none, or for the login\'s.')}>
              <input id="setup-sudo" type="password" autoComplete="off" value={sudo} onChange={e => setSudo(e.target.value)} />
            </Field>
          )}
          {problem && <p className="operation-error">{problem}</p>}
        </form>
      )}
    </Modal>
  )
}
