// Who may use a cluster or a database: the owners, and whoever a rule in force that selects it names. The API
// answers this for a machine alone (GET /machines/NAME/access), so here it is read from the rules themselves
// (reach.ts), for whoever may read them; the list shows the first few, the object's page all with their rules.
import { useMemo } from 'react'
import { useResource } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import { href, Link } from '../../lib/router'
import { useCan } from '../../lib/session'
import { DataTable, EmptyState, Tag, Who } from '../../ui'
import type { Column } from '../../ui'
import { accountsOn, selects, withParents } from './reach'
import type { Target } from './reach'
import { enc, ruleTitle, subjectKey } from './types'
import type { AccessRule, MachineGroup, Subject } from './types'

type Used = { name: string; groups?: string[]; labels?: Record<string, string>; accounts?: { name: string }[] }
export type Authorised = { subject: Subject; owner: boolean; rules: AccessRule[]; accounts: string[] }

// useAuthorised answers who may use one of them, or undefined for whoever may not read the rules.
export function useAuthorised(kind: 'cluster' | 'database'): ((x: Used) => Authorised[]) | undefined {
  const reader = useCan('status:read')
  const rules = useResource<{ rules: AccessRule[] }>(reader ? '/access-rules' : null, { interval: 60_000 })
  const groups = useResource<{ groups: MachineGroup[] }>(reader ? '/machine-groups' : null)
  const people = useResource<{ users: { username: string; role: string; disabled?: boolean }[] }>(useCan('accounts:write') ? '/users' : null)
  return useMemo(() => {
    if (!rules.data || !groups.data) return undefined
    const live = rules.data.rules.filter(r => r.state === 'active')
    const owners = (people.data?.users ?? []).filter(u => u.role === 'owner' && !u.disabled)
    return x => {
      const target: Target = { kind, name: x.name, groups: withParents(x.groups, groups.data!.groups), labels: x.labels ?? {}, accounts: (x.accounts ?? []).map(a => a.name) }
      const found = new Map<string, Authorised>()
      const add = (subject: Subject, owner: boolean, accounts: string[], rule?: AccessRule) => {
        const key = subjectKey(subject)
        const one = found.get(key) ?? { subject, owner, rules: [], accounts: [] }
        if (rule) one.rules.push(rule)
        one.accounts = target.accounts.filter(a => one.accounts.includes(a) || accounts.includes(a))
        found.set(key, one)
      }
      for (const u of owners) add({ kind: 'person', name: u.username }, true, target.accounts)
      for (const r of live) {
        const accounts = accountsOn(r, target)
        if (selects(r, target) && (kind === 'cluster' || accounts.length > 0)) for (const s of r.subjects) add(s, false, accounts, r)
      }
      return [...found.values()]
    }
  }, [rules.data, groups.data, people.data, kind])
}

function SubjectWho({ s }: { s: Subject }) {
  const { t } = useI18n()
  return <Who name={s.kind === 'everyone' ? t('Everyone') : s.name ?? ''} kind={s.kind} />
}

// AuthorisedNames are the first two on one line, and how many more, all on hover.
export function AuthorisedNames({ of }: { of: Authorised[] }) {
  const { t } = useI18n()
  if (of.length === 0) return <span className="muted-text">{t('Nobody yet')}</span>
  const names = of.map(a => (a.subject.kind === 'everyone' ? t('Everyone') : a.subject.name)).join(', ')
  return (
    <span className="who-line" title={names}>
      {of.slice(0, 2).map(a => <SubjectWho key={subjectKey(a.subject)} s={a.subject} />)}
      {of.length > 2 && <small className="muted-text">+{of.length - 2}</small>}
    </span>
  )
}

// AuthorisedUsers is all of them, each with the rules that say so and, of a database, the accounts they may use.
export function AuthorisedUsers({ of, accounts }: { of: Authorised[]; accounts?: boolean }) {
  const { t } = useI18n()
  const kinds: Record<Subject['kind'], string> = { person: t('Person'), group: t('User group'), everyone: t('Everyone'), agent: t('Agent'), token: t('Token') }
  const columns: Column<Authorised>[] = [
    { key: 'name', header: t('Who'), primary: true, value: a => a.subject.name ?? '', render: a => <SubjectWho s={a.subject} /> },
    { key: 'kind', header: t('Type'), width: '18%', value: a => kinds[a.subject.kind] },
    ...(accounts ? [{ key: 'accounts', header: t('Accounts'), value: a => a.accounts.join(' '), render: a => <span className="tag-list">{a.accounts.map(x => <Tag key={x} name={x} />)}</span> } as Column<Authorised>] : []),
    {
      key: 'rules', header: t('Access rules'), width: '34%', value: a => [a.owner ? t('Owner') : '', ...a.rules.map(r => ruleTitle(t, r))].join(' '),
      render: a => <span className="links-line">
        {a.owner && <span className="muted-text">{t('Owner')}</span>}
        {a.rules.map(r => <Link key={r.id} href={href('/access-rules?rule=' + enc(r.id))}>{ruleTitle(t, r)}</Link>)}
      </span>,
    },
  ]
  return <DataTable label={t('Authorised users')} rows={of} columns={columns} rowKey={a => subjectKey(a.subject)} search={of.length > 8}
    empty={<EmptyState icon="users" title={t('Nobody yet')} />} />
}
