import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { afterEach, beforeEach, vi } from 'vitest'

// jsdom has no matchMedia; the theme follows it. Tests that need a dark
// system preference set window.__prefersDark before rendering.
declare global {
  interface Window {
    __prefersDark?: boolean
  }
}

// Radix measures popovers with ResizeObserver, which jsdom lacks.
class NoopResizeObserver {
  observe() {
    return undefined
  }
  unobserve() {
    return undefined
  }
  disconnect() {
    return undefined
  }
}

// jsdom 30 has <dialog> without showModal and close. This stand-in keeps
// the open state and fires close; that the rest of the page becomes inert
// is browser behaviour, which the end-to-end tests verify.
if (typeof HTMLDialogElement !== 'undefined' && !('showModal' in HTMLDialogElement.prototype)) {
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true
    },
    close(this: HTMLDialogElement) {
      if (this.open) {
        this.open = false
        this.dispatchEvent(new Event('close'))
      }
    },
  })
}

beforeEach(() => {
  // Tests in the node environment (the contrast test) have no DOM.
  if (typeof window === 'undefined') {
    return
  }
  vi.stubGlobal('ResizeObserver', NoopResizeObserver)
  window.__prefersDark = false
  vi.stubGlobal('matchMedia', (query: string) => ({
    matches: query === '(prefers-color-scheme: dark)' && window.__prefersDark === true,
    media: query,
    onchange: null,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    addListener: () => undefined,
    removeListener: () => undefined,
    dispatchEvent: () => false,
  }))
  window.history.replaceState(null, '', '/')
  window.localStorage.clear()
  document.documentElement.className = ''
})

// Vitest runs without globals, so Testing Library cannot register its own
// automatic cleanup.
afterEach(() => {
  if (typeof window !== 'undefined') {
    cleanup()
  }
  vi.unstubAllGlobals()
})
