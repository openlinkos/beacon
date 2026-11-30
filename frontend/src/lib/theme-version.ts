// Components that paint with the theme's colours themselves (the chart, the terminal) redraw when the
// theme in effect changes: the person's choice, or the system's when they follow it.
import { useSyncExternalStore } from 'react'

const media = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: dark)') : null

function subscribe(callback: () => void) {
  addEventListener('beacon-theme-change', callback)
  addEventListener('storage', callback)
  media?.addEventListener('change', callback)
  return () => {
    removeEventListener('beacon-theme-change', callback)
    removeEventListener('storage', callback)
    media?.removeEventListener('change', callback)
  }
}

// effectiveTheme is the theme on screen now.
export function effectiveTheme(): 'light' | 'dark' {
  const chosen = document.documentElement.dataset.theme
  if (chosen === 'light' || chosen === 'dark') return chosen
  return media?.matches ? 'dark' : 'light'
}

// useThemeVersion is the theme on screen, for an effect to depend on.
export function useThemeVersion(): 'light' | 'dark' {
  return useSyncExternalStore(subscribe, effectiveTheme, () => 'light')
}
