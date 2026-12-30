// A person stands by their username wherever something is said of them, as in every record. Only the pages of people
// and user groups, and what a person is chosen from, have their display name too.

type Named = { username: string; display_name?: string }

// bothNames is a person in a list to choose from.
export const bothNames = (p: Named) => p.username + (p.display_name && p.display_name !== p.username ? ' · ' + p.display_name : '')

// bothAgentNames is an agent in a list to choose from.
export const bothAgentNames = (a: { name: string; display_name?: string }) => a.name + (a.display_name ? ' · ' + a.display_name : '')

// called is who a record names, as people read it: an agent (OWNER / AGENT) by its display name, where names has one
// (Me.agent_names), and anybody else as they are. Records, filters and addresses keep the name it signs in with, which
// stands behind the other (both) where someone decides on who it is.
export function called(names: Record<string, string> | undefined, actor: string, both = false): string {
  if (!names || !Object.hasOwn(names, actor)) return actor
  const [owner, agent] = actor.split(' / ')
  return owner + ' / ' + names[actor] + (both ? ' (' + agent + ')' : '')
}

// usernameOf is the username of whoever typed names: the username first, else the display name of one person.
// Several may have the same display name, and then nobody is meant: '' for them, undefined for a name nobody has.
export function usernameOf(people: Named[], typed: string): string | undefined {
  const name = typed.trim().toLowerCase()
  const exact = people.find(p => p.username.toLowerCase() === name)
  if (exact) return exact.username
  const called = people.filter(p => p.display_name?.trim().toLowerCase() === name)
  return called.length > 1 ? '' : called[0]?.username
}
