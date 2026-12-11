import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { App } from '@/App'

/** Renders the whole app at path, as the browser would after loading it. */
export function renderApp(path = '/') {
  window.history.replaceState(null, '', path)
  const user = userEvent.setup()
  const result = render(<App />)
  return { user, ...result }
}

/** Words the UI must not use (criterion T3, GLOSSARY.md "Avoided terms"). */
export const avoidedTerms = /\b(slaves?|masters?|offsets?|tags?|opcodes?|telegrams?|packets?|register numbers?|PLC|profiles?)\b/i
