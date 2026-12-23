// A person stands by their username wherever something is said of them, as in every record. Only the pages of people
// and user groups, and what a person is chosen from, have their display name too.

type Named = { username: string; display_name?: string }

// bothNames is a person in a list to choose from.
export const bothNames = (p: Named) => p.username + (p.display_name && p.display_name !== p.username ? ' · ' + p.display_name : '')

// usernameOf is the username of whoever typed names: the username first, else the display name of one person.
// Several may have the same display name, and then nobody is meant: '' for them, undefined for a name nobody has.
export function usernameOf(people: Named[], typed: string): string | undefined {
  const name = typed.trim().toLowerCase()
  const exact = people.find(p => p.username.toLowerCase() === name)
  if (exact) return exact.username
  const called = people.filter(p => p.display_name?.trim().toLowerCase() === name)
  return called.length > 1 ? '' : called[0]?.username
}
