// A person typed or chosen in a field: by their username, or by the name they are shown by.

type Named = { username: string; display_name?: string }

// usernameOf is the username of whoever typed names: the username first, else the display name of one person.
// Several may have the same display name, and then nobody is meant: '' for them, undefined for a name nobody has.
export function usernameOf(people: Named[], typed: string): string | undefined {
  const name = typed.trim().toLowerCase()
  const exact = people.find(p => p.username.toLowerCase() === name)
  if (exact) return exact.username
  const called = people.filter(p => p.display_name?.trim().toLowerCase() === name)
  return called.length > 1 ? '' : called[0]?.username
}
