// Databases: PostgreSQL, MySQL, SQL Server, MongoDB and Redis servers whose logins Beacon keeps, which
// people and agents use through Beacon without holding a password: here, with run_command, or with their
// own client through a port forwarded on the SSH channel. A table page; a row opens the database's drawer
// (?database=NAME): a statement (for MongoDB a command document, for Redis a command) to run and what it
// came to, the latest run on it, how to reach it with the engine's own client, its logins (write-only) and
// its form. Each connection is a session (machine database:NAME) and each statement a command record of
// kind sql.
import { useState } from 'react'
import type { FormEvent, KeyboardEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, setQuery, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { DataTable, Drawer, EmptyState, Field, PageHeader, copyText, toast, useConfirm } from '../../ui'
import type { Column } from '../../ui'
import { databaseText, enc, isTelnet } from './types'
import type { CommandRecord, Database, DatabaseAccount, DatabaseCheck, MachineGroup, MachineList, SQLResult } from './types'

type Translate = (key: string, vars?: Record<string, string | number>) => string
type Engine = Database['engine']
type TLSMode = Database['tls']
type AccountInput = { name: string; note?: string }

const tlsModes: TLSMode[] = ['off', 'require', 'verify']
const engines: Engine[] = ['postgres', 'mysql', 'sqlserver', 'mongodb', 'redis']

// enginePort is the port an engine listens on unless its address says, and localPort the local port the
// forward Beacon writes opens for it.
const enginePort: Record<Engine, string> = { postgres: '5432', mysql: '3306', sqlserver: '1433', mongodb: '27017', redis: '6379' }
const localPort: Record<Engine, string> = { postgres: '15432', mysql: '13306', sqlserver: '11433', mongodb: '17017', redis: '16379' }

// jsonReply reports whether an engine answers with a reply (as JSON) rather than rows.
const jsonReply = (e: Engine) => e === 'mongodb' || e === 'redis'

// labelsText writes labels as k=v, comma-separated, and labelsOf reads them back.
const labelsText = (l?: Record<string, string>) => Object.entries(l ?? {}).map(([k, v]) => k + '=' + v).join(', ')
function labelsOf(s: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const part of s.split(',')) {
    const [k, v] = part.split('=')
    if (k?.trim() && v?.trim()) out[k.trim()] = v.trim()
  }
  return out
}

// tlsText says in words how Beacon speaks to a database's server.
function tlsText(t: Translate, mode: TLSMode): string {
  return mode === 'verify' ? t('TLS, certificate checked') : mode === 'require' ? t('TLS, certificate not checked') : t('No TLS')
}

// clientCommand points the engine's own client at the local port a database's forward opens, signed in
// as account. It names no password Beacon reads: the SSH identity is the authentication, and Beacon
// signs in with the login it keeps. MongoDB's and Redis's clients name the account only when the reader
// may use several (named, with any password, which Beacon passes over).
function clientCommand(d: Database, account: string, named: boolean): string {
  const port = /-L\s+(\d+):/.exec(d.forward ?? '')?.[1] ?? localPort[d.engine]
  const db = d.default_database ?? ''
  switch (d.engine) {
    case 'mysql':
      return 'mysql -h 127.0.0.1 -P ' + port + ' -u ' + account + ' --ssl-mode=DISABLED' + (db ? ' ' + db : '')
    case 'sqlserver':
      return 'sqlcmd -S 127.0.0.1,' + port + ' -U ' + account + ' -P beacon -No' + (db ? ' -d ' + db : '')
    case 'mongodb':
      return named
        ? 'mongosh "mongodb://' + account + ':beacon@127.0.0.1:' + port + '/' + db + '?directConnection=true&authMechanism=PLAIN&authSource=%24external"'
        : 'mongosh "mongodb://127.0.0.1:' + port + '/' + db + '?directConnection=true"'
    case 'redis':
      return 'redis-cli -p ' + port + (named ? ' --user ' + account + ' --pass beacon' : '') + (db && db !== '0' ? ' -n ' + db : '')
  }
  return 'psql "host=127.0.0.1 port=' + port + ' user=' + account + (db ? ' dbname=' + db : '') + ' sslmode=disable"'
}

// clientNote says what the engine's own client needs that the others do not; '' for none.
function clientNote(t: Translate, engine: Engine, named: boolean): string {
  switch (engine) {
    case 'sqlserver':
      return t('sqlcmd needs a password: give any, and Beacon passes over it. -No lets sqlcmd go on without encryption, which the SSH channel gives.')
    case 'mongodb':
      return named ? t('PLAIN names the account, and its password, any, is passed over: mongosh with a user and no mechanism would speak SCRAM, which Beacon refuses.') : ''
    case 'redis':
      return named ? t('AUTH names the account, and its password, any, is passed over.') : ''
  }
  return ''
}

// resultText says what a statement recorded came to: its rows (MongoDB's documents), Redis's reply's
// type, or nothing known.
function resultText(t: Translate, number: (n: number) => string, engine: Engine, c: CommandRecord): string {
  if (c.reply) return c.reply
  if (c.rows === undefined) return '–'
  if (engine === 'mongodb') return c.rows === 1 ? t('1 document') : t('{count} documents', { count: number(c.rows) })
  return c.rows === 1 ? t('1 row') : t('{count} rows', { count: number(c.rows) })
}

// oneLine is a statement on one line, its whitespace folded.
const oneLine = (s: string) => s.replace(/\s+/g, ' ').trim()

export function DatabasesPage() {
  const { t } = useI18n()
  const me = useMe()
  const writer = useCan('machines:write') && me.kind === 'person'
  const list = useResource<{ databases: Database[] }>('/databases', { interval: 60_000 })
  const open = useQueryParam('database')
  const [adding, setAdding] = useState(false)
  const selected = list.data?.databases.find(d => d.name === open)

  const columns: Column<Database>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '20%', value: d => d.name + ' ' + (d.note ?? ''),
      render: d => (
        <span className="machine-name">
          <span className="machine-title"><strong title={d.name}>{d.name}</strong>{d.critical && <span className="pill-status warning">{t('Core')}</span>}</span>
          {d.note && <small title={d.note}>{d.note}</small>}
        </span>
      ),
    },
    { key: 'engine', header: t('Engine'), width: '110px', value: d => databaseText(d.engine) },
    {
      key: 'address', header: t('Address'), value: d => d.address + ' ' + (d.via ?? ''),
      render: d => <span><code className="mono-text cell-clip" title={d.address}>{d.address}</code>{d.via && <small className="muted-text"> {t('via {name}', { name: d.via })}</small>}</span>,
    },
    {
      key: 'tls', header: t('TLS'), width: '190px', phone: false, value: d => d.tls,
      render: d => <span className={'pill-status ' + (d.tls === 'verify' ? 'success' : d.tls === 'require' ? 'info' : 'neutral')}>{tlsText(t, d.tls)}</span>,
    },
    {
      key: 'accounts', header: t('Accounts'), value: d => d.accounts.map(a => a.name).join(' '),
      render: d => (
        <span className="tag-list">
          {d.accounts.map(a => (
            <span key={a.name} className={'pill-status ' + (a.login_set ? 'success' : 'neutral')} title={a.login_set ? t('Kept by Beacon') : t('Not kept')}>
              {a.login_set ? a.name : t('{account} (no login)', { account: a.name })}
            </span>
          ))}
        </span>
      ),
    },
    { key: 'use', header: t('You may use it'), width: '120px', value: d => (d.use ? 'yes' : 'no'), render: d => <span className={'pill-status ' + (d.use ? 'success' : 'neutral')}>{d.use ? t('Yes') : t('No')}</span> },
  ]

  return (
    <div className="page-stack">
      <PageHeader title={t('Databases')}
        subtitle={t('Beacon keeps each database\'s logins. People and agents use a database through Beacon, here, with run_command or with their own client, without holding its password, and every statement is recorded.')}
        actions={writer && <button type="button" className="button primary" onClick={() => setAdding(true)}><Icon name="plus" size="xs" /><span>{t('Add database')}</span></button>} />
      <DataTable label={t('Databases')} rows={list.data?.databases} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={d => d.name} urlState searchPlaceholder={t('Search databases')} onRowClick={d => setQuery({ database: d.name })} activeKey={open}
        empty={<EmptyState icon="database" title={t('No databases')}>{t('Add a database server (PostgreSQL, MySQL, SQL Server, MongoDB or Redis) with its accounts, then give Beacon the login of each. An access rule that selects it then lets people and agents use it.')}</EmptyState>} />
      {(adding || selected) && (
        <DatabaseDrawer key={selected?.name ?? 'new'} database={adding ? undefined : selected} editable={writer}
          onClose={() => { setAdding(false); setQuery({ database: null }) }}
          onChanged={() => list.reload()}
          onSaved={async d => { setAdding(false); await list.reload(); setQuery({ database: d?.name ?? null }) }} />
      )}
    </div>
  )
}

function DatabaseDrawer({ database, editable, onClose, onChanged, onSaved }: {
  database?: Database
  editable: boolean
  onClose: () => void
  onChanged: () => void | Promise<void>
  onSaved: (d?: Database) => void | Promise<void>
}) {
  const { t, format } = useI18n()
  const me = useMe()
  const owner = useCan('accounts:write') && me.kind === 'person'
  const reader = useCan('sessions:read|machines:ssh')
  const machines = useResource<MachineList>(editable ? '/machines' : null)
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const statements = useResource<{ commands: CommandRecord[]; total: number }>(database && reader ? '/commands' : null,
    { query: { machine: 'database:' + (database?.name ?? ''), kind: 'sql', limit: 20 }, interval: 30_000 })
  const [name, setName] = useState(database?.name ?? '')
  const [engine, setEngine] = useState<Engine>(database?.engine ?? 'postgres')
  const [address, setAddress] = useState(database?.address ?? '')
  const [via, setVia] = useState(database?.via ?? '')
  const [tls, setTLS] = useState<TLSMode>(database?.tls ?? 'off')
  const [ca, setCA] = useState(database?.ca ?? '')
  const [serverName, setServerName] = useState(database?.tls_server_name ?? '')
  const [defaultDB, setDefaultDB] = useState(database?.default_database ?? '')
  const [authSource, setAuthSource] = useState(database?.auth_source ?? '')
  const [accounts, setAccounts] = useState<AccountInput[]>(database?.accounts.map(a => ({ name: a.name, note: a.note })) ?? [{ name: '' }])
  const [labels, setLabels] = useState(labelsText(database?.labels))
  const [picked, setPicked] = useState<string[]>(database?.groups ?? [])
  const [critical, setCritical] = useState(database?.critical ?? false)
  const [note, setNote] = useState(database?.note ?? '')
  const [loginFor, setLoginFor] = useState('')
  const [checks, setChecks] = useState<Record<string, DatabaseCheck>>({})
  const [checking, setChecking] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [confirm, confirmDialog] = useConfirm()

  // The machines a database may be reached through: reached over SSH, behind no gateway.
  const vias = (machines.data?.machines ?? []).filter(m => !isTelnet(m) && !m.gateway).map(m => m.name)
  if (via && !vias.includes(via)) vias.unshift(via)
  // A change of route or TLS forgets every login the database keeps.
  const routeChanged = !!database && (address.trim() !== database.address || via !== (database.via ?? '') || tls !== database.tls
    || (tls === 'verify' ? ca.trim() : '') !== (database.ca ?? '') || serverName.trim() !== (database.tls_server_name ?? ''))
  const keepsLogins = !!database?.accounts.some(a => a.login_set)
  const usable = database?.accounts.filter(a => a.use) ?? []
  const setAccount = (i: number, a: AccountInput) => setAccounts(accounts.map((x, k) => (k === i ? a : x)))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const fields = {
      tls, ca: tls === 'verify' ? ca.trim() : '', tls_server_name: serverName.trim(), default_database: defaultDB.trim(),
      ...(engine === 'mongodb' ? { auth_source: authSource.trim() } : {}),
      accounts: accounts.filter(a => a.name).map(a => ({ name: a.name, note: a.note?.trim() || undefined })),
      labels: labelsOf(labels), groups: picked, note,
    }
    try {
      // A change sends the address and the machine only when they change: given, they are checked again
      // as a new route is (one on Beacon's own host is beacon's on the host to give).
      const saved = database
        ? await api.patch<Database>('/databases/' + enc(database.name), {
          ...fields, ...(address.trim() !== database.address ? { address: address.trim() } : {}), ...(via !== (database.via ?? '') ? { via } : {}),
          ...(critical !== !!database.critical ? { critical } : {}), if_version: database.version,
        })
        : await api.post<Database>('/databases', { name: name.trim(), engine, address: address.trim(), via, ...fields, critical })
      toast(database ? t('Database {name} saved', { name: saved.name }) : t('Database {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }

  function remove() {
    if (!database) return
    confirm({
      title: t('Remove the database {name}?', { name: database.name }),
      consequence: t('Beacon forgets its logins, and what is open on it closes. What was done on it stays on record.'),
      confirmLabel: t('Remove database'),
      run: async () => { await api.del('/databases/' + enc(database.name)); toast(t('Database {name} removed', { name: database.name })); await onSaved(undefined) },
    })
  }

  // check signs in as an account with the login Beacon keeps, and shows what it found under the account.
  async function check(account: string) {
    if (!database) return
    setChecking(account)
    try {
      const found = await api.post<DatabaseCheck>('/databases/' + enc(database.name) + '/accounts/' + enc(account) + '/check')
      setChecks(c => ({ ...c, [account]: found }))
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setChecking('')
    }
  }

  function forgetLogin(account: string) {
    if (!database) return
    confirm({
      title: t('Forget the login of {account} on {name}?', { account, name: database.name }),
      consequence: t('Beacon no longer signs in to the database as this account: nobody uses it through Beacon until its login is kept again.'),
      confirmLabel: t('Forget login'),
      run: async () => {
        await api.del('/databases/' + enc(database.name) + '/accounts/' + enc(account) + '/login')
        toast(t('Beacon keeps no login for {account} now', { account }))
        setChecks(c => { const next = { ...c }; delete next[account]; return next })
        await onChanged()
      },
    })
  }

  return (
    <Drawer open wide title={database ? database.name : t('Add database')}
      subtitle={database ? databaseText(database.engine) + ' · ' + t('Version {version}, updated {when}', { version: database.version, when: format.dateTime(database.updated || database.added) }) : undefined} onClose={onClose}
      footer={<>
        {database && editable && <button type="button" className="button danger drawer-foot-start" onClick={remove} disabled={busy}><Icon name="trash" size="xs" /><span>{t('Remove database')}</span></button>}
        <button type="button" className="button" onClick={onClose} disabled={busy}>{t('Cancel')}</button>
        {editable && <button type="submit" form="database-form" className="button primary" disabled={busy || !name.trim() || !address.trim()}>{database ? t('Save') : t('Add database')}</button>}
      </>}>
      {database?.use && <RunSQL database={database} editable={editable} onRan={() => void statements.reload()} />}
      {database && statements.data && (
        <section className="drawer-section">
          <header><h3>{t('What was run')}</h3><a href={href('/commands?kind=sql&machine=' + enc('database:' + database.name))}>{t('All its statements')}</a></header>
          {statements.data.commands.length === 0
            ? <p className="muted-text">{t('No statement has been run on it yet.')}</p>
            : (
              <div className="table-scroll sql-scroll">
                <table className="mini-table sql-statements">
                  <thead><tr><th>{t('When')}</th><th>{t('Who')}</th><th>{t('Statement')}</th><th>{t('Result')}</th><th>{t('Duration')}</th></tr></thead>
                  <tbody>
                    {statements.data.commands.map(c => (
                      <tr key={c.seq}>
                        <td className="nowrap"><time dateTime={c.time} title={format.dateTime(c.time)}>{format.relative(c.time)}</time></td>
                        <td className="nowrap">
                          <span className="subject"><Icon name={c.agent ? 'bot' : 'user'} size="xs" />{c.actor}</span>
                          {c.account && <small className="muted-text"> {t('as {account}', { account: c.account })}</small>}
                        </td>
                        <td className="sql-statement-cell"><a href={href('/sessions/' + enc(c.session))} title={c.command}><code className="mono-text">{oneLine(c.command)}</code></a></td>
                        <td className="sql-result-cell">{c.error
                          ? <span className="exit bad" title={c.error}>{c.error}</span>
                          : resultText(t, format.number, database.engine, c)}</td>
                        <td className="nowrap">{c.duration_ms === undefined && c.rows === undefined && !c.reply && !c.error ? '–' : milliseconds(format.number, c.duration_ms ?? 0)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
        </section>
      )}
      {database?.use && <OwnClient database={database} usable={usable} />}
      {database && (
        <section className="drawer-section">
          <header><h3>{t('Logins')}</h3></header>
          <p className="muted-text">{t('Beacon keeps each account\'s user name and password on the server sealed, signs in with them for whoever uses the database through Beacon, people and agents alike, and never shows them again.')}</p>
          <ul className="account-list">
            {database.accounts.map(a => {
              // Whoever may use the account, or keeps the logins, checks a login kept.
              const checkable = a.login_set && (editable || a.use)
              return (
                <li key={a.name}>
                  <code className="mono-text">{a.name}</code>
                  {a.login_set ? <span className="pill-status success">{t('Kept by Beacon')}</span> : <span className="pill-status neutral">{t('Not kept')}</span>}
                  {a.login_set && a.login_set_at && <small className="muted-text" title={format.dateTime(a.login_set_at)}>{t('Set by {who} {when}', { who: a.login_set_by ?? '–', when: format.relative(a.login_set_at) })}</small>}
                  {a.note && <span className="muted-text">{a.note}</span>}
                  {loginFor !== a.name && (editable || checkable) && (
                    <span className="account-actions">
                      {checkable && <button type="button" className="button btn-sm" disabled={!!checking} onClick={() => void check(a.name)}><Icon name="shield-check" size="xs" /><span>{checking === a.name ? t('Checking…') : t('Check')}</span></button>}
                      {editable && <button type="button" className="button btn-sm" onClick={() => setLoginFor(a.name)}><Icon name="key-round" size="xs" /><span>{a.login_set ? t('Change login') : t('Set login')}</span></button>}
                      {editable && a.login_set && <button type="button" className="button btn-sm" onClick={() => forgetLogin(a.name)}><Icon name="trash" size="xs" /><span>{t('Forget login')}</span></button>}
                    </span>
                  )}
                  {editable && loginFor === a.name && (
                    <LoginForm database={database} account={a} onCancel={() => setLoginFor('')}
                      onSaved={async () => { setLoginFor(''); await onChanged(); await check(a.name) }} />
                  )}
                  {loginFor !== a.name && checks[a.name] && <DatabaseCheckResult check={checks[a.name]} />}
                </li>
              )
            })}
          </ul>
        </section>
      )}
      <form id="database-form" className="ws-form" onSubmit={save}>
        <fieldset disabled={!editable}>
          {!database && <Field label={t('Name')} htmlFor="db-name"><input id="db-name" value={name} autoFocus maxLength={63} spellCheck={false} placeholder="orders" onChange={e => setName(e.target.value)} /></Field>}
          {!database && (
            <Field label={t('Engine')}>
              <div className="segmented-choice" role="radiogroup" aria-label={t('Engine')}>
                {engines.map(x => <label key={x}><input type="radio" name="db-engine" checked={engine === x} onChange={() => setEngine(x)} /> {databaseText(x)}</label>)}
              </div>
            </Field>
          )}
          <Field label={t('Address')} htmlFor="db-address" help={t('host:port, as Beacon, or the machine it goes through, reaches it. Without a port: {port}.', { port: enginePort[engine] })}>
            <input id="db-address" value={address} spellCheck={false} placeholder={'db.example.com:' + enginePort[engine]} onChange={e => setAddress(e.target.value)} />
          </Field>
          <Field label={t('Reached through')} htmlFor="db-via" help={t('A machine Beacon reaches over SSH, for a database in its network.')}>
            <select id="db-via" value={via} onChange={e => setVia(e.target.value)}>
              <option value="">{t('From Beacon\'s host')}</option>
              {vias.map(m => <option key={m} value={m}>{m}</option>)}
            </select>
          </Field>
          <Field label={t('TLS')} help={t('From Beacon to the server. Your own client speaks to Beacon inside SSH.')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('TLS')}>
              {tlsModes.map(m => <label key={m}><input type="radio" name="db-tls" checked={tls === m} onChange={() => setTLS(m)} /> {tlsText(t, m)}</label>)}
            </div>
          </Field>
          {tls === 'verify' && (
            <Field label={t('CA bundle')} htmlFor="db-ca" help={t('PEM. Empty: the system\'s roots.')}>
              <textarea id="db-ca" className="mono-textarea" rows={3} value={ca} spellCheck={false} placeholder="-----BEGIN CERTIFICATE-----" onChange={e => setCA(e.target.value)} />
            </Field>
          )}
          {tls !== 'off' && (
            <Field label={t('TLS server name')} htmlFor="db-sni" help={t('Empty: the host of its address.')}>
              <input id="db-sni" value={serverName} spellCheck={false} onChange={e => setServerName(e.target.value)} />
            </Field>
          )}
          {database && editable && (routeChanged && keepsLogins
            ? (
              <div className="check-result bad" role="note">
                <Icon name="circle-alert" size="xs" />
                <div className="check-result-body"><p>{t('A change of its address, of the machine it goes through or of TLS forgets every login it keeps: set them again after saving.')}</p></div>
              </div>
            )
            : <p className="muted-text">{t('A change of its address, of the machine it goes through or of TLS forgets every login it keeps: set them again after saving.')}</p>)}
          <Field label={t('Default database')} htmlFor="db-default" help={engine === 'redis'
            ? t('The database number a connection selects when the client names none: 0, 1, …')
            : engine === 'mongodb'
              ? t('The database commands run on when none is named; empty, admin.')
              : t('The database on the server a connection signs in to when the client names none.')}>
            <input id="db-default" value={defaultDB} spellCheck={false} maxLength={63} inputMode={engine === 'redis' ? 'numeric' : undefined} onChange={e => setDefaultDB(e.target.value)} />
          </Field>
          {engine === 'mongodb' && (
            <Field label={t('Auth source')} htmlFor="db-auth-source" help={t('The database its users are defined in. Empty: admin.')}>
              <input id="db-auth-source" value={authSource} spellCheck={false} maxLength={63} placeholder="admin" onChange={e => setAuthSource(e.target.value)} />
            </Field>
          )}
          <Field label={t('Accounts')} help={t('The names clients sign in as, and access rules name. Each one\'s login is set under Logins once the database is added; an account renamed loses its login.')}>
            <div className="row-editor">
              {accounts.map((a, i) => (
                <div key={i} className="row-editor-row">
                  <input aria-label={t('Account')} value={a.name} placeholder="app" maxLength={63} spellCheck={false} onChange={e => setAccount(i, { ...a, name: e.target.value.trim() })} />
                  <input aria-label={t('Note')} value={a.note ?? ''} placeholder={t('What it may do there')} maxLength={200} onChange={e => setAccount(i, { ...a, note: e.target.value })} />
                  <button type="button" className="button btn-sm icon-only" aria-label={t('Remove {name}', { name: a.name })} disabled={accounts.length === 1} onClick={() => setAccounts(accounts.filter((_, k) => k !== i))}><Icon name="x" size="xs" /></button>
                </div>
              ))}
              <button type="button" className="button btn-sm" onClick={() => setAccounts([...accounts, { name: '' }])}><Icon name="plus" size="xs" /><span>{t('Add account')}</span></button>
            </div>
          </Field>
          <Field label={t('Labels')} htmlFor="db-labels"><input id="db-labels" value={labels} spellCheck={false} placeholder="env=prod, region=eu" onChange={e => setLabels(e.target.value)} /></Field>
          <Field label={t('Machine groups')}>
            <ul className="member-list">
              {(groups.data?.groups ?? []).map(g => <li key={g.id}><label><input type="checkbox" checked={picked.includes(g.id)} onChange={e => setPicked(e.target.checked ? [...picked, g.id] : picked.filter(x => x !== g.id))} /> {g.path}</label></li>)}
              {groups.data?.groups.length === 0 && <li className="muted-text">{t('No machine groups')}</li>}
            </ul>
          </Field>
          <label className="check-line"><input type="checkbox" checked={critical} disabled={!owner} onChange={e => setCritical(e.target.checked)} /> {t('Core: only an owner changes it, or the mark')}</label>
          <Field label={t('Note')} htmlFor="db-note"><input id="db-note" value={note} maxLength={500} onChange={e => setNote(e.target.value)} /></Field>
        </fieldset>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {confirmDialog}
    </Drawer>
  )
}

// milliseconds writes a duration in milliseconds in the reader's language: under a millisecond, <1 ms.
function milliseconds(number: (n: number, options?: Intl.NumberFormatOptions) => string, ms: number): string {
  const unit: Intl.NumberFormatOptions = { style: 'unit', unit: 'millisecond', unitDisplay: 'narrow' }
  return ms < 1 ? '<' + number(1, unit) : number(ms, unit)
}

// DatabaseCheckResult says what checking an account's login found: that Beacon signed in, with the
// server's version, or why it could not, with what to put right and the problem in Beacon's and the
// server's words.
function DatabaseCheckResult({ check }: { check: DatabaseCheck }) {
  const { t, format } = useI18n()
  const engine = databaseText(check.engine)
  const ready = check.status === 'ready'
  const [title, text] = ({
    ready: [t('The login works'), check.server_version
      ? t('Beacon signed in as {account} and signed out at once: {engine} {version}.', { account: check.account, engine, version: check.server_version })
      : t('Beacon signed in as {account} and signed out at once.', { account: check.account })],
    no_login: [t('No login kept'), t('Beacon keeps no login for {account}: set one, then check it.', { account: check.account })],
    unreachable: [t('The server could not be reached'), check.via
      ? t('Beacon could not reach it through {machine}, or it did not answer in time.', { machine: check.via })
      : t('Beacon could not reach it from its own host, or it did not answer in time.')],
    tls_failed: [t('TLS to the server failed'), t('The server offers no TLS, or its certificate does not check against the database\'s TLS settings.')],
    login_refused: [t('The server refused the login'), t('Check the user name and the password, and that the default database exists, then set the login again.')],
    protocol_error: [t('The server does not speak {engine}', { engine }), t('Something answered at its address, but not as {engine} does: check the address and the engine.', { engine })],
  } satisfies Record<DatabaseCheck['status'], [string, string]>)[check.status] ?? [t('The check stopped at: {status}', { status: check.status }), '']
  return (
    <div className={'check-result account-check ' + (ready ? 'ok' : 'bad')} role="status">
      <Icon name={ready ? 'check-circle' : 'circle-alert'} size="xs" />
      <div className="check-result-body">
        <strong>{title}</strong>
        {text && <p>{text}</p>}
        {check.problem && check.status !== 'no_login' && <code className="check-problem">{check.problem}</code>}
        <small><code>{check.status}</code> · {format.dateTime(check.checked_at)} · {milliseconds(format.number, check.duration_ms)}</small>
      </div>
    </div>
  )
}

// OwnClient says how to reach a database with the reader's own client: the ssh command that forwards
// a local port to it on their own connection, and the client's command. Without the channel's public
// address Beacon cannot write the ssh command, and without an SSH key of theirs the reader cannot sign in
// to the channel: each is said, with where to put it right.
function OwnClient({ database, usable }: { database: Database; usable: DatabaseAccount[] }) {
  const { t } = useI18n()
  const me = useMe()
  const keys = useResource<{ keys: unknown[] }>(me.kind === 'person' && database.forward ? '/ssh-keys' : null)
  const kept = usable.filter(a => a.login_set)
  const account = (kept[0] ?? usable[0])?.name ?? database.accounts[0]?.name ?? ''
  const named = usable.length > 1 // MongoDB's and Redis's clients name an account only among several
  const note = clientNote(t, database.engine, named)
  return (
    <section className="drawer-section">
      <header><h3>{t('Use it with your own client')}</h3></header>
      {!database.forward
        ? <p className="muted-text">{t('Beacon has no public address for the SSH channel (Settings › SSH channel), so it cannot write the command that forwards a port to the database.')}</p>
        : (
          <>
            <p className="muted-text">{t('Forward a local port to it on your own SSH connection, then point your client at that port. No password is asked for: your SSH identity is the authentication, and Beacon signs in with the login it keeps.')}</p>
            {keys.data && keys.data.keys.length === 0 && (
              <p className="muted-text">{t('Your SSH connection needs an SSH key of yours first: add it under My account.')} <a href={href('/account')}>{t('My account')}</a></p>
            )}
            {[database.forward, clientCommand(database, account, named)].map(cmd => (
              <div key={cmd} className="row-editor-row">
                <pre className="mono-block" style={{ flex: 1 }}>{cmd}</pre>
                <button type="button" className="button btn-sm" onClick={() => void copyText(cmd, t('Copied'))}><Icon name="copy" size="xs" /><span>{t('Copy')}</span></button>
              </div>
            ))}
            {note && <p className="muted-text">{note}</p>}
            {kept.length > 1 && <p className="muted-text">{t('Any account you may use will do: {accounts}.', { accounts: kept.map(a => a.name).join(', ') })}</p>}
          </>
        )}
    </section>
  )
}

// What Run SQL asks for: as many rows as the API answers, which the console shows in a scrolled table.
const runRows = 1000

// runPlaceholder is a statement of the engine's to show in an empty Run panel.
const runPlaceholder: Record<Engine, string> = {
  postgres: 'SELECT 1', mysql: 'SELECT 1', sqlserver: 'SELECT @@VERSION', mongodb: '{"find": "orders", "filter": {"state": "open"}, "limit": 10}', redis: 'GET key',
}

// RunSQL runs one statement on a database as an account the reader may use, and shows what it came to:
// for MongoDB a command document and for Redis a command, their reply shown as JSON.
// An account Beacon keeps no login for cannot sign in, so it is offered but not chosen, and when none of
// the reader's has a login the panel says who sets one.
function RunSQL({ database, editable, onRan }: { database: Database; editable: boolean; onRan: () => void }) {
  const { t, format } = useI18n()
  const usable = database.accounts.filter(a => a.use)
  const kept = usable.filter(a => a.login_set)
  const [account, setAccount] = useState(kept.length === 1 ? kept[0].name : '')
  const [dbName, setDBName] = useState('')
  const [statement, setStatement] = useState('')
  const [result, setResult] = useState<SQLResult | null>(null)
  const [error, setError] = useState('')
  const [running, setRunning] = useState(false)
  const engine = database.engine
  const title = jsonReply(engine) ? t('Run a command') : t('Run SQL')

  if (kept.length === 0) {
    return (
      <section className="drawer-section">
        <header><h3>{title}</h3></header>
        <p className="muted-text">{editable
          ? t('Beacon keeps no login for the accounts you may use here yet. Set one under Logins, then run statements here.')
          : t('Beacon keeps no login for the accounts you may use here yet. Whoever manages databases sets one.')}</p>
      </section>
    )
  }

  // An account chosen, or the only one with a login: one set while the panel was open counts at once.
  const chosen = account || (kept.length === 1 ? kept[0].name : '')
  const shown = result?.rows?.length ?? 0
  const reply = result && result.reply !== undefined && jsonReply(engine) ? JSON.stringify(result.reply, null, 2) : ''
  async function run(e?: FormEvent) {
    e?.preventDefault()
    if (running || !statement.trim() || !chosen) return
    setRunning(true)
    setError('')
    try {
      setResult(await api.post<SQLResult>('/databases/' + enc(database.name) + '/run', {
        statement, account: chosen, rows: runRows, ...(dbName.trim() ? { database: dbName.trim() } : {}),
      }))
    } catch (err) {
      setResult(null)
      setError(errorText(err))
    } finally {
      setRunning(false)
      onRan()
    }
  }
  function keyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
      e.preventDefault()
      void run()
    }
  }

  return (
    <section className="drawer-section">
      <header><h3>{title}</h3></header>
      <p className="muted-text">{jsonReply(engine)
        ? t('Each run is a connection of its own, signed in with the login Beacon keeps. The command and what it came to are recorded.')
        : t('Each run is a connection of its own, signed in with the login Beacon keeps, so a transaction does not outlive its statement. The statement and what it returned are recorded.')}</p>
      <form className="ws-form" onSubmit={run}>
        <div className="field-pair">
          <Field label={t('Account')} htmlFor="db-run-account" help={kept.length < usable.length ? t('An account without a login signs in once Beacon keeps one.') : undefined}>
            <select id="db-run-account" value={chosen} onChange={e => setAccount(e.target.value)}>
              {kept.length !== 1 && <option value="">{t('Choose…')}</option>}
              {usable.map(a => <option key={a.name} value={a.name} disabled={!a.login_set}>{a.login_set ? a.name : t('{account} (no login)', { account: a.name })}</option>)}
            </select>
          </Field>
          <Field label={t('Database')} htmlFor="db-run-name" help={t('Empty: its default.')}>
            <input id="db-run-name" value={dbName} spellCheck={false} placeholder={database.default_database || (engine === 'mongodb' ? 'admin' : engine === 'redis' ? '0' : '')} onChange={e => setDBName(e.target.value)} />
          </Field>
        </div>
        <Field label={engine === 'mongodb' ? t('Command document') : engine === 'redis' ? t('Command') : t('Statement')} htmlFor="db-run-statement"
          help={engine === 'mongodb'
            ? t('A command as JSON, its first key the command\'s name; Extended JSON\'s $oid and $date are read. Ctrl+Enter or ⌘+Enter runs it.')
            : engine === 'redis'
              ? t('One command, as redis-cli reads one. Ctrl+Enter or ⌘+Enter runs it.')
              : t('One statement. Ctrl+Enter or ⌘+Enter runs it.')}>
          <textarea id="db-run-statement" className="mono-textarea" rows={engine === 'redis' ? 2 : 5} value={statement} spellCheck={false} placeholder={runPlaceholder[engine]}
            onChange={e => setStatement(e.target.value)} onKeyDown={keyDown} />
        </Field>
        <div className="form-actions">
          <button type="submit" className="button primary" disabled={running || !statement.trim() || !chosen}><Icon name="play" size="xs" /><span>{running ? t('Running…') : t('Run')}</span></button>
        </div>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
      {result && (
        <div className="ws-form" role="status">
          {result.error && (
            <p className="operation-error" role="alert" style={{ whiteSpace: 'pre-wrap' }}>
              <code className="mono-text">{result.error.code}{result.error.state && result.error.state !== result.error.code ? ' (' + result.error.state + ')' : ''}</code> {result.error.message}
            </p>
          )}
          {result.timed_out
            ? <p className="operation-error">{t('The statement did not end in time, and Beacon closed its connection. Whether it took effect is the database\'s to say: a transaction is rolled back when its connection closes.')}</p>
            : result.note && <p className="operation-error">{result.note}</p>}
          {reply && <pre className="mono-block sql-reply">{reply}</pre>}
          {!!result.columns?.length && (
            <div className="table-scroll sql-result">
              <table className="mini-table">
                <thead><tr>{result.columns.map((c, i) => <th key={i} title={c.type}>{c.name}</th>)}</tr></thead>
                <tbody>
                  {(result.rows ?? []).map((row, i) => (
                    <tr key={i}>
                      {row.map((v, k) => <td key={k}>{v === null ? <em className="muted-text">NULL</em> : <span className="mono-text sql-value">{v}</span>}</td>)}
                    </tr>
                  ))}
                  {shown === 0 && <tr><td colSpan={result.columns.length} className="muted-text">{t('No rows')}</td></tr>}
                </tbody>
              </table>
            </div>
          )}
          <p className="muted-text">
            {engine === 'redis'
              ? result.reply_type ?? '–'
              : engine === 'mongodb'
                ? (result.row_count === 1 ? t('1 document') : t('{count} documents', { count: format.number(result.row_count) }))
                : result.tag || (result.row_count === 1 ? t('1 row') : t('{count} rows', { count: format.number(result.row_count) }))}
            {' · '}{milliseconds(format.number, result.duration_ms)}
            {result.database_name && <>{' · '}{t('in {database} as {user}', { database: result.database_name, user: result.account })}</>}
            {' · '}<a href={href('/sessions/' + enc(result.session))}>{t('Session')}</a>
          </p>
          {result.truncated && jsonReply(engine) && (
            <p className="muted-text">{t('The reply is cut to what the answer holds: narrow the command for the rest.')}</p>
          )}
          {result.truncated && !jsonReply(engine) && (
            <p className="muted-text">
              {t('Showing the first {shown} of {count} rows. The whole result is the statement\'s output, on its session\'s page.', { shown: format.number(shown), count: format.number(result.row_count) })}
              {' '}<a href={href('/sessions/' + enc(result.session))}>{t('Open the session')}</a>
            </p>
          )}
        </div>
      )}
    </section>
  )
}

// LoginForm gives Beacon the login of a database's account, or changes it: write-only, so the form starts
// empty and, for a login kept, a field left empty keeps what Beacon keeps.
function LoginForm({ database, account, onCancel, onSaved }: { database: Database; account: DatabaseAccount; onCancel: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const kept = account.login_set
  // Redis's own user for a server with requirepass alone is default; an ACL user is named instead
  const [user, setUser] = useState(kept ? '' : database.engine === 'redis' ? 'default' : account.name)
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const body: { user?: string; password?: string } = {}
      if (!kept || user.trim()) body.user = user.trim()
      if (!kept || password) body.password = password
      await api.put<Database>('/databases/' + enc(database.name) + '/accounts/' + enc(account.name) + '/login', body)
      setPassword('')
      toast(t('Beacon keeps the login for {account}', { account: account.name }))
      await onSaved()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const id = 'dbl-' + account.name
  return (
    <form className="ws-form" style={{ flexBasis: '100%' }} onSubmit={save}>
      <div className="field-pair">
        <Field label={t('Username')} htmlFor={id + '-user'} help={kept ? t('Leave a field empty to keep what Beacon keeps for it.') : database.engine === 'redis' ? t('The user name on the server: default for a Redis with a password alone (requirepass), or an ACL user.') : t('The user name on the database server.')}>
          <input id={id + '-user'} value={user} autoFocus autoComplete="off" spellCheck={false} onChange={e => setUser(e.target.value)} />
        </Field>
        <Field label={t('Password')} htmlFor={id + '-password'}>
          <input id={id + '-password'} type="password" autoComplete="off" value={password} onChange={e => setPassword(e.target.value)} />
        </Field>
      </div>
      {error && <p className="operation-error" role="alert">{error}</p>}
      <div className="form-actions">
        <button type="button" className="button btn-sm" onClick={onCancel} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" className="button btn-sm primary" disabled={busy || (!kept && !user.trim())}>{t('Save')}</button>
      </div>
    </form>
  )
}
