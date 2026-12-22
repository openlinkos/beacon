// The browser's history, for pages and for what is open over them. A dialog has a step of its own on the page's
// address, so that Back has something to take back before it leaves the page: it closes the dialog, which asks first
// when something typed in it is not saved. The browser tells of a step only once it is made, so one that must not
// change the page is taken back. navigation.tsx visits addresses with it; ui/Modal.tsx's dialogs call useBack there.

// Entry is what an entry of the history keeps.
export type Entry = {
  i?: number // its place, to tell Back from Forward
  from?: string // the list an object's page was opened from
  dialog?: true // the step of what is open over the page
}

type Console = {
  changed: () => void // another address is on show
  unsaved: () => boolean // something typed on the page is not saved
  leave: (go: () => void) => void // asks before it is lost
}

let console_: Console
let at = 0 // the entry on show
let address = '' // what the page shows, which an address replaced while a dialog was open must outlive
let open: (() => void)[] = [] // closes what is open over the page, the last opened first
let own: { to: number; show: boolean; done: () => void } | null = null // a step the console is taking itself
let waiting: Promise<void> | null = null

const entry = () => history.state as Entry | null

export function start(c: Console) {
  console_ = c
  if (entry()?.i === undefined) history.replaceState({ ...entry(), i: 0 }, '')
  at = entry()!.i!
  address = location.href
  addEventListener('popstate', arrived)
  if (entry()?.dialog) void take(-1, false) // the page was loaded again with a dialog open
}

// take makes a step; one that is not shown changes nothing on the page.
function take(n: number, show: boolean): Promise<void> {
  const step = new Promise<void>(done => {
    own = { to: at + n, show, done }
    setTimeout(done, 600) // the browser has nowhere to go
    history.go(n)
  }).then(() => {
    own = null
    if (waiting === step) waiting = null
    if (!show && location.href !== address) history.replaceState(entry(), '', address)
  })
  return waiting = step
}

function shows() {
  address = location.href
  console_.changed()
}

function arrived(e: PopStateEvent) {
  const to = (e.state as Entry | null)?.i
  const was = at
  if (to === undefined) { // the browser made it: a link to a place on the page
    at = was + 1
    history.replaceState({ ...entry(), i: at }, '')
    return shows()
  }
  at = to
  if (own?.to === to) {
    if (own.show) shows()
    return own.done()
  }
  const back = () => take(was - to, false)
  const go = () => { if (!waits(go)) void take(to - was, true) }
  const close = open.at(-1)
  if (close) void back().then(close)
  else if (to !== was && console_.unsaved()) void back().then(() => console_.leave(go))
  else shows()
}

// addOpen says that something is open over the page, and how to close it; what it gives back says it is closed.
export function addOpen(close: () => void): () => void {
  open = [...open, close]
  setTimeout(settle, 0)
  return () => {
    open = open.filter(x => x !== close)
    setTimeout(settle, 0)
  }
}

// settle gives what is open its step, or takes it away.
function settle() {
  if (waiting) void waiting.then(settle)
  else if (open.length > 0 && !entry()?.dialog) history.pushState({ ...entry(), i: ++at, dialog: true }, '')
  else if (open.length === 0 && entry()?.dialog) void take(-1, false)
}

// waits runs go later when a step is still being taken, or a dialog's is still there: a visit takes its place.
export function waits(go: () => void): boolean {
  if (!waiting && !entry()?.dialog) return false
  void (waiting ?? take(-1, false)).then(go)
  return true
}

export const step = (n: number) => take(n, true)

export function push(path: string, from?: string) {
  history.pushState({ i: ++at, from }, '', path)
  shows()
}

// over puts path in the place of what is on show; from says which list it belongs to, null none.
export function over(path: string, from: string | null | undefined = entry()?.from) {
  history.replaceState({ ...entry(), from: from ?? undefined }, '', path)
  shows()
}
