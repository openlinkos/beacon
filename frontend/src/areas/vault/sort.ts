// Sorting the vault's list of items by its columns, as Bitwarden's web vault does: by name, by where an
// item lives (My vault or its collections) or by when it was last edited, either way round, ties by
// name. The browser remembers the choice (localStorage).

export type SortKey = 'name' | 'where' | 'edited'
export type ListSort = { key: SortKey; dir: 'asc' | 'desc' }
type Sortable = { id: string; name: string; updated_at: string }

const storageKey = 'beacon.vault.sort'
const keys: SortKey[] = ['name', 'where', 'edited']

// readSort is the order the browser remembers; by name, A to Z, when there is none.
export function readSort(storage: Pick<Storage, 'getItem'> | undefined = globalThis.localStorage): ListSort {
  try {
    const s = JSON.parse(storage?.getItem(storageKey) ?? 'null') as ListSort | null
    if (s && keys.includes(s.key) && (s.dir === 'asc' || s.dir === 'desc')) return { key: s.key, dir: s.dir }
  } catch {
    // none kept, or not readable
  }
  return { key: 'name', dir: 'asc' }
}

export function writeSort(s: ListSort, storage: Pick<Storage, 'setItem'> | undefined = globalThis.localStorage) {
  try {
    storage?.setItem(storageKey, JSON.stringify(s))
  } catch {
    // not kept; the list is still sorted now
  }
}

// sortItems is items in the order s asks, ties by name; where names an item's place.
export function sortItems<T extends Sortable>(items: T[], s: ListSort, where: (item: T) => string): T[] {
  const text = (a: string, b: string) => a.localeCompare(b, undefined, { sensitivity: 'base' })
  const byName = (a: T, b: T) => text(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
  const by: Record<SortKey, (a: T, b: T) => number> = {
    name: byName,
    where: (a, b) => text(where(a), where(b)),
    edited: (a, b) => Date.parse(a.updated_at) - Date.parse(b.updated_at),
  }
  const sign = s.dir === 'asc' ? 1 : -1
  return [...items].sort((a, b) => sign * by[s.key](a, b) || byName(a, b))
}
