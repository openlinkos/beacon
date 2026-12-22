// The order of the vault's list of items, which the browser remembers (localStorage): by name, by where an item
// lives (My vault or its collections) or by when it was last edited, either way round.

export type SortKey = 'name' | 'where' | 'edited'
export type ListSort = { key: SortKey; dir: 'asc' | 'desc' }

const storageKey = 'beacon.vault.sort'
const keys: SortKey[] = ['name', 'where', 'edited']

// sortOf is the order in an address's sort parameter (edited, or -edited for the newest first), as ui/DataTable.tsx
// writes it; null when it names none of the list's columns.
export function sortOf(param: string): ListSort | null {
  const key = param.replace(/^-/, '') as SortKey
  return keys.includes(key) ? { key, dir: param.startsWith('-') ? 'desc' : 'asc' } : null
}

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
