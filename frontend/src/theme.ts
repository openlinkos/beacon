import { useSyncExternalStore } from 'react'
import { move } from './lib/motion'

export type ThemeMode = 'system' | 'light' | 'dark'

const storageKey = 'beacon-theme'
const themeEvent = 'beacon-theme-change'
const system = matchMedia('(prefers-color-scheme: dark)')

function readStored(): ThemeMode {
  try {
    const raw = localStorage.getItem(storageKey)
    if (raw === 'light' || raw === 'dark' || raw === 'system') return raw
  } catch {
    // Ignore storage access errors in restricted browser contexts.
  }
  return 'system'
}

function applyTheme(mode: ThemeMode) {
  const root = document.documentElement
  root.dataset.theme = mode === 'system' ? (system.matches ? 'dark' : 'light') : mode
}

export function setTheme(mode: ThemeMode) {
  try {
    localStorage.setItem(storageKey, mode)
  } catch {
    // Ignore storage errors.
  }
  move('theme', () => {
    applyTheme(mode)
    dispatchEvent(new Event(themeEvent))
  })
}

function subscribe(callback: () => void) {
  addEventListener(themeEvent, callback)
  addEventListener('storage', callback)
  return () => {
    removeEventListener(themeEvent, callback)
    removeEventListener('storage', callback)
  }
}

export function useTheme(): [ThemeMode, (mode: ThemeMode) => void] {
  const mode = useSyncExternalStore<ThemeMode>(subscribe, readStored, () => 'system')
  return [mode, setTheme]
}

// Apply stored preference immediately at module load to avoid flash on navigation.
applyTheme(readStored())
system.addEventListener('change', () => applyTheme(readStored()))
