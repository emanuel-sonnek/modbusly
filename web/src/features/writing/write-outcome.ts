// What a write attempt means for the device, in plain language
// (docs/ux/workflows.md §3 "Outcome" and §5). The outcome is the API's
// classification (docs/compliance.md §7); this module only explains it.
// Answers that never arrived or cannot be interpreted say nothing about the
// device, so they are unknown outcomes, never successes or failures.
import { ApiError, BackendUnreachableError } from '@/api/client'
import { isCoilFunction, type WriteOutcome, type WriteResult } from '@/api/writes'
import { formatExceptionCode } from '@/lib/exceptions'
import { functionNames, type WriteField } from '@/features/writing/write-form'

/** What the user can do next; the first action is the primary one. */
export type OutcomeAction =
  | { kind: 'readBack' }
  | { kind: 'writeAgain' }
  | { kind: 'edit'; field: WriteField }
  | { kind: 'useMultiple' }
  | { kind: 'dismiss' }

export interface OutcomeExplanation {
  outcome: WriteOutcome
  title: string
  /** Why it ended this way, or what is known about it. */
  cause: string
  /** Advice that follows from the outcome, if any. */
  advice: string | null
  actions: OutcomeAction[]
}

export interface OutcomeContext {
  unitId: number
  responseTimeoutMs: number
}

const UNKNOWN_TITLE = 'Outcome unknown: the device may or may not have applied this write.'
const UNKNOWN_ADVICE = 'Read the current values before writing again: writing again may apply the change twice.'
const NOT_SENT_TITLE = 'Nothing was sent: the device was not changed.'
const unknownActions: OutcomeAction[] = [{ kind: 'readBack' }, { kind: 'writeAgain' }, { kind: 'dismiss' }]

/** Explains a write the API handled, whatever the device did. */
export function explainWriteResult(result: WriteResult, ctx: OutcomeContext): OutcomeExplanation {
  const error = result.error
  switch (result.outcome) {
    case 'confirmed':
      return {
        outcome: 'confirmed',
        title: 'Confirmed: the device acknowledged the write.',
        cause: 'The device answered with the acknowledgement the specification defines for this write.',
        advice: 'An acknowledgement repeats what was sent. Read the values to see what the device holds now.',
        actions: [{ kind: 'readBack' }],
      }
    case 'accepted':
      return {
        outcome: 'accepted',
        title: 'Accepted: the device accepted the write but has not finished processing it.',
        cause: 'The device reported a long-running operation (exception 05, Acknowledge).',
        advice: 'Modbusly does not ask again on its own. Read the values later to see the result.',
        actions: [{ kind: 'readBack' }],
      }
    case 'rejected':
      return explainRejection(result, ctx)
    case 'notSent':
      if (error?.code === 'not_connected') {
        return {
          outcome: 'notSent',
          title: NOT_SENT_TITLE,
          cause: 'The connection is not open. Use Reconnect at the top of the page, then review the write again.',
          advice: null,
          actions: [],
        }
      }
      return {
        outcome: 'notSent',
        title: NOT_SENT_TITLE,
        cause:
          error?.code === 'cancelled'
            ? 'The page stopped waiting before Modbusly sent the write.'
            : 'Modbusly did not send the write. The technical details show the reason it reported.',
        advice: null,
        actions: [{ kind: 'writeAgain' }],
      }
    case 'unknown':
      return { outcome: 'unknown', title: UNKNOWN_TITLE, cause: unknownCause(result, ctx), advice: UNKNOWN_ADVICE, actions: unknownActions }
  }
}

function explainRejection(result: WriteResult, ctx: OutcomeContext): OutcomeExplanation {
  const fc = result.request.functionCode
  const single = fc === 5 || fc === 6
  const base = { outcome: 'rejected' as const, title: 'Rejected: the device refused the write. Nothing was changed.', advice: null }
  switch (result.error?.exceptionCode) {
    case 0x01:
      return {
        ...base,
        cause: single
          ? `The device does not support ${functionNames[fc]}. Many devices that lack it accept ${functionNames[isCoilFunction(fc) ? 15 : 16]} for one value.`
          : `The device does not support ${functionNames[fc]}.`,
        actions: single ? [{ kind: 'useMultiple' }] : [{ kind: 'edit', field: 'values' }],
      }
    case 0x02:
      return {
        ...base,
        cause:
          'The device has no data at this address, or the range goes beyond the addresses it provides. Check the address in its manual: a manual that counts from 1 lists address 0 as #1.',
        actions: [{ kind: 'edit', field: 'start' }],
      }
    case 0x03:
      return {
        ...base,
        cause: 'The device does not accept these values, or not this many in one write.',
        actions: [{ kind: 'edit', field: 'values' }],
      }
    case 0x06:
      return {
        ...base,
        cause: 'The device is busy with a long-running operation. Modbusly does not write again on its own; write again later.',
        actions: [{ kind: 'writeAgain' }],
      }
    case 0x0a:
      return {
        ...base,
        cause: `The gateway has no path for unit identifier ${String(ctx.unitId)}: it may be wrong, or not configured on the gateway. To use another one, disconnect and connect again with it.`,
        actions: [],
      }
    default:
      return {
        ...base,
        cause: 'The device’s manual may explain the exception code.',
        actions: [{ kind: 'edit', field: 'values' }],
      }
  }
}

function unknownCause(result: WriteResult, ctx: OutcomeContext): string {
  const error = result.error
  if (error === null) {
    return 'Modbusly reported no reason.'
  }
  if (error.code === 'exception' && error.exceptionCode !== null) {
    switch (error.exceptionCode) {
      case 0x04:
        return 'The device reported an internal failure while handling the write (exception 04).'
      case 0x08:
        return 'The device reported a memory parity error while handling the write (exception 08).'
      case 0x0b:
        return `The gateway reported that the device behind it did not answer (exception 0B). Unit identifier ${String(ctx.unitId)} may be wrong, or the device offline.`
      default:
        return `The device answered with exception ${formatExceptionCode(error.exceptionCode)}, which does not say whether it applied the write.`
    }
  }
  switch (error.code) {
    case 'timeout':
      return `No response within ${seconds(ctx.responseTimeoutMs)}. The device may have applied the write and its answer was lost, or it never received it. Unit identifier ${String(ctx.unitId)} may also be wrong.`
    case 'connection_lost':
      return 'The connection was lost after the write was sent.'
    case 'closed':
      return 'The connection was closed after the write was sent.'
    case 'cancelled':
      return 'The page stopped waiting for Modbusly after the write was sent.'
    case 'protocol_error':
      return `The device’s answer does not match the write${error.spec === null ? '' : ` (${error.spec})`}, so it is no acknowledgement.`
    default:
      return 'The write failed after it may have been sent.'
  }
}

/**
 * Explains a write whose request got no regular answer from the API. A
 * refusal (4xx, or 503 while Modbusly stops) happens before anything is
 * sent; anything else may have happened after the write was sent.
 */
export function explainWriteFailure(err: unknown): OutcomeExplanation {
  if (err instanceof ApiError && (err.status < 500 || err.code === 'shutting_down')) {
    return { outcome: 'notSent', title: NOT_SENT_TITLE, cause: refusalCause(err), advice: null, actions: [] }
  }
  let cause = 'The write may or may not have been sent: the outcome cannot be known from the answer.'
  if (err instanceof BackendUnreachableError) {
    cause = 'Modbusly did not answer, so whether it sent the write is unknown. Check that it is still running.'
  } else if (err instanceof ApiError) {
    cause = 'Modbusly reported an internal error, so whether it sent the write is unknown.'
  } else if (err instanceof TypeError) {
    cause = 'Modbusly sent an answer this page cannot interpret, so it is no acknowledgement.'
  }
  return { outcome: 'unknown', title: UNKNOWN_TITLE, cause, advice: UNKNOWN_ADVICE, actions: unknownActions }
}

function refusalCause(err: ApiError): string {
  switch (err.code) {
    case 'write_mode_read_only':
      return 'Writes are off for this connection. They may have been turned off in another tab.'
    case 'connection_not_found':
      return 'This connection no longer exists in this session. It may have been disconnected in another tab.'
    case 'session_required':
      return 'This page has no session with Modbusly. Open the link Modbusly printed at startup.'
    case 'shutting_down':
      return 'Modbusly is shutting down.'
    default:
      return `Modbusly refused the write: ${err.message}`
  }
}

function seconds(ms: number): string {
  return `${String(ms / 1000)} s`
}
