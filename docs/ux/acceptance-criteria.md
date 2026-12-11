# Usability acceptance criteria

**Status: defined; verified in part (see "Verification status" at the end).** A UI change is done only when the criteria it touches pass. Each criterion names how it is verified; all of them are verified again before release.

Verification methods: **E2E** = Playwright test against the real binary and a PyModbus server; **CT** = component test (Vitest, Testing Library); **A11Y** = automated axe check in Playwright; **SR** = manual screen reader pass; **UT** = moderated usability test with five first-time participants per persona, recorded in the plan; **REV** = documented review against the cited document.

## Learnability (beginners)

| ID | Criterion | Method |
| --- | --- | --- |
| L1 | J1: at least 4 of 5 first-time beginner participants read ten holding registers from a device within 3 minutes of first launch, without documentation or help from the moderator | UT |
| L2 | Entering `40001`, `#1` or `0` as start yields address 0 in the holding register table and shows the conversion before reading | CT, E2E |
| L3 | Every form field with a non-obvious meaning (unit identifier, timeouts, data type, word order) has inline help reachable by keyboard and screen reader | CT, REV |
| L4 | At least 4 of 5 beginner participants can explain, after J3, why a read timed out and what they changed to fix it | UT |

## Safety and truthfulness

| ID | Criterion | Method |
| --- | --- | --- |
| S1 | No write request reaches the server without write mode enabled and an explicit write action; verified at the server side | E2E |
| S2 | The review dialog shows connection, unit identifier, data table, address, current value with age, new value, raw data and function code for every write | CT, E2E |
| S3 | Initial focus in the review dialog is on *Cancel*; `Enter` immediately after opening does not write | CT |
| S4 | A write that times out, loses its connection after sending or receives exception 04 / 08 / 0B is shown as *Outcome unknown*, never as success or failure, and stays marked in the journal until a read-back | E2E |
| S5 | Exactly one request ADU is sent per write action, including double-click, `Enter` repeat and backend timeout | E2E |
| S6 | A value older than two poll intervals, or read before connection loss, is marked stale with text and icon within one poll interval | CT, E2E |
| S7 | In the usability test no participant performs an unintended write (wrong address or value) without noticing it in the review | UT |
| S8 | *Connected* and *Responding* are distinguishable: the header shows *Responding* only after a valid Modbus response | CT |

## Efficiency (practitioners and troubleshooters)

| ID | Criterion | Method |
| --- | --- | --- |
| E1 | Re-read the current range with one shortcut; start polling with at most two interactions | E2E |
| E2 | Connect with a saved device in at most two interactions from the start screen | E2E |
| E3 | Every command in the command palette is also available as a visible control | REV |
| E4 | From a failed request, the matching traffic log entry and frame inspector open in one interaction | E2E |
| E5 | Practitioner participants rate the efficiency of J2, J4 and J5 at least 4 of 5 on average (single ease question after each task) | UT |

## Feedback and errors

| ID | Criterion | Method |
| --- | --- | --- |
| F1 | Every user action shows a visible response within 100 ms; requests taking longer than 300 ms show progress | E2E |
| F2 | Every situation in the error table of [`workflows.md`](workflows.md) §5 shows what happened, the likely cause and one primary action; a test exists per row | CT, E2E |
| F3 | User input survives every error; no form is cleared by a failed request | CT |
| F4 | The UI distinguishes *backend unreachable* from *device unreachable* | E2E |

## Accessibility

| ID | Criterion | Method |
| --- | --- | --- |
| A1 | Zero serious or critical axe violations on every view, in light and dark theme | A11Y |
| A2 | Journeys J1, J2, J4 and J5 complete with keyboard only | E2E |
| A3 | Results of reads and writes are announced; unknown outcomes and connection loss are announced assertively; poll updates are not announced | CT, SR |
| A4 | J1 and J2 complete with NVDA + Firefox on Windows and VoiceOver + Safari on macOS | SR |
| A5 | All views work at 320 CSS px width and at 200 % zoom without horizontal page scrolling (tables scroll within their region) | E2E |
| A6 | Contrast requirements of [`design-system.md`](design-system.md) pass the automated contrast test in both themes | CT |
| A7 | With `prefers-reduced-motion: reduce`, no animation or highlight transition runs | E2E |

## Theming and consistency

| ID | Criterion | Method |
| --- | --- | --- |
| T1 | Every view renders in light and dark theme; the theme follows the system by default and the override persists across reloads | E2E |
| T2 | Status is conveyed by icon and text as listed in the status language table of [`design-system.md`](design-system.md) | CT, REV |
| T3 | UI text uses the vocabulary of [`GLOSSARY.md`](../../GLOSSARY.md) (no *slave*, *offset*, *tag*) | REV, automated text check |

## Verification status

Criteria verified so far, with the views they cover. Tests ran on Linux only (component tests in jsdom; end-to-end tests in Chromium and Firefox in the Playwright container).

| ID | Status | Verified by |
| --- | --- | --- |
| A1 | Passes for every existing view (start, new connection with and without errors, connection, lost connection, not found, session missing) in light and dark theme, for the reading workflow (125 values with an ambiguous start, exception response, invalid input, timeout, stale values), and for the writing workflow (write form, review dialog with 40 values and the broadcast warning, unknown outcome after a timeout with its read-back). Also for the diagnostics view (device identification of the regular objects, history with tracing on, the frame inspector with request and response fields) in both themes; and for the start screen with devices, the device list, the device editor with three points and its error summary, and the read section while polling; and for transient states: a read and a write in progress, a read and a write refused with exception 02, the *Enable writes?* and *Delete this device?* dialogs, and *Modbusly unreachable* | `web/tests/shell.spec.ts`, `web/tests/connection.spec.ts`; `web/tests/reading.spec.ts`; `web/tests/writing.spec.ts`; `web/tests/diagnostics.spec.ts`; `web/tests/devices.spec.ts`, `web/tests/polling.spec.ts`; `web/tests/states.spec.ts` |
| A5 | Passes at 320 CSS px and at 640 CSS px (200 % zoom of 1280 px) for every existing view, including the reading view with 125 values, whose table scrolls within its own focusable region, and the write review dialog with 40 values, which scrolls within the viewport. The diagnostics view with the history and the frame inspector passes at both widths; its tables scroll within focusable regions. The start screen with devices, the device list and editor, and the read section while polling pass at both widths. The transient states listed under A1 pass at 320 CSS px. | Same tests; `web/tests/diagnostics.spec.ts`; `web/tests/devices.spec.ts`, `web/tests/polling.spec.ts`; `web/tests/states.spec.ts` |
| A6 | Passes for both themes. | `web/src/test/contrast.test.ts` |
| L3 | Passes for the fields of the connection form (unit identifier, port, host, timeouts): visible help linked with `aria-describedby`. Data type and word order fields do not exist yet. | `connection-form.test.tsx`; review against workflows §1 |
| L2 | Passes: `40001`, `400001`, `#1` and `0` with holding registers selected each show "holding register at address 0 (#1)" before reading and send address 0; `40001` is offered as legacy reference (default) or address. | `notation.test.ts`, `read-form.test.ts`, `read-panel.test.tsx`; `web/tests/reading.spec.ts` against PyModbus |
| F1 | Passes in part: *Read* turns into a disabled *Reading…* with a spinner and a status line as soon as it is pressed, and stays so until the answer (shown for a device that does not answer). With the answer held: *Connecting…*, *Saving…*, *Writing…* in the review and a disabled *Disconnect* show progress until Modbusly or the device answers, and no result is shown before. The 100 ms and 300 ms bounds are not measured. | `read-panel.test.tsx`, `web/tests/reading.spec.ts`; `web/tests/confirmation.spec.ts` |
| S8 | Passes: *Responding* only with `responding: true` from the API, which the backend sets after a valid Modbus response. | `connection-status.test.tsx`, `connection-view.test.tsx` |
| T1 | Passes for every existing view: system default, override persisted across reloads. | `App.test.tsx`, `web/tests/shell.spec.ts` |
| T2 | Passes for connection states and write mode (icon and text), for stale read values (clock icon and "Stale: …" text), and for the write outcomes (Confirmed, Rejected, Accepted, Outcome unknown, Nothing was sent: icon and text). The results of the operation history and the frame inspector and the problems of frame fields show icon and text. Polling freshness shows *Live* (broadcast icon), *Paused while this tab is hidden* (pause icon) or *Stale* (clock icon) with text. | `connection-status.test.tsx`, `read-panel.test.tsx`, `write-panel.test.tsx` and review against the status language, `diagnostics-view.test.tsx` |
| T3 | Passes for the rendered text of every existing view, the reading and writing views and the review dialog included (automated check for *slave*, *master*, *offset*, *tag*, *opcode*, *telegram*, *packet*, *register number*, *PLC*, and *profile*). Also for the diagnostics view with device identification, history and frame inspector, and for the device views, the start screen and polling. | Component tests and `web/tests/shell.spec.ts`, `web/tests/reading.spec.ts`, `write-panel.test.tsx` and `web/tests/writing.spec.ts`, `diagnostics-view.test.tsx` and `web/tests/diagnostics.spec.ts` |
| F3 | Passes for the device form after validation errors and refusals by the backend (`devices.test.tsx`), and for the connection form (input kept after validation, connection and request errors, and navigation), for the read form after validation, Modbus and request errors, and for the write form after validation errors, cancelled reviews, every write outcome and values the backend refuses (not across navigation: leaving the connection page discards the read and write forms). Other forms follow. | `connection-form.test.tsx`, `read-panel.test.tsx`, `write-panel.test.tsx` |
| S1 | Passes: a connection starts read-only and shows no write form; enabling writes needs a confirmation and sends nothing to the device; with writes enabled, invalid input, *Cancel*, `Escape` and `Enter` right after the review opens send nothing. Verified at the server side with a TCP stub that records every request ADU (none received), and with PyModbus. The backend refuses writes in read-only mode. | `write-panel.test.tsx`; `web/tests/writing.spec.ts` |
| S2 | Passes: the review shows connection, unit identifier, data table and addresses, current value with its age or "not read", new value with its hexadecimal raw value (coils as ON/OFF with their bit) and function code, for single and multiple writes. | `write-panel.test.tsx`; `web/tests/writing.spec.ts` |
| S3 | Passes: focus is on *Cancel* when the review opens; `Enter` right after opening closes it and sends nothing (component test, and Chromium and Firefox in the keyboard-only J2 test). | `write-panel.test.tsx`; `web/tests/writing.spec.ts` |
| S4 | Passes in part: a write that times out, loses its connection after sending, or gets exception 04, 08 or 0B, and a write whose answer from Modbusly is missing, an internal error or not interpretable, is shown as *Outcome unknown*, never as success or failure, until dismissed; *Read current value* shows what the device holds. Timeout, connection loss and exception 04 end to end, and an acknowledgement that Modbusly sent but that never reached the page; the others in component tests. The journal does not exist in the UI yet, so "stays marked in the journal" is not verified. | `write-outcome.test.ts`, `write-panel.test.tsx`; `web/tests/writing.spec.ts`; `web/tests/confirmation.spec.ts` |
| S5 | Passes: exactly one request ADU per write action, counted at the device, for a double click on *Write*, and for a write without an answer within the response timeout (the backend does not repeat it); presses of *Write*, `Enter`, *Cancel* and `Escape` while a write is sent send nothing more (component test). | `write-panel.test.tsx`; `web/tests/writing.spec.ts` |
| A3 | Passes for poll updates: starting and stopping polling and failed poll reads are announced; values updated by a poll are not (the status region keeps the start message over many cycles). Passes in part for writes: confirmed, rejected, accepted and not-sent outcomes and read-backs are announced in a polite status region; an unknown outcome is an assertive alert (`role="alert"`). Read results. Not verified with a screen reader. | `write-panel.test.tsx`, `read-panel.test.tsx`, `polling.test.tsx`, `web/tests/polling.spec.ts` |
| E2 | Passes: from the start screen, *Connect…* next to a device opens the device's form with its settings and focus on *Connect*; `Enter` connects with the device's name and reference: two interactions, nothing sent before the second. | `saved-settings.test.tsx`; `web/tests/devices.spec.ts` against PyModbus |
| E1 | Passes in part: polling starts with one press of *Start polling* (with the default interval) or two (choosing an interval first). *Read again* re-reads the range shown with one press; there is no keyboard shortcut for it yet. | `polling.test.tsx`; `web/tests/polling.spec.ts` |
| S6 | Passes: while polling, values without an update for two intervals are marked *Stale* with icon and text within half a second (checked twice a second, well within one interval), and values read before a connection loss are stale as before. | `polling.test.tsx` (fake timers); `web/tests/polling.spec.ts` (connection loss) |
| A7 | Passes: polling has no highlight or transition; with `prefers-reduced-motion: reduce` no animation runs while values update. | `web/tests/polling.spec.ts` (`document.getAnimations()`) |
| E4 | Passes: below the technical details of a failed read (and of every read and write outcome), *Show in diagnostics* opens the matching history entry in the frame inspector in one interaction, with the request and response frames field by field when tracing was on. There is no live traffic log; the entry is the operation's history entry. | `diagnostics-view.test.tsx`; `web/tests/diagnostics.spec.ts` against a recording TCP stub, which also checks that the bytes shown are those the device received and sent |
| A2 | Passes in part: J1 and J2 complete with the keyboard only in Chromium and Firefox; of J4, choosing the interval, starting and stopping polling; of J5, creating a device with a saved read, connecting with it from the start screen and deleting it. The parts of J4 and J5 that do not exist yet (change highlight, saved reads in the connection, import) are not verified. | `web/tests/reading.spec.ts`, `web/tests/writing.spec.ts`, `web/tests/polling.spec.ts`, `web/tests/devices.spec.ts` |
| F4 | Passes: when Modbusly does not answer, the page shows *Lost contact with Modbusly. Is it still running?* and a read says *Modbusly did not answer*, while a device that does not answer is reported as a timeout naming the device's response timeout; the page recovers once Modbusly answers again, with the next refresh or *Retry*. | `App.test.tsx`, `read-panel.test.tsx`; `web/tests/states.spec.ts`, `web/tests/reading.spec.ts` |

All other criteria are not verified yet.
