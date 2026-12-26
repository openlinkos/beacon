// What the pages of people, groups, agents and tokens share: a person by their mark and both their names, a role,
// the machines someone may use with the rules that let them (GET /access), and what is shown only once.
import type { CSSProperties, ReactNode } from 'react'
import { Icon } from '../../icons'
import { errorText, useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { roleName, useCan } from '../../lib/session'
import { machineAccessText } from '../../lib/words'
import { copyText, DataTable, EmptyState, Few, hueOf, Mark, Tag } from '../../ui'
import { enc, ruleName } from '../access/types'
import type { AccessRule } from '../access/types'

// Avatar is a person's mark: the first letter of their name, on the colour that stays with their username.
export function Avatar({ username, name, large }: { username: string; name?: string; large?: boolean }) {
  return (
    <span className="avatar" data-size={large ? 'lg' : 'md'} style={{ '--hue': hueOf(username) } as CSSProperties} aria-hidden="true">
      {(name || username).trim().slice(0, 1).toUpperCase()}
    </span>
  )
}

// PersonName is a person in a row: their mark, their name and, under it, the username they sign in with.
export function PersonName({ username, name, children }: { username: string; name?: string; children?: ReactNode }) {
  return (
    <span className="person-name">
      <Avatar username={username} name={name} />
      <span className="group-name">
        <span className="session-device"><strong>{name || username}</strong>{children}</span>
        {name && name !== username && <small>{username}</small>}
      </span>
    </span>
  )
}

// NamedMark is an object in a row: its icon, its name and a line about it.
export function NamedMark({ icon, name, sub, children }: { icon: string; name: ReactNode; sub?: ReactNode; children?: ReactNode }) {
  return (
    <span className="person-name">
      <Mark icon={icon} size="sm" />
      <span className="group-name">
        {children ? <span className="session-device"><strong>{name}</strong>{children}</span> : <strong>{name}</strong>}
        {sub && <small>{sub}</small>}
      </span>
    </span>
  )
}

export function RolePill({ role }: { role?: string }) {
  const { t } = useI18n()
  return <span className="tag">{roleName(t, role)}</span>
}

export function TwoFactorPill({ on }: { on: boolean }) {
  const { t } = useI18n()
  return on ? <span className="pill-status success">{t('On')}</span> : <span className="pill-status neutral">{t('Off')}</span>
}

// MachinesCell is the machines an access reaches, in a row of a list: the first of those it names and how many more
// there are. What the row opens has them all.
export function MachinesCell({ access, machines = [] }: { access?: string; machines?: string[] }) {
  const { t } = useI18n()
  if (!access) return null
  if (machines.length > 0) return <div className="cell-fill" title={machines.join(t(', '))}><Few items={machines} max={2} text={m => m} render={m => <Tag key={m} name={m} />} /></div>
  const none = access === 'none' || access === 'named'
  return <span className={none ? 'muted-text' : undefined} title={machineAccessText(t, access)}>{none ? t('No machines') : access === 'all' ? t('All machines') : t('Everything')}</span>
}

type Reach = { machine: string; critical?: boolean; access: { account: string }[]; rules: string[] }
export type SubjectAccess = { subject: string; name: string; every?: boolean; all?: boolean; machines: Reach[] }

// AuthorisedMachines lists the machines a person or an agent may use now, each with its accounts and the access
// rules that give them; every is said of an owner, whom no rule limits.
export function AuthorisedMachines({ access, loading, error }: { access?: SubjectAccess; loading?: boolean; error?: string }) {
  const { t } = useI18n()
  const readsRules = useCan('status:read')
  const rules = useResource<{ rules: AccessRule[] }>(readsRules ? '/access-rules' : null)
  const byID = new Map((rules.data?.rules ?? []).map(r => [r.id, r]))
  const through = (r: Reach) => (access?.every ? [t('Owner')] : r.rules.map(id => ruleName(t, id, byID.get(id))))
  return (
    <DataTable
      label={t('Authorised machines')}
      rows={access?.machines}
      loading={loading}
      error={error}
      search={(access?.machines.length ?? 0) > 10}
      searchPlaceholder={t('Search machines')}
      rowKey={r => r.machine}
      defaultSort={{ key: 'machine', dir: 'asc' }}
      columns={[
        { key: 'machine', header: t('Machine'), primary: true, render: r => <span className="session-device"><Link href={href('/machines/' + enc(r.machine))}><strong>{r.machine}</strong></Link>{r.critical && <span className="pill-status warning">{t('Core')}</span>}</span> },
        { key: 'accounts', header: t('Accounts'), value: r => r.access.map(a => a.account).join(' '), render: r => <span className="tag-list">{r.access.map(a => <code key={a.account} className="mono-text">{a.account}</code>)}</span> },
        {
          key: 'through', header: t('Access rule'), value: r => through(r).join(' '),
          render: r => access?.every ? <span className="muted-text">{t('Owner')}</span>
            : <span className="tag-list">{r.rules.map(id => <Link key={id} href={href('/access-rules?rule=' + enc(id))}>{ruleName(t, id, byID.get(id))}</Link>)}</span>,
        },
      ]}
      empty={<EmptyState icon="server" title={t('No machines')} />}
    />
  )
}

// useAccess reads what a subject (user:NAME, agent:NAME) may use now.
export function useAccess(subject: string | null) {
  const res = useResource<SubjectAccess>(subject ? '/access' : null, { query: { subject: subject ?? '' } })
  return { ...res, problem: res.error ? errorText(res.error) : undefined }
}

// Once is a secret or a link that is shown only now, with the button that copies it.
export function Once({ note, value, children }: { note: string; value: string; children?: ReactNode }) {
  return (
    <div className="once">
      <p className="once-note"><Icon name="triangle-alert" size="sm" /><span>{note}</span></p>
      <CopyLine text={value} secret />
      {children}
    </div>
  )
}

// CopyLine is a line to copy: a command, an address, a secret.
export function CopyLine({ text, secret }: { text: string; secret?: boolean }) {
  const { t } = useI18n()
  return (
    <div className="copy-line">
      <code>{text}</code>
      <button type="button" className="icon-btn" aria-label={t('Copy')} title={t('Copy')} onClick={() => void copyText(text, t('Copied'), secret)}><Icon name="copy" size="xs" /></button>
    </div>
  )
}

// BackTo is the way back from a page that another one leads to, above its title, as on an object's page.
export function BackTo({ label, onClick }: { label: string; onClick: () => void }) {
  const { t } = useI18n()
  return (
    <nav className="crumbs" aria-label={t('Back')}>
      <button type="button" onClick={onClick}><Icon name="arrow-left" size="xs" /><span>{label}</span></button>
    </nav>
  )
}

// SettingsPage is a page of settings, and any other that is read group by group (MCP, the API, one's account): one
// column of groups with a line between them, each with its name at the left and what it holds beside it.
export function SettingsPage({ children }: { children: ReactNode }) {
  return <div className="settings-page">{children}</div>
}

// SettingsGroup is one of them: under its name how it stands and what it does.
export function SettingsGroup({ id, title, status, actions, children }: { id?: string; title: ReactNode; status?: ReactNode; actions?: ReactNode; children: ReactNode }) {
  return (
    <section className="settings-group" id={id}>
      <header>
        <h2>{title}</h2>
        {status}
        {actions && <div className="settings-group-actions">{actions}</div>}
      </header>
      <div className="settings-group-body">{children}</div>
    </section>
  )
}

// SettingRow is a setting changed in a dialog of its own: its name, how it stands and what changes it.
export function SettingRow({ id, label, value, actions }: { id: string; label: string; value?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="setting-row" id={id}>
      <span className="setting-label">{label}</span>
      <span className="setting-value">{value}</span>
      {actions && <span className="setting-actions">{actions}</span>}
    </div>
  )
}
