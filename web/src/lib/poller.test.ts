import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { startPoller, type PollerEnvironment } from '@/lib/poller'

/** A fake browser: Vitest's fake timers for time, and a visibility flag the test switches. */
function fakeEnvironment() {
  let hidden = false
  const listeners = new Set<() => void>()
  const env: PollerEnvironment = {
    now: () => Date.now(),
    setTimeout: (callback, ms) => window.setTimeout(callback, ms),
    clearTimeout: (id) => {
      window.clearTimeout(id)
    },
    hidden: () => hidden,
    onVisibilityChange: (onChange) => {
      listeners.add(onChange)
      return () => listeners.delete(onChange)
    },
  }
  return {
    env,
    listeners,
    setHidden(next: boolean) {
      hidden = next
      for (const l of listeners) {
        l()
      }
    },
  }
}

/** A cycle the test finishes by hand, recording when each started. */
function manualRun() {
  const starts: number[] = []
  const signals: AbortSignal[] = []
  let finish: ((goOn: boolean) => void) | null = null
  let fail: ((err: unknown) => void) | null = null
  const run = vi.fn((signal: AbortSignal) => {
    starts.push(Date.now())
    signals.push(signal)
    return new Promise<boolean>((resolve, reject) => {
      finish = resolve
      fail = reject
    })
  })
  return {
    run,
    starts,
    signals,
    finish: async (goOn = true) => {
      const f = finish
      finish = null
      f?.(goOn)
      await vi.advanceTimersByTimeAsync(0)
    },
    fail: async (err: unknown) => {
      const f = fail
      fail = null
      f?.(err)
      await vi.advanceTimersByTimeAsync(0)
    },
  }
}

describe('startPoller', () => {
  beforeEach(() => {
    vi.useFakeTimers({ now: 0 })
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('runs the first cycle at once and then one per interval', async () => {
    const { env } = fakeEnvironment()
    const cycle = manualRun()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, environment: env })

    expect(cycle.starts).toEqual([0])
    await vi.advanceTimersByTimeAsync(40)
    await cycle.finish()
    await vi.advanceTimersByTimeAsync(959)
    expect(cycle.starts).toEqual([0])
    await vi.advanceTimersByTimeAsync(1)
    expect(cycle.starts).toEqual([0, 1000])
    await cycle.finish()
    await vi.advanceTimersByTimeAsync(1000)
    expect(cycle.starts).toEqual([0, 1000, 2000])
    poller.stop()
  })

  it('never starts a cycle while one is running, and counts the intervals it skips', async () => {
    const { env } = fakeEnvironment()
    const cycle = manualRun()
    const onSkipped = vi.fn()
    const poller = startPoller({ intervalMs: 500, run: cycle.run, onSkipped, environment: env })

    // A device that takes 1.7 s to answer: the boundaries at 0.5, 1.0 and
    // 1.5 s pass while the first cycle runs.
    await vi.advanceTimersByTimeAsync(1700)
    expect(cycle.run).toHaveBeenCalledTimes(1)
    await cycle.finish()
    expect(onSkipped).toHaveBeenLastCalledWith(3)
    expect(cycle.run).toHaveBeenCalledTimes(1)

    // The next cycle starts on the next boundary, 2.0 s.
    await vi.advanceTimersByTimeAsync(299)
    expect(cycle.run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(cycle.starts).toEqual([0, 2000])

    // A quick answer skips nothing more.
    await cycle.finish()
    await vi.advanceTimersByTimeAsync(500)
    expect(cycle.starts).toEqual([0, 2000, 2500])
    expect(onSkipped).toHaveBeenCalledTimes(1)
    poller.stop()
  })

  it('stop() ends polling, aborts the cycle in flight and ignores its late result', async () => {
    const { env, listeners } = fakeEnvironment()
    const cycle = manualRun()
    const onEnded = vi.fn()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, onEnded, environment: env })

    poller.stop()
    expect(cycle.signals[0]?.aborted).toBe(true)
    expect(listeners.size).toBe(0)
    await cycle.finish()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(cycle.run).toHaveBeenCalledTimes(1)
    expect(onEnded).not.toHaveBeenCalled()
    expect(vi.getTimerCount()).toBe(0)
    poller.stop()
  })

  it('stop() between cycles clears the pending timer', async () => {
    const { env } = fakeEnvironment()
    const cycle = manualRun()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, environment: env })
    await cycle.finish()
    expect(vi.getTimerCount()).toBe(1)
    poller.stop()
    expect(vi.getTimerCount()).toBe(0)
    await vi.advanceTimersByTimeAsync(5000)
    expect(cycle.run).toHaveBeenCalledTimes(1)
  })

  it('ends by itself when a cycle says so or fails, and reports it once', async () => {
    const { env, listeners } = fakeEnvironment()
    const cycle = manualRun()
    const onEnded = vi.fn()
    startPoller({ intervalMs: 1000, run: cycle.run, onEnded, environment: env })
    await cycle.finish(false)
    expect(onEnded).toHaveBeenCalledExactlyOnceWith(undefined)
    expect(listeners.size).toBe(0)
    await vi.advanceTimersByTimeAsync(5000)
    expect(cycle.run).toHaveBeenCalledTimes(1)

    const failing = manualRun()
    const onFailed = vi.fn()
    startPoller({ intervalMs: 1000, run: failing.run, onEnded: onFailed, environment: env })
    const error = new Error('Modbusly did not answer')
    await failing.fail(error)
    expect(onFailed).toHaveBeenCalledExactlyOnceWith(error)
    await vi.advanceTimersByTimeAsync(5000)
    expect(failing.run).toHaveBeenCalledTimes(1)
  })

  it('pauses while the page is hidden and resumes with a cycle when it is shown', async () => {
    const page = fakeEnvironment()
    const cycle = manualRun()
    const onPausedChange = vi.fn()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, onPausedChange, environment: page.env })
    await cycle.finish()

    page.setHidden(true)
    expect(onPausedChange).toHaveBeenLastCalledWith(true)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(cycle.run).toHaveBeenCalledTimes(1)

    page.setHidden(false)
    expect(onPausedChange).toHaveBeenLastCalledWith(false)
    expect(cycle.starts).toEqual([0, 60_000])
    poller.stop()
  })

  it('lets a cycle in flight finish when the page is hidden, then pauses', async () => {
    const page = fakeEnvironment()
    const cycle = manualRun()
    const onPausedChange = vi.fn()
    const onSkipped = vi.fn()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, onPausedChange, onSkipped, environment: page.env })

    page.setHidden(true)
    expect(cycle.signals[0]?.aborted).toBe(false)
    await cycle.finish()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(cycle.run).toHaveBeenCalledTimes(1)
    expect(onPausedChange).toHaveBeenLastCalledWith(true)

    page.setHidden(false)
    expect(cycle.run).toHaveBeenCalledTimes(2)
    // Time spent paused is not counted as skipped cycles.
    expect(onSkipped).not.toHaveBeenCalled()
    poller.stop()
  })

  it('starts paused on a hidden page', async () => {
    const page = fakeEnvironment()
    page.setHidden(true)
    const cycle = manualRun()
    const poller = startPoller({ intervalMs: 1000, run: cycle.run, environment: page.env })
    await vi.advanceTimersByTimeAsync(5000)
    expect(cycle.run).not.toHaveBeenCalled()
    page.setHidden(false)
    expect(cycle.run).toHaveBeenCalledTimes(1)
    poller.stop()
  })

  it('refuses an interval that is not positive', () => {
    const { env } = fakeEnvironment()
    expect(() => startPoller({ intervalMs: 0, run: () => Promise.resolve(true), environment: env })).toThrow(RangeError)
  })
})
