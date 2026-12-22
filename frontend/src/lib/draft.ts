// A form changes an object as the person saw it. The object is read again behind the form, and someone else may have
// changed it by then: a save says which version it was made from, sends only what the person changed, and never puts
// back what somebody else took away. When the two meet, the form says what the other one changed (ui/Changed.tsx) and
// keeps what was typed.
import { useState } from 'react'

type Kept<F> = {
  base: F // the fields as the person saw them
  version: number | undefined // and the version they are of
  own: Partial<F> // what they changed
}

export type Draft<F> = {
  value: F // what the form shows
  set: (fields: Partial<F> | ((now: F) => F)) => void // some fields, or a function that gives all of them
  own: Partial<F> // the fields the person changed, all that a save sends
  changed: boolean
  // theirs are the fields someone else changed since, while this form has changes of its own; none where they changed
  // something the form does not show, which may be the secret that is typed here.
  theirs?: { from: Partial<F>; to: Partial<F> }
  reset: () => void // forgets what the person changed
  keep: () => void // goes on from what someone else saved, with the person's own changes
  // save sends own with the version it was made from; what was sent is no change of the form's any more.
  save: <R>(send: (own: Partial<F>, version: number | undefined) => Promise<R>) => Promise<R>
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)

// differing are the fields of a that are not the same in b.
export function differing<F extends object>(a: Partial<F>, b: F): Partial<F> {
  return Object.fromEntries(Object.entries(a).filter(([k, v]) => !same(v, b[k as keyof F]))) as Partial<F>
}

// identities are what the items of a few lists are known by: an id or a name with their kind, unless two of one list
// share it, and then their whole.
function identities(lists: unknown[][]): string[][] {
  const known = (x: unknown) => {
    if (typeof x !== 'object' || x === null) return JSON.stringify(x)
    const o = x as Record<string, unknown>
    const id = o.id ?? o.key ?? o.name ?? o.port
    return id === undefined ? JSON.stringify(x) : JSON.stringify([o.kind, id])
  }
  const ids = lists.map(list => list.map(known))
  return ids.every(of => new Set(of).size === of.length) ? ids : lists.map(list => list.map(x => JSON.stringify(x)))
}

// merged is what someone else saved with what the person changed since base: in a list, what they added and what they
// took out.
export function merged(base: unknown, mine: unknown, theirs: unknown): unknown {
  if (same(base, mine)) return theirs
  if (same(base, theirs)) return mine
  if (Array.isArray(mine) && Array.isArray(theirs)) {
    const was = Array.isArray(base) ? base : []
    const [wasIDs, mineIDs, theirIDs] = identities([was, mine, theirs])
    return [
      ...theirs.flatMap((x, i) => {
        const at = mineIDs.indexOf(theirIDs[i])
        const before = wasIDs.indexOf(theirIDs[i])
        return at >= 0 ? [merged(was[before], mine[at], x)] : before >= 0 ? [] : [x]
      }),
      ...mine.filter((_, i) => !theirIDs.includes(mineIDs[i]) && !wasIDs.includes(mineIDs[i])),
    ]
  }
  const plain = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
  if (plain(mine) && plain(theirs)) {
    const was = plain(base) ? base : {}
    const keys = [...new Set([...Object.keys(theirs), ...Object.keys(mine)])]
    return Object.fromEntries(keys.map(k => [k, merged(was[k], mine[k], theirs[k])]).filter(([, v]) => v !== undefined))
  }
  return mine
}

// follow takes the newer version of the object when nothing is in its way: the form has no changes of its own, or
// what changed is nothing the form shows. A typed secret is in the way of any change: the form does not know whether
// that very secret is the one they changed.
export function follow<F extends object>(d: Kept<F>, now: F, version: number | undefined, typed = false): Kept<F> {
  if (d.version === version) return d
  if (typed) return d
  if (!Object.keys(d.own).length) return { base: now, version, own: {} }
  return Object.keys(differing(now, d.base)).length ? d : { ...d, version }
}

// useDraft is the form of an object, or of a new one, which has no version: fields are what the form shows of it as it
// is read now. typed is whether a secret is typed, in a state of the form's own or among the changed fields.
export function useDraft<F extends object>(fields: F, version: number | undefined, typed: boolean | ((own: Partial<F>) => boolean) = false): Draft<F> {
  const [kept, setKept] = useState<Kept<F>>({ base: fields, version, own: {} })
  const secret = typeof typed === 'function' ? typed(kept.own) : typed
  const d = follow(kept, fields, version, secret)
  if (d !== kept) setKept(d)
  const to = differing(fields, d.base)
  const from = Object.fromEntries(Object.keys(to).map(k => [k, d.base[k as keyof F]])) as Partial<F>
  return {
    value: { ...d.base, ...d.own },
    own: d.own,
    changed: secret || Object.keys(d.own).length > 0,
    theirs: d.version === version ? undefined : { from, to },
    set: p => setKept(x => {
      const now = { ...x.base, ...x.own }
      const gone = Object.fromEntries(Object.keys(now).map(k => [k, undefined]))
      return { ...x, own: differing(typeof p === 'function' ? { ...gone, ...p(now) } : { ...x.own, ...p }, x.base) }
    }),
    reset: () => setKept(x => ({ ...x, own: {} })),
    keep: () => setKept(x => {
      const own = Object.fromEntries(Object.entries(x.own).map(([k, v]) => [k, merged(x.base[k as keyof F], v, fields[k as keyof F])])) as Partial<F>
      return { base: fields, version, own: differing(own, fields) }
    }),
    save: async send => {
      const out = await send(d.own, d.version)
      setKept(x => ({ ...x, base: { ...x.base, ...d.own }, own: differing(x.own, { ...x.base, ...d.own }) }))
      return out
    },
  }
}
