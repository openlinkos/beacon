// Databases: PostgreSQL, MySQL, SQL Server, MongoDB and Redis servers whose logins Beacon keeps, which people and
// agents use through Beacon without holding a password: here, with run_command, or with their own client through a
// port forwarded on the SSH channel. The list says how each was at its last check and who may use it; a row opens
// the database's page (/databases/NAME): what it is, its accounts with their logins (write-only), a statement (for
// MongoDB a command document, for Redis a command) to run with what it came to, what was run on it, its sessions
// and who may use it. Each connection is a session (machine database:NAME) and each statement a command record of
// kind sql. Adding, editing, an account, a login and one's own client are dialogs.
import { useEffect, useId, useState } from 'react'
import type { FormEvent, KeyboardEvent } from 'react'
import { Icon } from '../../icons'
import { api, errorText, useResource } from '../../lib/api'
import { msg, useI18n } from '../../lib/i18n'
import { openRow, shut } from '../../lib/panels'
import { href, Link, navigate, useQueryParam } from '../../lib/router'
import { useCan, useMe } from '../../lib/session'
import { Card, copyText, DataTable, Dialog, EmptyState, Field, FormProblem, Mark, Menu, ObjectPage, PageHeader, SkeletonRows, Tag, toast, useConfirm, useDraft, useOpen, Who } from '../../ui'
import type { Column, Labels, MenuItem } from '../../ui'
import { typeMarks } from '../monitoring/shared'
import { placeAddress } from '../platform/entries'
import { VaultSource, linkError, useVaultSource } from '../vault/link'
import { AuthorisedNames, AuthorisedUsers, useAuthorised } from './authorised'
import type { Authorised } from './authorised'
import { useLoginChecks } from './last-check'
import type { LastCheck } from './last-check'
import { LoginKept } from './login'
import { GroupPicker } from './machines'
import { CommandTable } from './records'
import { SessionPage, SessionTable } from './sessions'
import { databaseText, enc, isTelnet, labelsOf, labelsText, milliseconds } from './types'
import type { Database, DatabaseAccount, DatabaseCheck, MachineGroup, MachineList, SQLResult } from './types'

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
      return t('Any password will do, and -No is safe inside the encrypted SSH channel.')
    case 'mongodb':
      return named ? t('Any password will do, but keep authMechanism=PLAIN, as SCRAM is refused.') : ''
    case 'redis':
      return named ? t('Any password will do.') : ''
  }
  return ''
}

// An outcome of a login's check in a word or two.
const checkWords: Record<string, string> = {
  ready: msg('Ready'), no_login: msg('No login'), unreachable: msg('Unreachable'), tls_failed: msg('TLS failed'), login_refused: msg('Login failed'), protocol_error: msg('Protocol error'),
}

const EngineMark = ({ engine, size }: { engine: Engine; size: 'sm' | 'lg' }) => <Mark icon={typeMarks[engine].icon} size={size} quiet={size === 'sm'} />

type Checks = (d: Database, account: DatabaseAccount) => LastCheck | undefined

export function DatabasesPage({ selected, session }: { selected?: string; session?: string }) {
  const { t } = useI18n()
  const me = useMe()
  const manage = useCan('machines:write')
  const writer = manage && me.kind === 'person'
  const list = useResource<{ databases: Database[] }>('/databases', { interval: 60_000 })
  const checks = useLoginChecks()
  const authorised = useAuthorised('database')
  const [adding, add, closeAdd] = useOpen()
  const asked = useQueryParam('database') // an older link
  useEffect(() => { if (asked && !selected) navigate(href('/databases/' + enc(asked)), true) }, [asked, selected])

  // a check made before the login was last set says nothing of the login kept now
  const lastOf: Checks = (d, a) => { const x = checks.last.get(d.name + '/' + a.name); return x && a.login_set && x.at >= (a.login_set_at ?? '') ? x : undefined }
  const columns: Column<Database>[] = [
    {
      key: 'name', header: t('Name'), primary: true, width: '24%', value: d => d.name + ' ' + (d.note ?? ''),
      render: d => (
        <span className="marked-name">
          <EngineMark engine={d.engine} size="sm" />
          <span className="machine-name">
            <span className="machine-title"><strong title={d.name}>{d.name}</strong>{d.critical && <Tag name={t('Core')} />}</span>
            {d.note && <small title={d.note}>{d.note}</small>}
          </span>
        </span>
      ),
    },
    { key: 'engine', header: t('Engine'), width: '120px', value: d => databaseText(d.engine) },
    { key: 'state', header: t('Last check'), width: '170px', value: d => worst(d, lastOf)?.status ?? '', render: d => <DatabaseState d={d} last={worst(d, lastOf)} when /> },
    {
      key: 'address', header: t('Address'), value: d => d.address + ' ' + (d.via ?? ''),
      render: d => <span className="nowrap"><code className="mono-text cell-clip" title={d.address}>{d.address}</code>{d.via && <small className="muted-text"> {t('via {name}', { name: d.via })}</small>}</span>,
    },
    {
      key: 'accounts', header: t('Accounts'), value: d => d.accounts.map(a => a.name).join(' '),
      render: d => <span className="cell-clip" title={d.accounts.map(a => a.name).join(', ')}>{d.accounts.slice(0, 3).map(a => a.name).join(', ')}{d.accounts.length > 3 && ' +' + (d.accounts.length - 3)}</span>,
    },
    ...(authorised ? [{ key: 'users', header: t('Authorised users'), width: '20%', phone: false, value: d => authorised(d).map(a => a.subject.name ?? '').join(' '), render: d => <AuthorisedNames of={authorised(d)} /> } as Column<Database>] : []),
  ]
  const database = list.data?.databases.find(d => d.name === selected)
  const addDatabase = writer && <button type="button" className="button primary" aria-expanded={adding !== null} onClick={() => add()}><Icon name="plus" size="xs" /><span>{t('Add database')}</span></button>
  return (
    <div className="page-stack">
      <PageHeader title={t('Databases')} actions={addDatabase} />
      <DataTable label={t('Databases')} rows={list.data?.databases?.filter(d => manage || d.use)} loading={list.loading} error={list.error && errorText(list.error)} columns={columns}
        rowKey={d => d.name} urlState searchPlaceholder={t('Search databases')} onRowClick={d => navigate(href('/databases/' + enc(d.name)))} activeKey={selected}
        empty={<EmptyState icon="database" title={t('No databases')} action={addDatabase} />} />
      {selected && (
        <DatabasePage key={selected} name={selected} database={database} missing={!!list.data && !database} writer={writer} lastOf={lastOf} authorised={database && authorised?.(database)}
          onClose={() => navigate(href('/databases'))} onChanged={async () => { await list.reload() }} onChecked={checks.reload} />
      )}
      {selected && session && <SessionPage key={session} id={session} back={selected} onClose={() => navigate(href('/databases/' + enc(selected)))} />}
      {adding && <DatabaseForm onClose={closeAdd} onSaved={async d => {
        await list.reload()
        closeAdd()
        openRow('open', () => navigate(href('/databases/' + enc(d.name)) + '?tab=accounts')) // its logins are what is left to give
      }} />}
    </div>
  )
}

// worst is the check that says most of a database: one that failed before one that did not.
function worst(d: Database, lastOf: Checks): LastCheck | undefined {
  const all = d.accounts.map(a => lastOf(d, a)).filter(x => x !== undefined)
  return all.find(x => x.status !== 'ready') ?? all[0]
}

function DatabaseState({ d, last, when }: { d: Database; last?: LastCheck; when?: boolean }) {
  const { t } = useI18n()
  if (!d.accounts.some(a => a.login_set)) return <span className="pill-status warning">{t('No login')}</span>
  return last ? <CheckState last={last} when={when} /> : <span className="muted-text">{t('Not checked')}</span>
}

function CheckState({ last, when }: { last: LastCheck; when?: boolean }) {
  const { t, format } = useI18n()
  return (
    <span className="last-check">
      <span className={'pill-status ' + (last.status === 'ready' ? 'success' : 'danger')} title={format.dateTime(last.at)}>{t(checkWords[last.status] ?? 'Failed')}</span>
      {when && <small>{format.relative(last.at)}</small>}
    </span>
  )
}

// ---- a database's page

function DatabasePage({ name, database: d, missing, writer, lastOf, authorised, onClose, onChanged, onChecked }: {
  name: string
  database?: Database
  missing: boolean
  writer: boolean
  lastOf: Checks
  authorised?: Authorised[]
  onClose: () => void
  onChanged: () => Promise<void>
  onChecked: () => Promise<void>
}) {
  const { t } = useI18n()
  const records = useCan('sessions:read|machines:ssh')
  // what is open over it: its settings (edit), one's own client (client), an account ('account:' and its name, none
  // for a new one) or the login of one ('login:' and the account)
  const [form, toggleForm, closeForm] = useOpen<string>()
  const [failed, setFailed] = useState<DatabaseCheck[]>([]) // what the last check made here found wrong
  const [checking, setChecking] = useState<string | null>(null) // the account being checked, '*' each
  const [draft, setDraft] = useState<Draft>({ account: '', name: '', statement: '' }) // what was typed stays while another tab is shown
  const [confirm, confirmDialog] = useConfirm()
  if (missing) {
    return <ObjectPage title={name} onClose={onClose}><EmptyState icon="search" title={t('No database called {name}', { name })} /></ObjectPage>
  }
  const path = '/databases/' + enc(name)
  // Whoever may use an account, or keeps the logins, checks a login kept.
  const checkable = d?.accounts.filter(a => a.login_set && (writer || a.use)) ?? []

  // check signs in as each of the accounts with the login Beacon keeps, and shows what went wrong.
  async function check(accounts: string[], one = '*') {
    setChecking(one)
    const wrong: DatabaseCheck[] = []
    try {
      for (const a of accounts) {
        const found = await api.post<DatabaseCheck>(path + '/accounts/' + enc(a) + '/check')
        if (found.status !== 'ready') wrong.push(found)
      }
      if (wrong.length === 0) toast(t('The login works'))
      setFailed(wrong)
      await onChecked()
    } catch (err) {
      toast(errorText(err), 'danger')
    } finally {
      setChecking(null)
    }
  }
  const remove = () => confirm({
    title: t('Remove the database {name}?', { name }),
    consequence: t('Its logins are deleted and its open sessions close at once.'),
    confirmLabel: t('Remove database'),
    run: async () => {
      await api.del(path)
      toast(t('Database {name} removed', { name }))
      await onChanged()
      onClose()
    },
  })
  const saved = async () => { await onChanged(); closeForm() }
  const login = form?.startsWith('login:') ? d?.accounts.find(a => a.name === form.slice(6)) : undefined
  return (
    <ObjectPage title={name} at={path} mark={d && <EngineMark engine={d.engine} size="lg" />} onClose={onClose}
      status={d && <>{d.critical && <span title={t('Core: only an owner changes it')}><Tag name={t('Core')} /></span>}<DatabaseState d={d} last={worst(d, lastOf)} /></>}
      meta={d && <><span>{databaseText(d.engine)}</span>{d.note && <span>{d.note}</span>}</>}
      menu={writer && d ? [{ label: t('Remove'), icon: 'trash', danger: true, onSelect: remove }] : undefined}
      actions={d && <>
        {checkable.length > 0 && <button type="button" className="button" disabled={checking !== null} onClick={() => void check(checkable.map(a => a.name))}><Icon name="shield-check" size="xs" /><span>{checking === '*' ? t('Checking…') : t('Check connection')}</span></button>}
        {d.use && <button type="button" className="button" aria-expanded={form === 'client'} onClick={() => toggleForm('client')}><Icon name="terminal" size="xs" /><span>{t('Local client')}</span></button>}
        {writer && <button type="button" className="button" aria-expanded={form === 'edit'} onClick={() => toggleForm('edit')}><Icon name="edit" size="xs" /><span>{t('Edit')}</span></button>}
      </>}
      tabs={d && [
        { key: 'basic', label: t('Basic'), render: () => <Basic d={d} /> },
        { key: 'accounts', label: t('Accounts'), count: d.accounts.length, render: () => <Accounts d={d} editable={writer} lastOf={lastOf} checking={checking} onCheck={a => void check([a], a)} onForm={toggleForm} onChanged={onChanged} /> },
        { key: 'query', label: t('Query'), hidden: !d.use, render: () => <Query d={d} editable={writer} draft={draft} onDraft={setDraft} /> },
        { key: 'users', label: t('Authorised users'), count: authorised?.length, hidden: !authorised, render: () => <AuthorisedUsers of={authorised!} accounts /> },
        { key: 'sessions', label: t('Sessions'), hidden: !records, render: () => <SessionTable machine={'database:' + name} from={path} /> },
        { key: 'commands', label: t('Command records'), hidden: !records, render: () => <CommandTable machine={'database:' + name} from={path} /> },
      ]}>
      {!d && <SkeletonRows rows={4} />}
      {failed.map(c => <DatabaseCheckResult key={c.check_id} check={c} />)}
      {form === 'client' && d && <OwnClient database={d} onClose={closeForm} />}
      {form === 'edit' && d && <DatabaseForm database={d} onClose={closeForm} onSaved={saved} />}
      {form?.startsWith('account:') && d && <AccountForm key={form} database={d} account={d.accounts.find(a => a.name === form.slice(8))} onClose={closeForm} onSaved={saved} />}
      {login && d && <LoginForm key={form} database={d} account={login} onClose={closeForm} onSaved={async () => { await saved(); await check([login.name], login.name) }} />}
      {confirmDialog}
    </ObjectPage>
  )
}

function Basic({ d }: { d: Database }) {
  const { t, format } = useI18n()
  const groups = useResource<{ groups: MachineGroup[] }>(d.groups?.length ? '/machine-groups' : null)
  const labels = Object.entries(d.labels ?? {})
  return (
    <Card>
      <dl className="facts">
        <div><dt>{t('Address')}</dt><dd className="fact-mono">{d.address}</dd></div>
        <div><dt>{t('Route')}</dt><dd>{d.via ? <Link href={href('/machines/' + enc(d.via))}>{t('via {name}', { name: d.via })}</Link> : t('Direct')}</dd></div>
        <div><dt>{t('TLS')}</dt><dd>{tlsText(t, d.tls)}</dd></div>
        {d.tls_server_name && <div><dt>{t('TLS server name')}</dt><dd className="fact-mono">{d.tls_server_name}</dd></div>}
        {d.default_database && <div><dt>{t('Default database')}</dt><dd className="fact-mono">{d.default_database}</dd></div>}
        {d.auth_source && <div><dt>{t('Auth source')}</dt><dd className="fact-mono">{d.auth_source}</dd></div>}
        {!!d.groups?.length && <div><dt>{t('Machine groups')}</dt><dd className="tag-list">{d.groups.map(g => <Tag key={g} name={groups.data?.groups.find(x => x.id === g)?.path ?? g} />)}</dd></div>}
        {labels.length > 0 && <div><dt>{t('Labels')}</dt><dd className="tag-list">{labels.map(([k, v]) => <Tag key={k} name={k} value={v} />)}</dd></div>}
        <div><dt>{t('Added')}</dt><dd>{format.dateTime(d.added)}</dd></div>
        {d.added_by && <div><dt>{t('Creator')}</dt><dd><Who name={d.added_by} /></dd></div>}
        {d.updated && d.version > 1 && <div><dt>{t('Updated')}</dt><dd>{format.dateTime(d.updated)}</dd></div>}
      </dl>
    </Card>
  )
}

// saveAccounts writes a database's accounts, unless someone changed the database meanwhile. An account that keeps
// its name keeps its login.
async function saveAccounts(d: Database, accounts: AccountInput[], version = d.version) {
  await api.patch('/databases/' + enc(d.name), { accounts: accounts.map(a => ({ name: a.name, note: a.note?.trim() || undefined })), if_version: version })
}

// Accounts lists a database's accounts: whether Beacon keeps the login of each, and how it was when last checked.
function Accounts({ d, editable, lastOf, checking, onCheck, onForm, onChanged }: {
  d: Database
  editable: boolean
  lastOf: Checks
  checking: string | null
  onCheck: (account: string) => void
  onForm: (form: string) => void
  onChanged: () => Promise<void>
}) {
  const { t } = useI18n()
  const [confirm, confirmDialog] = useConfirm()
  const forget = (account: string) => confirm({
    title: t('Forget the login of {account} on {name}?', { account, name: d.name }),
    consequence: t('Nobody can use this account until its login is set again.'),
    confirmLabel: t('Forget login'),
    run: async () => {
      await api.del('/databases/' + enc(d.name) + '/accounts/' + enc(account) + '/login')
      toast(t('Beacon keeps no login for {account} now', { account }))
      await onChanged()
    },
  })
  const remove = (a: DatabaseAccount) => confirm({
    title: t('Remove the account {account} of {name}?', { account: a.name, name: d.name }),
    consequence: t('Its login is deleted. The account on the server itself stays.'),
    confirmLabel: t('Remove account'),
    run: async () => {
      await saveAccounts(d, d.accounts.filter(x => x !== a))
      toast(t('{name} removed', { name: a.name }))
      await onChanged()
    },
  })
  const columns: Column<DatabaseAccount>[] = [
    { key: 'name', header: t('Account'), primary: true, width: '20%', render: a => <strong>{a.name}</strong> },
    { key: 'note', header: t('Note'), render: a => a.note ? <span className="cell-clip" title={a.note}>{a.note}</span> : null },
    {
      key: 'login', header: t('Login'), value: a => (a.login_set ? a.login_set_at : ''),
      render: a => <LoginKept login={a} />,
    },
    {
      key: 'state', header: t('Last check'), width: '180px', value: a => lastOf(d, a)?.status ?? '',
      render: a => {
        const last = lastOf(d, a)
        return checking === a.name || checking === '*' && a.login_set ? <span className="pill-status neutral">{t('Checking…')}</span>
          : last ? <CheckState last={last} when /> : <span className="muted-text">{t('Not checked')}</span>
      },
    },
    {
      key: 'actions', header: '', align: 'end', width: '150px', sortable: false, searchable: false, className: 'row-does',
      render: a => {
        const items: MenuItem[] = []
        if (editable) {
          if (a.login_set) items.push({ label: t('Change login'), icon: 'key-round', onSelect: () => onForm('login:' + a.name) })
          items.push({ label: t('Edit'), icon: 'edit', onSelect: () => onForm('account:' + a.name) })
          if (a.login_set) items.push({ label: t('Forget login'), icon: 'x', danger: true, onSelect: () => forget(a.name) })
          if (d.accounts.length > 1) items.push({ label: t('Remove'), icon: 'trash', danger: true, onSelect: () => remove(a) })
        }
        return <>
          {editable && !a.login_set && <button type="button" className="button btn-sm" onClick={() => onForm('login:' + a.name)}>{t('Set login')}</button>}
          {a.login_set && (editable || a.use) && <button type="button" className="button btn-sm" disabled={checking !== null} onClick={() => onCheck(a.name)}>{t('Check connection')}</button>}
          {items.length > 0 && <Menu label={t('Actions for {name}', { name: a.name })} items={items} />}
        </>
      },
    },
  ]
  return (
    <>
      <DataTable label={t('Accounts')} rows={d.accounts} columns={columns} rowKey={a => a.name} pageSize={0} search={false}
        actions={editable && <button type="button" className="button" onClick={() => onForm('account:')}><Icon name="plus" size="xs" /><span>{t('Add account')}</span></button>} />
      {confirmDialog}
    </>
  )
}

// AccountForm adds an account to a database, or changes one.
function AccountForm({ database, account, onClose, onSaved }: { database: Database; account?: DatabaseAccount; onClose: () => void; onSaved: () => Promise<void> }) {
  const { t } = useI18n()
  const draft = useDraft({ name: account?.name ?? '', note: account?.note ?? '' }, database.version)
  const { value: { name, note }, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await draft.save((_, version) => saveAccounts(database, account ? database.accounts.map(a => (a.name === account.name ? { name, note } : a)) : [...database.accounts, { name, note }], version))
      toast(t('{name} saved', { name }))
      await onSaved()
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={account ? t('Edit {name}', { name: account.name }) : t('Add account')} subtitle={database.name} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="db-account" className="button primary" disabled={busy || !name}>{account ? t('Save') : t('Add account')}</button>
      </>}>
      <form id="db-account" className="ws-form" onSubmit={save}>
        <Field label={t('Account')} htmlFor="da-name" help={account?.login_set ? t('A renamed account loses its login.') : undefined}>
          <input id="da-name" value={name} maxLength={63} placeholder="app" spellCheck={false} autoComplete="off" onChange={e => set({ name: e.target.value.trim() })} />
        </Field>
        <Field label={t('Note')} htmlFor="da-note"><input id="da-note" value={note} maxLength={200} onChange={e => set({ note: e.target.value })} /></Field>
        <FormProblem draft={draft} labels={{ name: t('Account'), note: t('Note') }} error={error} />
      </form>
    </Dialog>
  )
}

// ---- adding and editing

// DatabaseForm adds a database with its first accounts, or changes what one is; its accounts are then on its page.
function DatabaseForm({ database, onClose, onSaved }: { database?: Database; onClose: () => void; onSaved: (d: Database) => Promise<void> }) {
  const { t } = useI18n()
  const id = useId()
  const me = useMe()
  const owner = useCan('accounts:write') && me.kind === 'person'
  const machines = useResource<MachineList>('/machines')
  const groups = useResource<{ groups: MachineGroup[] }>('/machine-groups')
  const [name, setName] = useState('')
  const [engine, setEngine] = useState<Engine>(database?.engine ?? 'postgres')
  const [accounts, setAccounts] = useState<AccountInput[]>([{ name: '' }])
  const draft = useDraft({
    address: database?.address ?? '', via: database?.via ?? '', tls: database?.tls ?? 'off' as TLSMode, ca: database?.ca ?? '', tls_server_name: database?.tls_server_name ?? '',
    default_database: database?.default_database ?? '', auth_source: database?.auth_source ?? '', groups: database?.groups ?? [], labels: labelsText(database?.labels),
    note: database?.note ?? '', critical: database?.critical ?? false,
  }, database?.version)
  const { value: v, own, set } = draft
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  // The machines a database may be reached through: reached over SSH, behind no gateway.
  const vias = (machines.data?.machines ?? []).filter(m => !isTelnet(m) && !m.gateway).map(m => m.name)
  if (v.via && !vias.includes(v.via)) vias.unshift(v.via)
  // A change of route or TLS forgets every login the database keeps.
  const forgets = !!database?.accounts.some(a => a.login_set)
    && ('address' in own || 'via' in own || 'tls' in own || 'tls_server_name' in own || (v.tls === 'verify' && 'ca' in own))
  const setAccount = (i: number, a: AccountInput) => setAccounts(accounts.map((x, k) => (k === i ? a : x)))

  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    const body = ({ tls, ca, labels, ...f }: Partial<typeof v>) => ({
      ...f, address: f.address?.trim(), tls_server_name: f.tls_server_name?.trim(), default_database: f.default_database?.trim(),
      auth_source: engine === 'mongodb' ? f.auth_source?.trim() : undefined, labels: labels === undefined ? undefined : labelsOf(labels),
      tls, ...((tls !== undefined || ca !== undefined) && { ca: v.tls === 'verify' ? v.ca.trim() : '' }),
    })
    try {
      // A change sends the address and the machine only when they change: given, they are checked again
      // as a new route is (one on Beacon's own host is beacon's on the host to give).
      const saved = await draft.save((own, version) => database
        ? api.patch<Database>('/databases/' + enc(database.name), { ...body(own), if_version: version })
        : api.post<Database>('/databases', {
          name: name.trim(), engine, ...body(v),
          accounts: accounts.filter(a => a.name).map(a => ({ name: a.name, note: a.note?.trim() || undefined })),
        }))
      toast(database ? t('Database {name} saved', { name: saved.name }) : t('Database {name} added', { name: saved.name }))
      await onSaved(saved)
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }
  const words: Labels<typeof v> = {
    address: t('Address'), via: t('Reached through'), tls: [t('TLS'), m => tlsText(t, m)], ca: t('CA bundle'), tls_server_name: t('TLS server name'), default_database: t('Default database'),
    auth_source: t('Auth source'), labels: t('Labels'), note: t('Note'), critical: t('Core'),
    groups: [t('Machine groups'), ids => ids.map(id => groups.data?.groups.find(g => g.id === id)?.path ?? id).join(t(', '))],
  }
  return (
    <Dialog wide title={database ? t('Edit {name}', { name: database.name }) : t('Add database')} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form={id} className="button primary" disabled={busy || !v.address.trim() || (!database && (!name.trim() || !accounts.some(a => a.name)))}>{database ? t('Save') : t('Add database')}</button>
      </>}>
      <form id={id} className="ws-form" onSubmit={save}>
        {!database && <>
          <Field label={t('Name')} htmlFor={id + '-name'}><input id={id + '-name'} value={name} maxLength={63} spellCheck={false} placeholder="orders" onChange={e => setName(e.target.value)} /></Field>
          <Field label={t('Engine')}>
            <div className="segmented-choice" role="radiogroup" aria-label={t('Engine')}>
              {engines.map(x => <label key={x}><input type="radio" name="db-engine" checked={engine === x} onChange={() => setEngine(x)} /> <Icon name={typeMarks[x].icon} size="xs" /> {databaseText(x)}</label>)}
            </div>
          </Field>
        </>}
        <div className="field-pair">
          <Field label={t('Address')} htmlFor={id + '-address'} help={t('host:port, port {port} by default', { port: enginePort[engine] })}>
            <input id={id + '-address'} value={v.address} spellCheck={false} placeholder={'db.example.com:' + enginePort[engine]} onChange={e => set({ address: e.target.value })} />
          </Field>
          <Field label={t('Reached through')} htmlFor={id + '-via'}>
            <select id={id + '-via'} value={v.via} onChange={e => set({ via: e.target.value })}>
              <option value="">{t('Direct')}</option>
              {vias.map(m => <option key={m} value={m}>{m}</option>)}
            </select>
          </Field>
        </div>
        <Field label={t('TLS')} help={t('Between Beacon and the server')}>
          <div className="segmented-choice" role="radiogroup" aria-label={t('TLS')}>
            {tlsModes.map(m => <label key={m}><input type="radio" name="db-tls" checked={v.tls === m} onChange={() => set({ tls: m })} /> {tlsText(t, m)}</label>)}
          </div>
        </Field>
        {v.tls === 'verify' && (
          <Field label={t('CA bundle')} htmlFor={id + '-ca'} help={t('PEM. Empty: the system\'s roots.')}>
            <textarea id={id + '-ca'} className="mono-textarea" rows={3} value={v.ca} spellCheck={false} placeholder="-----BEGIN CERTIFICATE-----" onChange={e => set({ ca: e.target.value })} />
          </Field>
        )}
        {v.tls !== 'off' && (
          <Field label={t('TLS server name')} htmlFor={id + '-sni'} help={t('Empty: the host of its address.')}>
            <input id={id + '-sni'} value={v.tls_server_name} spellCheck={false} onChange={e => set({ tls_server_name: e.target.value })} />
          </Field>
        )}
        {forgets && (
          <div className="check-result bad" role="note">
            <Icon name="circle-alert" size="xs" />
            <div className="check-result-body"><p>{t('The destination changed. Saving deletes its logins.')}</p></div>
          </div>
        )}
        <div className="field-pair">
          <Field label={t('Default database')} htmlFor={id + '-default'} help={engine === 'redis' ? t('A number, such as 0') : engine === 'mongodb' ? t('Empty: admin') : undefined}>
            <input id={id + '-default'} value={v.default_database} spellCheck={false} maxLength={63} inputMode={engine === 'redis' ? 'numeric' : undefined} onChange={e => set({ default_database: e.target.value })} />
          </Field>
          {engine === 'mongodb' && (
            <Field label={t('Auth source')} htmlFor={id + '-auth-source'} help={t('Empty: admin')}>
              <input id={id + '-auth-source'} value={v.auth_source} spellCheck={false} maxLength={63} placeholder="admin" onChange={e => set({ auth_source: e.target.value })} />
            </Field>
          )}
        </div>
        {!database && (
          <Field label={t('Accounts')}>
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
        )}
        <div className="field-pair">
          <Field label={t('Machine groups')}>
            {groups.data?.groups.length === 0
              ? <p className="muted-text">{t('No machine groups')}</p>
              : <GroupPicker groups={groups.data?.groups ?? []} value={v.groups} onChange={picked => set({ groups: picked })} />}
          </Field>
          <Field label={t('Labels')} htmlFor={id + '-labels'}><input id={id + '-labels'} value={v.labels} spellCheck={false} placeholder="env=prod, region=eu" onChange={e => set({ labels: e.target.value })} /></Field>
        </div>
        <Field label={t('Note')} htmlFor={id + '-note'}><input id={id + '-note'} value={v.note} maxLength={500} onChange={e => set({ note: e.target.value })} /></Field>
        {owner && <label className="check-line"><input type="checkbox" checked={v.critical} onChange={e => set({ critical: e.target.checked })} /> {t('Core: only an owner changes it')}</label>}
        <FormProblem draft={draft} labels={words} error={error} />
      </form>
    </Dialog>
  )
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
      ? t('Signed in as {account}: {engine} {version}.', { account: check.account, engine, version: check.server_version })
      : t('Signed in as {account}.', { account: check.account })],
    no_login: [t('No login kept'), t('Set a login for {account}, then check it.', { account: check.account })],
    unreachable: [t('The server could not be reached'), check.via
      ? t('Unreachable through {machine}, or no answer in time.', { machine: check.via })
      : t('Unreachable from Beacon\'s host, or no answer in time.')],
    tls_failed: [t('TLS to the server failed'), t('The server offers no TLS, or its certificate does not check against the database\'s TLS settings.')],
    login_refused: [t('The server refused the login'), t('Check the user name, password and default database, then set the login again.')],
    protocol_error: [t('The server does not speak {engine}', { engine }), t('Something answered at its address, but not as {engine} does: check the address and the engine.', { engine })],
  } satisfies Record<DatabaseCheck['status'], [string, string]>)[check.status] ?? [t('The check stopped at: {status}', { status: check.status }), '']
  return (
    <div className={'check-result account-check ' + (ready ? 'ok' : 'bad')} role="status">
      <Icon name={ready ? 'check-circle' : 'circle-alert'} size="xs" />
      <div className="check-result-body">
        <strong>{title}</strong>
        {text && <p>{text}</p>}
        {check.problem && check.status !== 'no_login' && <code className="check-problem">{check.problem}</code>}
        <small>{format.dateTime(check.checked_at)} · {milliseconds(format.number, check.duration_ms)}</small>
      </div>
    </div>
  )
}

// OwnClient says how to reach a database with the reader's own client: the ssh command that forwards
// a local port to it on their own connection, and the client's command. Without the channel's public
// address Beacon cannot write the ssh command, and without an SSH key of theirs the reader cannot sign in
// to the channel: each is said, with where to put it right.
function OwnClient({ database, onClose }: { database: Database; onClose: () => void }) {
  const { t } = useI18n()
  const me = useMe()
  const keys = useResource<{ keys: unknown[] }>(me.kind === 'person' && database.forward ? '/ssh-keys' : null)
  const usable = database.accounts.filter(a => a.use)
  const kept = usable.filter(a => a.login_set)
  const [account, setAccount] = useState((kept[0] ?? usable[0] ?? database.accounts[0])?.name ?? '')
  const named = usable.length > 1 // MongoDB's and Redis's clients name an account only among several
  const note = clientNote(t, database.engine, named)
  return (
    <Dialog title={t('Local client')} subtitle={database.name} onClose={onClose}>
      {!database.forward
        ? <p className="muted-text">{t('The SSH channel has no public address: set one in Bastion › SSH access.')}</p>
        : (
          <>
            {keys.data && keys.data.keys.length === 0 && (
              <p className="muted-text">{t('Add an SSH key first.')} <Link href={href('/account')}>{t('My account')}</Link></p>
            )}
            {kept.length > 1 && (
              <Field label={t('Account')} htmlFor="own-account">
                <select id="own-account" value={account} onChange={e => setAccount(e.target.value)}>{kept.map(a => <option key={a.name} value={a.name}>{a.name}</option>)}</select>
              </Field>
            )}
            <p className="muted-text">{t('Run the first line, then the second in another terminal.')}</p>
            {[database.forward, clientCommand(database, account, named)].map(cmd => (
              <div key={cmd} className="copy-line">
                <code>{cmd}</code>
                <button type="button" className="icon-btn" aria-label={t('Copy')} title={t('Copy')} onClick={() => void copyText(cmd, t('Copied'))}><Icon name="copy" size="xs" /></button>
              </div>
            ))}
            {note && <p className="muted-text">{note}</p>}
          </>
        )}
    </Dialog>
  )
}

// ---- running a statement

// What a query asks for: as many rows as the API answers, which the console shows in a scrolled table.
const runRows = 1000

// queryPlaceholder is a statement of the engine's to show in an empty query.
const queryPlaceholder: Record<Engine, string> = {
  postgres: 'SELECT 1', mysql: 'SELECT 1', sqlserver: 'SELECT @@VERSION', mongodb: '{"find": "orders", "filter": {"state": "open"}, "limit": 10}', redis: 'GET key',
}

type Draft = { account: string; name: string; statement: string; result?: SQLResult; error?: string }

// Query runs one statement on a database as an account the reader may use, and shows what it came to: for MongoDB a
// command document and for Redis a command, their reply shown as JSON. An account Beacon keeps no login for cannot
// sign in, so it is offered but not chosen, and when none of the reader's has a login it says so.
function Query({ d, editable, draft, onDraft }: { d: Database; editable: boolean; draft: Draft; onDraft: (change: (now: Draft) => Draft) => void }) {
  const { t } = useI18n()
  const [running, setRunning] = useState(false)
  const usable = d.accounts.filter(a => a.use)
  const kept = usable.filter(a => a.login_set)
  if (kept.length === 0) {
    return <EmptyState icon="key-round" title={editable ? t('Set a login under Accounts first') : t('Your accounts have no login yet')} />
  }
  const { statement, result, error } = draft
  const change = (x: Partial<Draft>) => onDraft(now => ({ ...now, ...x })) // an answer leaves what was typed meanwhile
  const account = draft.account || (kept.length === 1 ? kept[0].name : '')
  const ready = !running && statement.trim() !== '' && account !== ''
  const engine = d.engine
  const opens = !jsonReply(engine) && /^\s*(begin|start\s+transaction|set|use)\b/i.test(statement)
  async function run() {
    if (!ready) return
    setRunning(true)
    try {
      const got = await api.post<SQLResult>('/databases/' + enc(d.name) + '/run', { statement, account, rows: runRows, ...(draft.name.trim() ? { database: draft.name.trim() } : {}) })
      change({ result: got, error: '' })
    } catch (err) {
      change({ result: undefined, error: errorText(err) })
    } finally {
      setRunning(false)
    }
  }
  const keyDown = (e: KeyboardEvent) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void run() } }
  return (
    <>
      <form className="card sql-desk" data-free onSubmit={e => { e.preventDefault(); void run() }} onKeyDown={keyDown}>
        <div className="sql-bar">
          <button type="submit" className="button primary" disabled={!ready}><Icon name="play" size="xs" /><span>{running ? t('Running…') : t('Run')}</span></button>
          <label><span>{t('Account')}</span>
            <select value={account} onChange={e => change({ account: e.target.value })}>
              {!account && <option value="">{t('Choose…')}</option>}
              {usable.map(a => <option key={a.name} value={a.name} disabled={!a.login_set}>{a.login_set ? a.name : t('{account} (no login)', { account: a.name })}</option>)}
            </select>
          </label>
          <label><span>{t('Database')}</span>
            <input value={draft.name} spellCheck={false} placeholder={d.default_database || (engine === 'mongodb' ? 'admin' : engine === 'redis' ? '0' : t('Default'))} onChange={e => change({ name: e.target.value })} />
          </label>
        </div>
        <textarea className="mono-textarea" rows={engine === 'redis' ? 3 : 7} value={statement} spellCheck={false} placeholder={queryPlaceholder[engine]}
          aria-label={engine === 'mongodb' ? t('Command document') : engine === 'redis' ? t('Command') : t('Statement')} onChange={e => change({ statement: e.target.value })} />
        <small className="muted-text">{opens
          ? t('Each run is its own connection, so a transaction ends with its statement.')
          : engine === 'mongodb'
            ? t('JSON, the command\'s name as its first key. Ctrl+Enter or ⌘+Enter runs it.')
            : engine === 'redis'
              ? t('One command, as redis-cli reads one. Ctrl+Enter or ⌘+Enter runs it.')
              : t('One statement. Ctrl+Enter or ⌘+Enter runs it.')}</small>
      </form>
      {error && <p className="operation-error" role="alert">{error}</p>}
      {result && <Result engine={engine} result={result} />}
    </>
  )
}

function Result({ engine, result }: { engine: Engine; result: SQLResult }) {
  const { t, format } = useI18n()
  const shown = result.rows?.length ?? 0
  const reply = result.reply !== undefined && jsonReply(engine) ? JSON.stringify(result.reply, null, 2) : ''
  const count = engine === 'redis'
    ? result.reply_type ?? ''
    : engine === 'mongodb'
      ? (result.row_count === 1 ? t('1 document') : t('{count} documents', { count: format.number(result.row_count) }))
      : result.tag || (result.row_count === 1 ? t('1 row') : t('{count} rows', { count: format.number(result.row_count) }))
  return (
    <Card title={t('Result')} actions={<>
      <span className="muted-text" role="status">{[count, milliseconds(format.number, result.duration_ms), result.database_name && t('in {database} as {user}', { database: result.database_name, user: result.account })].filter(Boolean).join(' · ')}</span>
      <Link className="button btn-sm" href={href('/sessions/' + enc(result.session))}><Icon name="history" size="xs" /><span>{t('Session')}</span></Link>
    </>}>
      {result.error && (
        <p className="operation-error sql-error" role="alert">
          <code className="mono-text">{result.error.code}{result.error.state && result.error.state !== result.error.code ? ' (' + result.error.state + ')' : ''}</code> {result.error.message}
        </p>
      )}
      {result.timed_out
        ? <p className="operation-error">{t('The statement timed out and its connection closed, which rolls back an open transaction.')}</p>
        : result.note && <p className="operation-error">{result.note}</p>}
      {reply && <pre className="mono-block sql-reply">{reply}</pre>}
      {!!result.columns?.length && (
        <div className="sql-result">
          <table className="mini-table">
            <thead><tr>{result.columns.map((c, i) => <th key={i} title={c.type}>{c.name}</th>)}</tr></thead>
            <tbody>
              {(result.rows ?? []).map((row, i) => (
                <tr key={i}>{row.map((v, k) => <td key={k}>{v === null ? <em className="muted-text">NULL</em> : <span className="mono-text sql-value">{v}</span>}</td>)}</tr>
              ))}
              {shown === 0 && <tr><td colSpan={result.columns.length} className="muted-text">{t('No rows')}</td></tr>}
            </tbody>
          </table>
        </div>
      )}
      {result.truncated && (
        <p className="muted-text">{jsonReply(engine)
          ? t('The reply was cut short: narrow the command for the rest.')
          : t('First {shown} of {count} rows', { shown: format.number(shown), count: format.number(result.row_count) })}</p>
      )}
    </Card>
  )
}

// ---- a login

// LoginForm gives Beacon the login of a database's account, or changes it, over the database: write-only, so the form starts
// empty and, for a login kept, a field left empty keeps what Beacon keeps. Or it comes from an item of the vault.
function LoginForm({ database, account, onClose, onSaved }: { database: Database; account: DatabaseAccount; onClose: () => void; onSaved: () => void | Promise<void> }) {
  const { t } = useI18n()
  const kept = account.login_set
  // Redis's own user for a server with requirepass alone is default; an ACL user is named instead
  const [user, setUser] = useState(kept ? '' : database.engine === 'redis' ? 'default' : account.name)
  const [password, setPassword] = useState('')
  const [seen] = useState(database) // what the form says of it, though it changes meanwhile
  const from = useVaultSource(account.link, undefined, seen.destination)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function save(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      const typed: { user?: string; password?: string } = {}
      if (!kept || user.trim()) typed.user = user.trim()
      if (!kept || password) typed.password = password
      await api.put<Database>('/databases/' + enc(database.name) + '/accounts/' + enc(account.name) + '/login', from.typed ? typed : from.linked ? {} : { ...from.body, if_version: seen.version })
      setPassword('')
      toast(t('Beacon keeps the login for {account}', { account: account.name }))
      await onSaved()
    } catch (err) {
      setError(linkError(err, from))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog title={t('Login for {account} on {name}', { account: account.name, name: database.name })} subtitle={placeAddress(seen.destination, { t })} onClose={onClose}
      footer={<>
        <button type="button" className="button" onClick={() => shut(onClose)} disabled={busy}>{t('Cancel')}</button>
        <button type="submit" form="db-login" className="button primary" disabled={busy || !from.ready || from.typed && !user.trim() && (!kept || !password)}>{t('Save')}</button>
      </>}>
      <form id="db-login" className="ws-form" onSubmit={save}>
        <VaultSource from={from} id="db-login" types={['login']} disabled={busy}>
          <Field label={t('Username')} htmlFor="db-login-user" help={kept ? t('Leave a field empty to keep what is saved.') : database.engine === 'redis' ? t('default with requirepass alone, or an ACL user') : undefined}>
            <input id="db-login-user" value={user} autoFocus autoComplete="off" spellCheck={false} onChange={e => setUser(e.target.value)} />
          </Field>
          <Field label={t('Password')} htmlFor="db-login-password">
            <input id="db-login-password" type="password" autoComplete="off" value={password} onChange={e => setPassword(e.target.value)} />
          </Field>
        </VaultSource>
        {error && <p className="operation-error" role="alert">{error}</p>}
      </form>
    </Dialog>
  )
}
