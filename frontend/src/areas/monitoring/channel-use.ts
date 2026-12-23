// What a notification channel is told of.
type Use = { rule?: boolean; unused?: boolean; disabled: boolean; default: boolean; monitors: number }

// heard reports whether a channel is told of any alert: a notification rule sends with it, a monitor names it, or it
// is a default one, which the alerts of whatever names no channel go to.
export const heard = (c: Use) => !c.disabled && (c.rule ? !c.unused : c.default || c.monitors > 0)

// idle reports whether a channel is on, and told of nothing: its tests arrive, and no alert ever does.
export const idle = (c: Use) => !c.rule && !c.disabled && !heard(c)
