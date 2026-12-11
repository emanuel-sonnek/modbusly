// The frame inspector (workflows §6, wireframe W6): one history entry with
// what happened in plain language, the precise error, and every
// transaction's request and response ADU field by field, as the backend
// annotated them, each with its bytes and specification section. Fields
// that break a rule are marked with an icon and text.
import { Loader2, TriangleAlert } from 'lucide-react'
import type { ReactNode } from 'react'
import { ApiError } from '@/api/client'
import type { FrameField, HistoryEntry, HistoryTransaction } from '@/api/diagnostics'
import { formatADU } from '@/components/transaction-details'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { operationLabel, resultSummary, targetLabel } from '@/features/diagnostics/describe'
import { useHistoryEntry } from '@/features/diagnostics/queries'
import { ResultStatus } from '@/features/diagnostics/result-status'
import { formatExceptionCode } from '@/lib/exceptions'
import { formatRoundTrip, formatTime } from '@/lib/time'

interface FrameInspectorProps {
  connectionId: string
  entry: number
}

export function FrameInspector({ connectionId, entry }: FrameInspectorProps) {
  const query = useHistoryEntry(connectionId, entry)
  return (
    <section aria-labelledby="inspector-title" className="space-y-4">
      <h3 id="inspector-title" tabIndex={-1} data-autofocus="" className="text-lg font-semibold">
        Frame inspector: entry #{entry}
      </h3>
      {query.isPending && (
        <p role="status" className="flex items-center gap-2 text-muted-foreground">
          <Loader2 aria-hidden="true" className="size-4 animate-spin" />
          Loading entry #{entry}…
        </p>
      )}
      {query.isError && (
        <Alert variant="destructive">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>
            {query.error instanceof ApiError && query.error.code === 'history_entry_not_found'
              ? `Entry #${String(entry)} is no longer in the history.`
              : `Entry #${String(entry)} could not be loaded.`}
          </AlertTitle>
          <AlertDescription>
            <p>
              {query.error instanceof ApiError && query.error.code === 'history_entry_not_found'
                ? 'The history keeps only the latest operations, and it may have been cleared. Choose another entry.'
                : query.error.message}
            </p>
          </AlertDescription>
        </Alert>
      )}
      {query.data !== undefined && <EntryDetails entry={query.data} />}
    </section>
  )
}

function EntryDetails({ entry: e }: { entry: HistoryEntry }) {
  const summary = resultSummary(e)
  const err = e.error
  return (
    <div className="space-y-5">
      <dl className="grid grid-cols-1 gap-x-6 gap-y-1.5 rounded-lg border bg-card p-4 text-sm sm:grid-cols-[max-content_1fr]">
        <Detail term="Operation" plain>
          {operationLabel(e)}
        </Detail>
        <Detail term="Target" plain>
          {targetLabel(e)}
        </Detail>
        <Detail term="Started">{formatTime(e.at)}</Detail>
        <Detail term="Duration">{formatRoundTrip(e.durationMicros)}</Detail>
        <Detail term="Result" plain>
          <ResultStatus summary={summary} />
        </Detail>
        <Detail term="Meaning" plain>
          {summary.explanation}
        </Detail>
        {err !== null && (
          <>
            <Detail term="Error code">{err.code}</Detail>
            {err.exceptionCode !== null && (
              <Detail term="Exception code">
                0x{formatExceptionCode(err.exceptionCode)}
                {err.exceptionName !== null && ` ${err.exceptionName}`} (APP §7)
              </Detail>
            )}
            {err.spec !== null && <Detail term="Rule">{err.spec}</Detail>}
            <Detail term="Message">{err.message}</Detail>
            <Detail term="Sent to the device">{err.sent ? 'yes' : 'no'}</Detail>
          </>
        )}
      </dl>

      {e.transactions.length === 0 && (
        <p className="text-sm text-muted-foreground">
          {e.kind === 'read' || e.kind === 'write' || e.kind === 'deviceIdentification'
            ? 'No request was sent, so there are no frames.'
            : 'Connection events have no Modbus frames: only the TCP connection changed.'}
        </p>
      )}
      {e.transactions.length > 0 && !e.traced && (
        <Alert variant="info">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>Frames were not recorded</AlertTitle>
          <AlertDescription>
            <p>
              Protocol tracing was off for this operation, so only its timing is kept. Turn on{' '}
              <span className="font-medium text-foreground">Record frames</span> above to keep the frames of the next
              operations.
            </p>
          </AlertDescription>
        </Alert>
      )}
      {e.omittedTransactions > 0 && (
        <p className="text-sm text-muted-foreground">
          The first {e.omittedTransactions} {e.omittedTransactions === 1 ? 'transaction is' : 'transactions are'} not
          kept; the history keeps the last {e.transactions.length} of each operation.
        </p>
      )}
      {e.transactions.map((t, i) => (
        <TransactionView
          // Transactions of one entry never reorder.
          key={`${String(t.transactionId)}-${String(i)}`}
          transaction={t}
          title={e.transactions.length === 1 ? 'Transaction' : `Transaction ${String(e.omittedTransactions + i + 1)}`}
        />
      ))}
    </div>
  )
}

function TransactionView({ transaction: t, title }: { transaction: HistoryTransaction; title: string }) {
  return (
    <section className="space-y-3">
      <h4 className="font-semibold">
        {title}
        {t.transactionId !== null && <span className="font-mono"> 0x{t.transactionId.toString(16).toUpperCase().padStart(4, '0')}</span>}
      </h4>
      <dl className="grid grid-cols-1 gap-x-6 gap-y-1.5 text-sm sm:grid-cols-[max-content_1fr]">
        <Detail term="Unit identifier">{t.unitId ?? '—'}</Detail>
        <Detail term="Sent at">{t.sentAt === null ? 'not sent' : formatTime(t.sentAt)}</Detail>
        <Detail term="Received at">{t.receivedAt === null ? 'no response' : formatTime(t.receivedAt)}</Detail>
        <Detail term="Round trip">{t.roundTripMicros === null ? '—' : formatRoundTrip(t.roundTripMicros)}</Detail>
        {t.deviations.map((d, i) => (
          // Deviations have no identity of their own; the list never reorders.
          <Detail key={`${d.field}-${String(i)}`} term="Deviation">
            {d.field}: {d.detail} ({d.spec})
          </Detail>
        ))}
      </dl>
      {(t.request !== null || t.response !== null) && (
        <div className="space-y-4">
          <Frame title="Request" hex={t.request} fields={t.requestFields} absent="Not sent." />
          <Frame title="Response" hex={t.response} fields={t.responseFields} absent="No response arrived." />
        </div>
      )}
    </section>
  )
}

interface FrameProps {
  title: string
  hex: string | null
  fields: FrameField[] | null
  absent: string
}

/** One ADU: its bytes, then each field with bytes, name, value and specification section. */
function Frame({ title, hex, fields, absent }: FrameProps) {
  if (hex === null) {
    return (
      <div className="space-y-1">
        <h5 className="text-sm font-semibold">{title}</h5>
        <p className="text-sm text-muted-foreground">{absent}</p>
      </div>
    )
  }
  const bytes = hex.length / 2
  return (
    <div className="min-w-0 space-y-2">
      <h5 className="text-sm font-semibold">
        {title} <span className="font-normal text-muted-foreground">({bytes} bytes)</span>
      </h5>
      <p className="font-mono text-sm wrap-anywhere">{formatADU(hex)}</p>
      {fields !== null && (
        <Table
          container={{
            role: 'region',
            'aria-label': `${title} fields`,
            tabIndex: 0,
            className: 'max-h-[32rem] overflow-y-auto rounded-lg border bg-card',
          }}
          className="text-sm"
        >
          <TableCaption className="sr-only">
            {title} ADU field by field: bytes, field, value and specification section
          </TableCaption>
          <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
            <TableRow className="hover:bg-transparent">
              <TableHead scope="col" className="px-3">
                Bytes
              </TableHead>
              <TableHead scope="col" className="px-3">
                Field
              </TableHead>
              <TableHead scope="col" className="px-3">
                Value
              </TableHead>
              <TableHead scope="col" className="px-3">
                Specification
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {fields.map((f) => (
              <TableRow key={f.offset}>
                <TableCell className="min-w-[6rem] px-3 align-top font-mono wrap-anywhere whitespace-normal">
                  {formatADU(hex.slice(2 * f.offset, 2 * (f.offset + f.length)))}
                </TableCell>
                <TableHead scope="row" className="h-auto px-3 py-2 align-top font-normal whitespace-normal">
                  {f.name}
                </TableHead>
                <TableCell className="min-w-[10rem] px-3 align-top whitespace-normal">
                  <span className="font-mono wrap-anywhere">{f.value}</span>
                  {f.problem !== null && (
                    <span className="mt-1 flex gap-1.5 font-medium">
                      <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
                      Problem: {f.problem}
                    </span>
                  )}
                </TableCell>
                <TableCell className="px-3 align-top whitespace-nowrap">{f.spec === '' ? '—' : f.spec}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  )
}

function Detail({ term, children, plain = false }: { term: string; children: ReactNode; plain?: boolean }) {
  return (
    <>
      <dt className="text-muted-foreground">{term}</dt>
      <dd className={plain ? 'wrap-anywhere' : 'font-mono wrap-anywhere tabular-nums'}>{children}</dd>
    </>
  )
}
