// WhoLink is a person or an agent (OWNER / AGENT, as records name them) as a link to their page, for whoever may open
// it: people look at their own agents, an administrator at everybody. For anyone else, and for a token, it is the name.
import { href, Link } from '../lib/router'
import { useCan, useMe } from '../lib/session'
import { Who } from './Page'

export function WhoLink({ name, kind = name.includes(' / ') ? 'agent' : 'person', both }: { name: string; kind?: string; both?: boolean }) {
  const me = useMe()
  const everybody = useCan('accounts:write') && me.kind !== 'agent'
  const [owner, agent] = name.split(' / ')
  const who = <Who name={name} kind={kind} both={both} />
  if (kind === 'agent' && agent && (everybody || owner === me.username)) return <Link href={href('/agents/' + encodeURIComponent(agent))}>{who}</Link>
  if (kind === 'person' && everybody) return <Link href={href('/people/' + encodeURIComponent(name))}>{who}</Link>
  return who
}
