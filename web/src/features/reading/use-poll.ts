// Polling of one range (docs/ux/workflows.md §2 Polling, ADR 0004): reads
// only, started and stopped by the user, one request at a time. The poller
// runs while the component that uses this hook is mounted; leaving the
// connection or closing the tab ends it.
import { useEffect, useEffectEvent, useState } from 'react'
import { readTable, type ReadRequest, type ReadResult } from '@/api/reads'
import { startPoller } from '@/lib/poller'
import { nextSequence } from '@/lib/values-snapshot'

/** The intervals offered, in milliseconds. 0.5 s is the shortest, to keep the load on a device bounded. */
export const pollIntervals = [500, 1000, 2000, 5000, 10_000, 30_000, 60_000] as const
export type PollInterval = (typeof pollIntervals)[number]
export const defaultPollInterval: PollInterval = 1000

/** After this many failed reads in a row, polling stops instead of asking a device that does not answer. */
export const maxFailuresInARow = 3

/** Why polling ended. */
export type PollStop =
  /** Stop polling was pressed. */
  | 'user'
  /** The connection is not open: lost, closed or reconnecting. */
  | 'connection'
  /** The device answered with an exception; asking again would get the same answer. */
  | 'exception'
  /** maxFailuresInARow reads failed (timeouts, protocol or transport errors). */
  | 'failures'
  /** The request did not reach the device: Modbusly did not answer, or refused it. */
  | 'request'

/** What one cycle's outcome means for the poll: go on, go on after a failure, or stop. */
export type CycleVerdict = 'ok' | 'failed' | Exclude<PollStop, 'user' | 'failures'>

export type CycleOutcome =
  | { kind: 'result'; attempt: number; result: ReadResult }
  | { kind: 'error'; attempt: number; error: unknown }

export interface PollRun {
  request: ReadRequest
  intervalMs: PollInterval
}

export interface PollState {
  /** The running poll, or null. */
  run: PollRun | null
  /** Cycles skipped because the previous read was still running. */
  skipped: number
  /** Paused while the page is hidden. */
  paused: boolean
  /** Why the last poll ended, until the next one starts. */
  stopped: PollStop | null
}

/**
 * Runs a poll of the connection. onCycle sees every outcome and decides
 * whether polling goes on; its values and errors are the caller's to show.
 */
export function usePoll(connectionId: string, onCycle: (outcome: CycleOutcome) => CycleVerdict) {
  // A new object per start, so that the effect restarts even for the same range.
  const [run, setRun] = useState<(PollRun & { id: number }) | null>(null)
  const [skipped, setSkipped] = useState(0)
  const [paused, setPaused] = useState(false)
  const [stopped, setStopped] = useState<PollStop | null>(null)

  const cycle = useEffectEvent(onCycle)

  useEffect(() => {
    if (run === null) {
      return
    }
    let failuresInARow = 0
    const end = (reason: PollStop) => {
      setRun((current) => (current === run ? null : current))
      setStopped(reason)
    }
    const poller = startPoller({
      intervalMs: run.intervalMs,
      run: async (signal) => {
        const attempt = nextSequence()
        let outcome: CycleOutcome
        try {
          outcome = { kind: 'result', attempt, result: await readTable(connectionId, run.request, signal) }
        } catch (error) {
          outcome = { kind: 'error', attempt, error }
        }
        if (signal.aborted) {
          // Stopped meanwhile: the outcome belongs to no poll any more.
          return false
        }
        const verdict = cycle(outcome)
        if (verdict === 'ok') {
          failuresInARow = 0
          return true
        }
        if (verdict === 'failed') {
          failuresInARow += 1
          if (failuresInARow < maxFailuresInARow) {
            return true
          }
          end('failures')
          return false
        }
        end(verdict)
        return false
      },
      onSkipped: setSkipped,
      onPausedChange: setPaused,
    })
    // Ends the poll when it is stopped, restarted, or the page leaves the
    // connection; a read in flight is aborted (sent once at most, never
    // again).
    return () => {
      poller.stop()
    }
  }, [run, connectionId])

  function start(request: ReadRequest, intervalMs: PollInterval) {
    setSkipped(0)
    setPaused(false)
    setStopped(null)
    setRun({ id: nextSequence(), request, intervalMs })
  }

  function stop(reason: PollStop = 'user') {
    if (run !== null) {
      setRun(null)
      setStopped(reason)
    }
  }

  const state: PollState = { run, skipped, paused, stopped }
  return { state, start, stop }
}
