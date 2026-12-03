// Terminal is an interactive SSH session in the browser: xterm.js (loaded only when a page opens one)
// on the browser terminal's WebSocket (GET /api/v1/machines/{name}/terminal). The server opens a
// recorded session on the machine as the signed-in person and answers {type: ready|error|exit} in text frames and the
// session's output in binary frames; keystrokes go back as binary frames and the size as
// {type: "resize", cols, rows}. It fits its box, takes the person's font and theme (or follows the
// console's), finds text, and opens links. The server says when someone locks the session and lets it
// go on ({type: locked|unlocked}), which onEvent passes on. With
// watch it shows a live session read-only instead, at the session's own size. With join it joins a live
// session someone shared (GET /api/v1/sessions/{id}/shares/{share}/join): the same view, and what the
// person types goes to the machine when the share and their own access let them type. Who joins or leaves
// a shared session is said in the terminal as a line, and who is in it through onEvent. What goes wrong is
// said through onEvent, for the page to show beside the terminal: never written into it. The server says
// whether the access rules let the person copy from the terminal and paste into it, which it enforces
// (pastes go as {type: "paste"}, which the server checks again), and whether to show a watermark over it:
// the person's name, the session and the time.
import { lazy, Suspense } from 'react'
import type { TerminalFont, TerminalTheme } from '../lib/terminal-prefs'

export type TerminalStatus = 'connecting' | 'connected' | 'closed' | 'error'

// TerminalPerson is someone in a shared session: what they may do (type, or watch) and, when the share
// lets them type but their own access does not, why (capped, a stable code).
export type TerminalPerson = { id: string; name: string; share: string; mode: 'watch' | 'type'; joined: string; capped?: string }

export type TerminalEvent = {
  status: TerminalStatus
  sessionId?: string // the recorded session, once the server names it
  user?: string // the account on the machine
  copy?: boolean // whether the access rules let the person copy from it (false: not)
  paste?: boolean // and paste into it
  error?: { text: string; code?: string; technical?: string } // what failed, in the person's words
  locked?: { by: string; reason?: string } // someone locked the session: nothing typed reaches the machine
  participants?: TerminalPerson[] // who is in it through a share now
  you?: TerminalPerson // joining: the person's own place
  session?: { machine: string; account?: string; agent: string; principal?: string } // watching or joining: whose session
}

export type TerminalHandle = {
  focus: () => void
  findNext: (text: string) => boolean
  findPrevious: (text: string) => boolean
  clearSearch: () => void
  paste: (text: string) => void
  send: (text: string, paste: boolean) => void // input from elsewhere (typing in every tab): sent as is, not shown as typed here
}

export type TerminalProps = {
  machine: string
  watch?: string // a live session's ID: show it as it happens, read-only (GET /api/v1/sessions/{id}/live)
  join?: { session: string; share: string; code?: string } // a share of a live session to join, with a link's code
  csrf: string // the session's CSRF secret
  account?: string // the account on the machine, when the person chooses one
  fontSize?: number // default 13
  fontFamily?: TerminalFont // default: the console's monospace
  theme?: TerminalTheme // default: the console's light or dark
  connectKey?: number // change it to connect again
  label: string // for screen readers: "SSH terminal on edge-1"
  failedText: string // what to say when the connection is refused before it opens
  onEvent?: (event: TerminalEvent) => void
  onHandle?: (handle: TerminalHandle | null) => void
  onInput?: (text: string, paste: boolean) => void // what the person typed or pasted here, after it was sent
  onRefused?: (what: 'copy' | 'paste') => void // a copy or paste the access rules do not allow
}

const XTerm = lazy(() => import('./terminal-xterm'))

export function Terminal(props: TerminalProps) {
  return (
    <Suspense fallback={<div className="terminal terminal-loading" aria-hidden="true" />}>
      <XTerm {...props} />
    </Suspense>
  )
}
