// Technical details of one read or write, on demand: the transaction as the
// API reports it (request and response ADU, MBAP header included, TCP
// §3.1.3), the error classification and any deviation from the
// specification. Collapsed, so that the normal workflow shows no raw
// protocol detail; a link leads to the operation in the diagnostics view.
import { SearchCode } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Deviation, ModbusError, Transaction } from '@/api/transactions'
import { Link } from '@/components/link'
import { formatExceptionCode } from '@/lib/exceptions'
import { formatRoundTrip, formatTime } from '@/lib/time'

/** Lower-case hexadecimal as space-separated byte pairs: "00 07 00 00 …". */
export function formatADU(hex: string): string {
  return (hex.match(/.{1,2}/g) ?? []).join(' ')
}

interface TransactionDetailsProps {
  /** "FC 03 Read Holding Registers". */
  functionLabel: string
  /** What was asked for, for example "address 0, quantity 10". */
  requestLabel: string
  transaction: Transaction
  error: ModbusError | null
  deviations: Deviation[]
  /** The operation's entry in the diagnostics view, where its frames are shown field by field. */
  diagnostics?: { href: string; entry: number }
}

export function TransactionDetails({
  functionLabel,
  requestLabel,
  transaction: t,
  error,
  deviations,
  diagnostics,
}: TransactionDetailsProps) {
  return (
    <div className="space-y-2 text-sm">
    <details>
      <summary className="w-fit cursor-pointer rounded-sm">Technical details</summary>
      <dl className="mt-2 grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-[max-content_1fr]">
        <Detail term="Function">{functionLabel}</Detail>
        <Detail term="Request">{requestLabel}</Detail>
        {error !== null && (
          <>
            <Detail term="Error">{error.code}</Detail>
            {error.exceptionCode !== null && (
              <Detail term="Exception code">
                0x{formatExceptionCode(error.exceptionCode)}
                {error.exceptionName !== null && ` ${error.exceptionName}`} (APP §7)
              </Detail>
            )}
            {error.spec !== null && <Detail term="Rule">{error.spec}</Detail>}
            <Detail term="Message">{error.message}</Detail>
            <Detail term="Sent to the device">{error.sent ? 'yes' : 'no'}</Detail>
          </>
        )}
        <Detail term="Transaction identifier">{t.transactionId ?? '—'}</Detail>
        <Detail term="Unit identifier">{t.unitId ?? '—'}</Detail>
        <Detail term="Sent at">{t.sentAt === null ? 'not sent' : formatTime(t.sentAt)}</Detail>
        <Detail term="Received at">{t.receivedAt === null ? 'no response' : formatTime(t.receivedAt)}</Detail>
        <Detail term="Round trip">{t.roundTripMicros === null ? '—' : formatRoundTrip(t.roundTripMicros)}</Detail>
        <Detail term="Request ADU">{t.request === null ? '—' : formatADU(t.request)}</Detail>
        <Detail term="Response ADU">{t.response === null ? '—' : formatADU(t.response)}</Detail>
        {deviations.map((d, i) => (
          // Deviations have no identity of their own; the list never reorders.
          <Detail key={`${d.field}-${String(i)}`} term="Deviation">
            {d.field}: {d.detail} ({d.spec})
          </Detail>
        ))}
      </dl>
    </details>
      {/* Outside the collapsed details, so that the operation's frames are one
          interaction away (criterion E4). */}
      {diagnostics !== undefined && (
        <Link
          href={diagnostics.href}
          // The visible label starts the accessible name (WCAG 2.5.3); the
          // entry tells this link from that of another operation on the page.
          aria-label={`Show in diagnostics: entry #${String(diagnostics.entry)}`}
          className="inline-flex items-center gap-1.5 font-medium underline underline-offset-4"
        >
          <SearchCode aria-hidden="true" className="size-4" />
          Show in diagnostics
        </Link>
      )}
    </div>
  )
}

function Detail({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{term}</dt>
      <dd className="font-mono break-all tabular-nums">{children}</dd>
    </>
  )
}
