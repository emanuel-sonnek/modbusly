// Colour arithmetic for the contrast test: OKLCH token values to sRGB and
// WCAG 2.2 contrast ratios. Conversion matrices from Björn Ottosson, "A
// perceptual color space for image processing" (the OKLab definition CSS
// Color 4 uses).

/** Gamma-encoded sRGB channels, nominally 0–1. */
export type RGB = readonly [number, number, number]

/** Parses `oklch(L C H)`; L as a number 0–1, C and H as numbers. */
export function parseOklch(value: string): RGB {
  const match = /^oklch\(\s*([\d.]+)\s+([\d.]+)\s+([\d.]+)\s*\)$/.exec(value.trim())
  if (!match) {
    throw new Error(`not an opaque oklch() value: ${value}`)
  }
  const [l, c, h] = match.slice(1).map(Number) as [number, number, number]
  return oklchToSrgb(l, c, h)
}

function oklchToSrgb(l: number, c: number, hDegrees: number): RGB {
  const h = (hDegrees * Math.PI) / 180
  const a = c * Math.cos(h)
  const b = c * Math.sin(h)
  const l1 = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m1 = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s1 = (l - 0.0894841775 * a - 1.291485548 * b) ** 3
  const linear = [
    4.0767416621 * l1 - 3.3077115913 * m1 + 0.2309699292 * s1,
    -1.2684380046 * l1 + 2.6097574011 * m1 - 0.3413193965 * s1,
    -0.0041960863 * l1 - 0.7034186147 * m1 + 1.707614701 * s1,
  ] as const
  return [encode(linear[0]), encode(linear[1]), encode(linear[2])]
}

// sRGB transfer function (IEC 61966-2-1); the sign is kept so that
// out-of-gamut values stay detectable.
function encode(x: number): number {
  const v = Math.abs(x)
  const e = v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055
  return Math.sign(x) * e
}

function decode(x: number): number {
  return x <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4
}

/** Reports whether every channel lies within sRGB, allowing rounding. */
export function inGamut(c: RGB): boolean {
  return c.every((x) => x >= -0.001 && x <= 1.001)
}

/** Composites `top` with opacity `alpha` over `bottom`, as browsers do. */
export function over(top: RGB, alpha: number, bottom: RGB): RGB {
  const mix = (t: number, b: number) => t * alpha + b * (1 - alpha)
  return [mix(top[0], bottom[0]), mix(top[1], bottom[1]), mix(top[2], bottom[2])]
}

function luminance(c: RGB): number {
  const [r, g, b] = c.map((x) => decode(Math.min(1, Math.max(0, x)))) as [number, number, number]
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG 2.2 contrast ratio, 1–21. */
export function contrast(a: RGB, b: RGB): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (hi + 0.05) / (lo + 0.05)
}

/**
 * Returns the custom properties declared in the first rule whose selector
 * is exactly `selector`.
 */
export function readTokens(css: string, selector: string): Map<string, string> {
  const start = css.search(new RegExp(`^${selector.replace('.', '\\.')}\\s*\\{`, 'm'))
  if (start < 0) {
    throw new Error(`no rule for ${selector}`)
  }
  const body = css.slice(css.indexOf('{', start) + 1, css.indexOf('}', start))
  const tokens = new Map<string, string>()
  for (const [, name = '', value = ''] of body.matchAll(/--([\w-]+)\s*:\s*([^;]+);/g)) {
    tokens.set(name, value.trim())
  }
  return tokens
}
