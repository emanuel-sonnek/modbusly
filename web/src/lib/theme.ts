// Theme preference (docs/ux/design-system.md, Foundations): System, Light
// or Dark, stored per browser in localStorage. public/theme-init.js applies
// the same rule before the first paint; keep the two in step.
import { useCallback, useEffect, useSyncExternalStore } from 'react'

export type ThemePreference = 'system' | 'light' | 'dark'

export const THEME_STORAGE_KEY = 'modbusly.theme'
const DARK_QUERY = '(prefers-color-scheme: dark)'
const CHANGE = 'modbusly:theme'

function readPreference(): ThemePreference {
  try {
    const v = window.localStorage.getItem(THEME_STORAGE_KEY)
    return v === 'light' || v === 'dark' ? v : 'system'
  } catch {
    // Storage can be unavailable (privacy settings); follow the system.
    return 'system'
  }
}

function systemPrefersDark(): boolean {
  return window.matchMedia(DARK_QUERY).matches
}

function subscribe(onChange: () => void): () => void {
  const media = window.matchMedia(DARK_QUERY)
  media.addEventListener('change', onChange)
  window.addEventListener('storage', onChange)
  window.addEventListener(CHANGE, onChange)
  return () => {
    media.removeEventListener('change', onChange)
    window.removeEventListener('storage', onChange)
    window.removeEventListener(CHANGE, onChange)
  }
}

export function resolveTheme(preference: ThemePreference, prefersDark: boolean): 'light' | 'dark' {
  return preference === 'system' ? (prefersDark ? 'dark' : 'light') : preference
}

/**
 * The stored preference and a setter. Applies the resulting theme to the
 * document and follows system changes and other tabs.
 */
export function useTheme(): [ThemePreference, (p: ThemePreference) => void] {
  const preference = useSyncExternalStore(subscribe, readPreference)
  const prefersDark = useSyncExternalStore(subscribe, systemPrefersDark)
  const resolved = resolveTheme(preference, prefersDark)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', resolved === 'dark')
  }, [resolved])

  const setPreference = useCallback((p: ThemePreference) => {
    try {
      if (p === 'system') {
        window.localStorage.removeItem(THEME_STORAGE_KEY)
      } else {
        window.localStorage.setItem(THEME_STORAGE_KEY, p)
      }
    } catch {
      // Not stored; the choice lasts until the page is reloaded.
    }
    window.dispatchEvent(new Event(CHANGE))
  }, [])

  return [preference, setPreference]
}
