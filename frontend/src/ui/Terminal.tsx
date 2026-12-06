// Terminal is an interactive SSH session in the browser: xterm.js (loaded only when a page opens one)
// on the browser terminal's WebSocket (GET /api/v1/machines/{name}/terminal). The server opens a
// recorded session on the machine as the signed-in person and answers {type: ready|error|exit} in text frames and the
// session's output in binary frames; keystrokes go back as binary frames and the size as
// {type: "resize", cols, rows}. It fits its box, takes the person's font and theme (or follows the
// console's), finds text, and opens links. With watch it shows a live session read-only instead, at the
// session's own size. With join it joins a live
// session someone shared (GET /api/v1/sessions/{id}/shares/{share}/join): the same view, and what the
// person types goes to the machine when the share and their own access let them type. Who joins or leaves
// a shared session is said in the terminal as a line, and who is in it through onEvent. What goes wrong is
// said through onEvent, for the page to show beside the terminal: never written into it.
//
// With pod it is a shell in a Kubernetes pod instead: an exec through the console's way to Beacon's
// Kubernetes proxy (GET /api/v1/kubernetes/clusters/{name}/proxy/api/v1/namespaces/{ns}/pods/{pod}/exec),
// which records it as kubectl exec's are. The WebSocket then speaks Kubernetes' own channel protocol
// (v5.channel.k8s.io, or v4): each binary message starts with its channel, stdin 0 up, stdout 1 and
// stderr 2 down, the exit status on 3 and the terminal's size up on 4.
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
  error?: { text: string; code?: string; technical?: string } // what failed, in the person's words
  participants?: TerminalPerson[] // who is in it through a share now
  you?: TerminalPerson // joining: the person's own place
  session?: { machine: string; account?: string; agent: string; principal?: string } // watching or joining: whose session
  exit?: number // a shell in a pod: the exit status the cluster reported
}

// TerminalPod is a shell in a pod: the command run in the container (none named: the pod's first).
export type TerminalPod = { cluster: string; namespace: string; pod: string; container?: string; command: string[] }

export type TerminalHandle = {
  focus: () => void
  findNext: (text: string) => boolean
  findPrevious: (text: string) => boolean
  clearSearch: () => void
  paste: (text: string) => void
  send: (text: string) => void // input from elsewhere (typing in every tab): sent as is, not shown as typed here
}

export type TerminalProps = {
  machine: string
  watch?: string // a live session's ID: show it as it happens, read-only (GET /api/v1/sessions/{id}/live)
  join?: { session: string; share: string; code?: string } // a share of a live session to join, with a link's code
  pod?: TerminalPod // a shell in a Kubernetes pod rather than on a machine
  csrf: string // the session's CSRF secret
  account?: string // the account on the machine, when the person chooses one
  fontSize?: number // default 13
  fontFamily?: TerminalFont // default: the console's monospace
  theme?: TerminalTheme // default: the console's light or dark
  copyOnSelect?: boolean // what is selected is copied to the clipboard, and a right click pastes
  connectKey?: number // change it to connect again
  label: string // for screen readers: "SSH terminal on edge-1"
  failedText: string // what to say when the connection is refused before it opens
  onEvent?: (event: TerminalEvent) => void
  onHandle?: (handle: TerminalHandle | null) => void
  onInput?: (text: string) => void // what the person typed or pasted here, after it was sent
}

const XTerm = lazy(() => import('./terminal-xterm'))

export function Terminal(props: TerminalProps) {
  return (
    <Suspense fallback={<div className="terminal terminal-loading" aria-hidden="true" />}>
      <XTerm {...props} />
    </Suspense>
  )
}
