// The schedule of a poll (GLOSSARY.md "Poll"; ADR 0004): one cycle at a
// time, never overlapping. A cycle starts at the beginning and then on
// every interval after the first one; a cycle that is still running when
// the next is due makes the poller skip it and count it, so a slow device
// gets at most one request per answer. While the page is hidden the poller
// pauses instead of polling unseen, and resumes with a cycle when the page
// is shown again. stop() ends it and aborts the cycle in flight.

/** What the poller needs from the browser; tests pass fakes. */
export interface PollerEnvironment {
  now: () => number
  setTimeout: (callback: () => void, ms: number) => number
  clearTimeout: (id: number) => void
  hidden: () => boolean
  /** Calls onChange whenever hidden() may have changed; returns the unsubscribe function. */
  onVisibilityChange: (onChange: () => void) => () => void
}

export const browserEnvironment: PollerEnvironment = {
  now: () => performance.now(),
  setTimeout: (callback, ms) => window.setTimeout(callback, ms),
  clearTimeout: (id) => {
    window.clearTimeout(id)
  },
  hidden: () => document.visibilityState === 'hidden',
  onVisibilityChange: (onChange) => {
    document.addEventListener('visibilitychange', onChange)
    return () => {
      document.removeEventListener('visibilitychange', onChange)
    }
  },
}

export interface PollerOptions {
  intervalMs: number
  /**
   * Runs one cycle. Resolves true to go on, false to stop. A rejection
   * stops the poller as well. The signal is aborted when the poller stops
   * during the cycle.
   */
  run: (signal: AbortSignal) => Promise<boolean>
  /** Called with the total of skipped cycles whenever it grows. */
  onSkipped?: (total: number) => void
  /** Called when the poller pauses (page hidden) or resumes. */
  onPausedChange?: (paused: boolean) => void
  /** Called once when the poller ends by itself: run resolved false or rejected. Not called after stop(). */
  onEnded?: (error?: unknown) => void
  environment?: PollerEnvironment
}

export interface Poller {
  /** Ends the poller and aborts the cycle in flight. Idempotent. */
  stop: () => void
}

export function startPoller(options: PollerOptions): Poller {
  const { intervalMs, run, onSkipped, onPausedChange, onEnded } = options
  const env = options.environment ?? browserEnvironment
  if (!(intervalMs > 0)) {
    throw new RangeError('startPoller: intervalMs must be positive')
  }

  let stopped = false
  let timer: number | null = null
  let inFlight: AbortController | null = null
  let paused = false
  let skipped = 0

  function setPaused(next: boolean) {
    if (paused !== next) {
      paused = next
      onPausedChange?.(next)
    }
  }

  function end(error?: unknown) {
    if (stopped) {
      return
    }
    stop()
    onEnded?.(error)
  }

  async function cycle() {
    timer = null
    if (stopped) {
      return
    }
    if (env.hidden()) {
      setPaused(true)
      return
    }
    setPaused(false)
    const controller = new AbortController()
    inFlight = controller
    const started = env.now()
    let goOn: boolean
    try {
      goOn = await run(controller.signal)
    } catch (err) {
      inFlight = null
      if (!controller.signal.aborted) {
        end(err)
      }
      return
    } finally {
      if (inFlight === controller) {
        inFlight = null
      }
    }
    // stop() during the cycle aborted its signal.
    if (controller.signal.aborted) {
      return
    }
    if (!goOn) {
      end()
      return
    }
    // The next cycle is due on the first interval boundary after this one
    // ended; the boundaries passed meanwhile are skipped.
    const elapsed = env.now() - started
    const intervals = Math.floor(elapsed / intervalMs) + 1
    if (intervals > 1) {
      skipped += intervals - 1
      onSkipped?.(skipped)
    }
    schedule(Math.max(0, started + intervals * intervalMs - env.now()))
  }

  function schedule(ms: number) {
    timer = env.setTimeout(() => {
      void cycle()
    }, ms)
  }

  const unsubscribe = env.onVisibilityChange(() => {
    if (stopped) {
      return
    }
    if (env.hidden()) {
      // The cycle in flight finishes; the next one waits for the page.
      if (timer !== null) {
        env.clearTimeout(timer)
        timer = null
        setPaused(true)
      }
      return
    }
    if (paused && inFlight === null && timer === null) {
      void cycle()
    }
  })

  function stop() {
    if (stopped) {
      return
    }
    stopped = true
    if (timer !== null) {
      env.clearTimeout(timer)
      timer = null
    }
    inFlight?.abort()
    inFlight = null
    unsubscribe()
  }

  void cycle()
  return { stop }
}
