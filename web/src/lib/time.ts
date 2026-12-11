// Formatting of times and ages for freshness information. Times follow the
// browser's locale; the API's timestamps are RFC 3339 UTC.

const timeFormat = new Intl.DateTimeFormat(undefined, {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  fractionalSecondDigits: 3,
})

/** The local time of an RFC 3339 timestamp, with milliseconds: "12:00:01.004". */
export function formatTime(iso: string): string {
  return timeFormat.format(new Date(iso))
}

/** How long ago `iso` was at `now`: "just now", "42 s ago", "3 min ago", "2 h ago". */
export function formatAge(iso: string, now: number): string {
  // A clock that is behind the server's (exposed mode, another machine)
  // would give a negative age.
  const seconds = Math.max(0, Math.floor((now - Date.parse(iso)) / 1000))
  if (seconds < 2) {
    return 'just now'
  }
  if (seconds < 60) {
    return `${String(seconds)} s ago`
  }
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) {
    return `${String(minutes)} min ago`
  }
  return `${String(Math.floor(minutes / 60))} h ago`
}

/** A round trip in microseconds as milliseconds: "4.2 ms". */
export function formatRoundTrip(micros: number): string {
  return `${(micros / 1000).toFixed(1)} ms`
}
