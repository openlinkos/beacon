// A healing rule's services: the server keeps them as one regular expression over a whole service, which people choose
// as a list of services. The list and the expression are two ways of the same field: an expression that only lists
// services reads as that list, and any other is left to be edited as it is.

const special = /[\\.+*?()|[\]{}^$]/g

// servicesExpr is the expression that matches these services and nothing else; none is every service.
export const servicesExpr = (services: string[]) => services.map(s => s.replace(special, '\\$&')).join('|')

// servicesOf reads an expression as the services it lists, bare or as ^(…)$, or answers undefined when it says more.
export function servicesOf(expr: string | undefined): string[] | undefined {
  let s = (expr ?? '').trim()
  if (!s) return []
  // ^a|b$ is not the list of a and b written with anchors, so only one service or a bracket goes without them.
  const whole = /^\^\((?:\?:)?([^()]*)\)\$$/.exec(s) ?? /^\((?:\?:)?([^()]*)\)$/.exec(s) ?? /^\^((?:[^|\\]|\\.)*)\$$/.exec(s)
  if (whole) s = whole[1]
  const out: string[] = []
  let one = ''
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (c === '\\') {
      const next = s[++i]
      if (next === undefined || !/[^A-Za-z0-9]/.test(next)) return undefined // \d is a class, not a letter
      one += next
    } else if (c === '|') {
      out.push(one)
      one = ''
    } else if (/[.+*?()[\]{}^$]/.test(c)) return undefined
    else one += c
  }
  out.push(one)
  return out.some(x => !x) ? undefined : [...new Set(out)]
}
