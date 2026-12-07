// A person's terminal preferences: the font size, the font, the theme of the console's terminal and whether
// selecting copies and a right click pastes, kept on their account (PUT /api/v1/me/preferences, given back by GET /api/v1/me), so that every tab
// and every browser they sign in to shows the same. The console reads them from /me once and keeps what
// is chosen since here, for every terminal it opens; a choice is saved a moment after the last change, so
// that a run of clicks on the font size is one change on record.
import { useSyncExternalStore } from 'react'
import { api } from './api'
import { useMe } from './session'

export type TerminalFont = '' | 'jetbrains-mono' | 'fira-code' | 'source-code-pro' | 'cascadia-mono' | 'menlo' | 'consolas' | 'dejavu-sans-mono'
export type TerminalTheme = '' | 'dark' | 'light' | 'solarized-dark' | 'solarized-light' | 'high-contrast'
export type TerminalPrefs = { font_size?: number; font_family?: TerminalFont; theme?: TerminalTheme; copy_on_select?: boolean }

export const defaultFontSize = 13
export const fontSizes = { min: 10, max: 24 }

// The fonts on offer, by name ('' is the console's own monospace). Each is a CSS stack that falls back
// to the console's, for a computer without the font.
export const terminalFonts: { value: Exclude<TerminalFont, ''>; name: string; stack: string }[] = [
  { value: 'jetbrains-mono', name: 'JetBrains Mono', stack: '"JetBrains Mono"' },
  { value: 'fira-code', name: 'Fira Code', stack: '"Fira Code", "Fira Mono"' },
  { value: 'source-code-pro', name: 'Source Code Pro', stack: '"Source Code Pro"' },
  { value: 'cascadia-mono', name: 'Cascadia Mono', stack: '"Cascadia Mono", "Cascadia Code"' },
  { value: 'menlo', name: 'Menlo', stack: 'Menlo, Monaco' },
  { value: 'consolas', name: 'Consolas', stack: 'Consolas, "Lucida Console"' },
  { value: 'dejavu-sans-mono', name: 'DejaVu Sans Mono', stack: '"DejaVu Sans Mono"' },
]

export const terminalThemes: TerminalTheme[] = ['', 'dark', 'light', 'solarized-dark', 'solarized-light', 'high-contrast']

const none: TerminalPrefs = {}
let kept: TerminalPrefs | null = null // what is on screen, once something was chosen
let saved: TerminalPrefs | null = null // as the account keeps them, once something was chosen
const listeners = new Set<() => void>()
let timer = 0

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

function emit() {
  for (const l of listeners) l()
}

// useTerminalPrefs is the person's terminal preferences and the way to change them: at once on screen,
// and on their account a moment later (onError hears of a save that failed, after which the
// preferences are as the account keeps them).
export function useTerminalPrefs(): [TerminalPrefs, (next: TerminalPrefs, onError: (err: unknown) => void) => void] {
  const me = useMe()
  const prefs = useSyncExternalStore(subscribe, () => kept ?? me.terminal ?? none)
  const set = (next: TerminalPrefs, onError: (err: unknown) => void) => {
    saved ??= me.terminal ?? none
    kept = next
    emit()
    window.clearTimeout(timer)
    timer = window.setTimeout(() => {
      const sending = next
      api.put<{ terminal?: TerminalPrefs }>('/me/preferences', { terminal: sending })
        .then(out => {
          saved = out?.terminal ?? sending
          if (kept === sending) { kept = saved; emit() }
        })
        .catch(err => {
          if (kept === sending) { kept = saved; emit() }
          onError(err)
        })
    }, 600)
  }
  return [prefs, set]
}
