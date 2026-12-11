# Design system and accessibility

**Status: implemented in part.** The tokens are CSS variables in `web/src/tokens.css`, imported by `web/src/index.css` (Tailwind v4 `@theme`, shadcn/ui variable names), with the values below; `web/src/test/contrast.test.ts` verifies the requirements of this document for both themes on every `npm test`. The status language, the components the connection, reading and writing workflows use (including the radio group and the results table, and the confirmation dialogs and write outcome banners) and the motion rules are implemented; density, toasts and the command palette are not yet.

## Foundations

- **Component base**: shadcn/ui on Radix primitives, styled with Tailwind CSS v4 . Icons from Lucide.
- **Themes**: light and dark. Default follows `prefers-color-scheme`; *Settings → Theme* offers System, Light, Dark, stored in `localStorage` (a per-browser preference, not device data). The theme class is applied before first paint to avoid a flash. Implemented as a theme menu in the header, since the settings view does not exist yet; `web/public/theme-init.js` applies the class before first paint. Below the three choices, after a separator, the menu says "Stored in this browser only.": a muted note, not a menu item, so the arrow keys skip it, and the menu's description (`aria-describedby`), so screen readers announce it when the menu opens.
- **Density**: *Comfortable* (default) and *Compact* for tables; compact never reduces target sizes below 24 × 24 CSS px.

## Colour tokens

Semantic tokens only; components never use raw palette colours.

| Token | Use |
| --- | --- |
| `background`, `foreground` | Page |
| `card`, `card-foreground`, `popover`, `popover-foreground` | Raised surfaces |
| `muted`, `muted-foreground` | Secondary text, table stripes |
| `border`, `input`, `ring` | Borders, input outlines, focus ring |
| `primary`, `primary-foreground` | Primary actions (Connect, Read) |
| `secondary`, `accent` | Secondary actions, hover |
| `destructive`, `destructive-foreground` | Errors, rejected writes, disconnect |
| `success` | Confirmed write, responding connection |
| `warning` | Writes enabled, unknown outcome, exposure banner |
| `info` | Neutral notices, accepted (pending) writes |
| `stale` | Stale values (muted, never alone) |

Additional tokens: `destructive-muted`, `success-muted`, `warning-muted` and `info-muted` are the banner surfaces (foreground text, the status colour as icon and border); `destructive-foreground` is text on a solid destructive button; `sidebar`, `sidebar-foreground`, `sidebar-accent`, `sidebar-accent-foreground`, `sidebar-border` and `sidebar-ring` style the navigation.

Values (OKLCH; the source of truth is `web/src/tokens.css`):

| Token | Light | Dark |
| --- | --- | --- |
| `background` / `foreground` | `0.985 0.002 250` / `0.22 0.02 258` | `0.18 0.014 258` / `0.95 0.006 255` |
| `card` / `popover` | `1 0 0` / `1 0 0` | `0.215 0.016 258` / `0.235 0.016 258` |
| `primary` / `primary-foreground` | `0.47 0.15 258` / `0.99 0 0` | `0.74 0.12 252` / `0.18 0.03 258` |
| `secondary`, `muted` | `0.95 0.008 255` | `0.29 0.018 258`, `0.27 0.016 258` |
| `muted-foreground` | `0.47 0.02 258` | `0.75 0.016 255` |
| `accent` | `0.935 0.016 255` | `0.3 0.02 258` |
| `destructive` / `-muted` | `0.52 0.19 27` / `0.965 0.016 20` | `0.72 0.15 25` / `0.27 0.05 25` |
| `success` / `-muted` | `0.47 0.12 150` / `0.96 0.03 150` | `0.76 0.13 150` / `0.26 0.04 150` |
| `warning` / `-muted` | `0.5 0.105 65` / `0.96 0.04 85` | `0.82 0.13 80` / `0.27 0.04 80` |
| `info` / `-muted` | `0.5 0.11 245` / `0.96 0.016 245` | `0.76 0.1 245` / `0.26 0.04 245` |
| `stale` | `0.5 0.02 258` | `0.72 0.016 255` |
| `border` / `input` | `0.9 0.01 255` / `0.6 0.02 258` | `0.32 0.016 258` / `0.56 0.02 258` |
| `ring` | `0.47 0.15 258` | `0.74 0.12 252` |
| `sidebar` / `sidebar-accent` | `0.965 0.006 255` / `0.92 0.018 255` | `0.2 0.015 258` / `0.29 0.02 258` |

`input` is the outline of text fields and therefore meets 3:1 like any component boundary; `border` only separates regions. Buttons use solid fills (hover at 90 % opacity) so that their text contrast holds in every state.

Requirements, verified by the automated contrast test for both themes (implemented):

- Text and its background: at least 4.5:1 (WCAG 1.4.3); large text at least 3:1.
- Status colours used for icons, borders and focus ring against adjacent colours: at least 3:1 (WCAG 1.4.11).
- Dark theme is designed, not inverted: surfaces step up in lightness; status colours are adjusted per theme to keep contrast.
- Every token is an opaque colour within sRGB, so that what is measured is what browsers display.
- The test checks the pairs the components use: text tokens on every surface (background, card, popover, sidebar, muted, accent), each status colour as text on every surface, foreground and muted text on each banner surface, the status colour against its banner surface and the page (3:1), `input` and `ring` against every surface (3:1), and button text on solid and hovered fills.

## Typography

- UI text: system font stack; base size 16 px, tables 14 px minimum.
- Values, addresses, hex and frames: monospace with tabular figures so columns align.
- Headings follow the page structure: one `h1` per view, no skipped levels.

## Copy and type conventions

- Labels, captions and table heads are sentence case in the body face, never uppercase or letter-spaced.
- Monospace only for addresses, identifiers, values, figures and frames; names, modes and prose use the body face.
- No middle dot or dash as a separator in UI text: commas, colons or parentheses join facts (`127.0.0.1:502, unit 1`, `1000 (0x03E8)`). A dash stands only for an empty table cell.
- Fields keep one border width in every state; an invalid field adds a ring in the `destructive` colour instead of a thicker border.
- Transitions name their properties (colour, opacity, transform); none animates layout.

## Status language

Status is always **icon + text**, colour is a third cue, never the only one (WCAG 1.4.1).

| Status | Icon (Lucide) | Text | Token |
| --- | --- | --- | --- |
| Connecting | `Loader2` (spinning, static with reduced motion) | Connecting… | `muted` |
| Connected, no response yet | `Plug` | Connected, no response yet | `info` |
| Responding | `CheckCircle2` | Responding | `success` |
| Connection lost | `Unplug` | Connection lost | `destructive` |
| Read-only | `Lock` | Read-only | `muted` |
| Writes enabled | `LockOpen` | Writes enabled | `warning` |
| Write confirmed | `CheckCircle2` | Confirmed | `success` |
| Write rejected | `XCircle` | Rejected | `destructive` |
| Write accepted | `Clock` | Accepted, processing | `info` |
| Unknown outcome | `HelpCircle` | Outcome unknown | `warning` |
| Stale value | `Clock` | stale | `stale` |
| Protocol deviation | `AlertTriangle` | Deviation | `warning` |
| Exposed on network | `Globe` | Exposed on the network | `warning` |

## Components

| Need | Component | Notes |
| --- | --- | --- |
| Actions | Button (default, secondary, outline, ghost, destructive) | Icon-only buttons have an `aria-label` and a tooltip |
| Write review, enabling writes | AlertDialog | Initial focus on *Cancel*; Escape cancels; focus returns to the trigger. Implemented as `ModalDialog` on the native `<dialog>` element with `role="alertdialog"`, because Radix's AlertDialog injects a `<style>` element that the Content-Security-Policy blocks; `showModal()` makes the page inert. While a write is sent, Escape and *Cancel* do nothing |
| Forms | Input, Select, Switch, Label, Form messages | Every input has a visible label; errors linked with `aria-describedby` |
| Data | Table (TanStack Table, shadcn/ui Data Table pattern) | Native `<table>`, `<th scope="col">`, caption |
| Navigation | Sidebar, Tabs, Command palette | Tabs follow the ARIA tabs pattern from Radix |
| Feedback | Alert / banner, Toast, Badge, Progress | Persistent banners for unknown outcomes and lost connections; toasts only for confirmations that need no action |
| Details | Collapsible, Tooltip, Sheet | Tooltips never hold information that is unavailable otherwise |

New shadcn/ui components that bring a dependency (for example a toast or command palette package) are added only with a recorded reason.

## Motion

Value-change highlights fade within 1 s; nothing flashes more than three times per second (WCAG 2.3.1). `prefers-reduced-motion: reduce` disables highlights, spinners and transitions, replacing them with static indicators. Implemented globally in `web/src/index.css`: with reduced motion, animations and transitions end at once, so spinners stand still and menus appear without animation. A pressed button moves down 1 px only without reduced motion (`motion-safe:` in `web/src/components/ui/button.tsx`).

## Accessibility requirements

Target: **WCAG 2.2 level AA**.

Structure and semantics:

- `lang` on `<html>`, landmarks (`header`, `nav`, `main`), a skip link to the main content, one `h1` per view.
- Native elements first: buttons are `<button>`, tables are `<table>`; ARIA only where HTML has no equivalent.

Keyboard:

- Every function is reachable and operable by keyboard in a logical order; no positive `tabindex`; no keyboard traps; dialogs trap focus and return it on close.
- Visible focus indicator using the `ring` token on every focusable element (WCAG 2.4.7, 2.4.11 not obscured by sticky headers).
- Shortcuts always use a modifier (WCAG 2.1.4) and are discoverable in Settings and tooltips.
- Results tables: arrow-key cell navigation is an enhancement on top of a normal tab order; editing starts with `Enter` and ends with `Enter` / `Escape`.

Forms and errors:

- Labels visible and programmatically associated; required fields marked in text, not only by colour or asterisk.
- On submit with errors, focus moves to an error summary that links to each field.

Dynamic content:

- Results of user actions (read finished, write outcome) are announced in a polite live region; connection loss and unknown write outcomes in an assertive one.
- Poll updates are **not** announced (they would flood screen reader users); the Live/Stale badge text changes are announced once.

Layout and vision:

- Reflow at 320 CSS px width and 200 % zoom without loss of function; only data tables scroll horizontally, inside their own region.
- Target size at least 24 × 24 CSS px (WCAG 2.5.8).
- Text spacing overrides do not break layouts (WCAG 1.4.12).

Verification (details in [`acceptance-criteria.md`](acceptance-criteria.md)): automated axe checks on every view in both themes; component tests querying by role and name; keyboard-only Playwright journeys; manual screen reader passes with NVDA (Windows, Firefox) and VoiceOver (macOS, Safari).
