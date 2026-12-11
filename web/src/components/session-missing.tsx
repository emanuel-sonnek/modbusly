/**
 * Shown when the API answers 401: the browser has no session, because it
 * did not open the launch link or Modbusly was restarted since
 * (workflows §5, "Session missing or expired"; ADR 0001).
 */
export function SessionMissing() {
  return (
    <section aria-labelledby="view-title" className="space-y-4">
      <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
        Open Modbusly with its launch link
      </h1>
      <p>This page needs the link Modbusly printed when it started. Without it, Modbusly does not let the page in.</p>
      <ol className="list-decimal space-y-2 pl-6">
        <li>
          Find the terminal or log where Modbusly runs. At startup it prints a line such as{' '}
          <code className="font-mono text-sm break-all">http://127.0.0.1:7502/session?token=…</code>
        </li>
        <li>Open that link in this browser. It starts a session and brings you back here.</li>
      </ol>
      <p className="text-muted-foreground">
        The link changes each time Modbusly starts, unless a fixed token is set with{' '}
        <code className="font-mono text-sm">MODBUSLY_TOKEN</code>. After a restart, open the new link. A session also
        ends after 12 hours without use.
      </p>
    </section>
  )
}
