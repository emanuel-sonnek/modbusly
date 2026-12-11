// @vitest-environment node
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { contrast, inGamut, over, parseOklch, readTokens, type RGB } from '@/test/color'

// Acceptance criterion A6: the contrast requirements of
// docs/ux/design-system.md hold for the token pairs the components use, in
// both themes. Text needs 4.5:1 (WCAG 1.4.3); icons, input borders and the
// focus ring need 3:1 against adjacent colours (WCAG 1.4.11).

const TEXT = 4.5
const NON_TEXT = 3

type Pair = readonly [foreground: string, background: string, minimum: number]

const surfaces = ['background', 'card', 'popover', 'sidebar'] as const

const pairs: Pair[] = [
  ...surfaces.map((s): Pair => ['foreground', s, TEXT]),
  ...surfaces.map((s): Pair => ['muted-foreground', s, TEXT]),
  ['muted-foreground', 'muted', TEXT],
  ['muted-foreground', 'accent', TEXT],
  ['primary-foreground', 'primary', TEXT],
  ['secondary-foreground', 'secondary', TEXT],
  ['accent-foreground', 'accent', TEXT],
  ['sidebar-accent-foreground', 'sidebar-accent', TEXT],
  ['destructive-foreground', 'destructive', TEXT],
  ['primary', 'background', TEXT],
  // Status text (icon + text in the status language table) on every surface.
  ...['destructive', 'success', 'warning', 'info', 'stale'].flatMap((status) =>
    [...surfaces, 'sidebar-accent'].map((s): Pair => [status, s, TEXT]),
  ),
  // Banners: foreground and muted text on the tinted surface, the status
  // colour as icon and border on it.
  ...['destructive', 'success', 'warning', 'info'].flatMap((status): Pair[] => [
    ['foreground', `${status}-muted`, TEXT],
    ['muted-foreground', `${status}-muted`, TEXT],
    [status, `${status}-muted`, NON_TEXT],
    [status, 'background', NON_TEXT],
  ]),
  ...surfaces.map((s): Pair => ['input', s, NON_TEXT]),
  ...surfaces.map((s): Pair => ['ring', s, NON_TEXT]),
  ['sidebar-ring', 'sidebar', NON_TEXT],
]

// Read from disk: Vitest replaces CSS imports, ?raw included, with an empty
// string.
const css = readFileSync(new URL('../tokens.css', import.meta.url), 'utf8')

const themes = {
  light: readTokens(css, ':root'),
  // Dark overrides the colour tokens; everything else is inherited.
  dark: new Map([...readTokens(css, ':root'), ...readTokens(css, '.dark')]),
}

function colour(tokens: Map<string, string>, name: string): RGB {
  const value = tokens.get(name)
  if (value === undefined) {
    throw new Error(`token --${name} is not defined`)
  }
  return parseOklch(value)
}

describe.each(Object.entries(themes))('%s theme tokens', (_, tokens) => {
  const colours = [...tokens.keys()].filter((name) => name !== 'radius')

  it.each(colours)('--%s is an opaque colour within sRGB', (name) => {
    expect(inGamut(colour(tokens, name))).toBe(true)
  })

  it.each(pairs)('--%s on --%s reaches %s:1', (fg, bg, minimum) => {
    expect(contrast(colour(tokens, fg), colour(tokens, bg))).toBeGreaterThanOrEqual(minimum)
  })

  // Hovered buttons: the fill at 90 % opacity over the page.
  it.each([
    ['primary-foreground', 'primary'],
    ['destructive-foreground', 'destructive'],
  ])('keeps --%s readable on hovered --%s', (fg, fill) => {
    const hovered = over(colour(tokens, fill), 0.9, colour(tokens, 'background'))
    expect(contrast(colour(tokens, fg), hovered)).toBeGreaterThanOrEqual(TEXT)
  })
})

describe('contrast()', () => {
  it('matches the WCAG reference values for black and white', () => {
    expect(contrast([0, 0, 0], [1, 1, 1])).toBeCloseTo(21, 5)
    expect(contrast([1, 1, 1], [1, 1, 1])).toBeCloseTo(1, 5)
  })

  it('converts oklch() white and black to sRGB white and black', () => {
    expect(parseOklch('oklch(1 0 0)').map((x) => Number(x.toFixed(3)))).toEqual([1, 1, 1])
    expect(parseOklch('oklch(0 0 0)').map((x) => Number(x.toFixed(3)))).toEqual([0, 0, 0])
  })

  it('flags a saturated colour outside sRGB', () => {
    expect(inGamut(parseOklch('oklch(0.6 0.4 145)'))).toBe(false)
  })
})
