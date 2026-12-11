import { Loader2, TriangleAlert } from 'lucide-react'
import { useRef, type ReactNode, type RefObject } from 'react'
import type { Connection } from '@/api/connections'
import { countOf, type WriteRequest } from '@/api/writes'
import { Age } from '@/components/age'
import { ModalDialog } from '@/components/modal-dialog'
import { Button } from '@/components/ui/button'
import { formatWriteValue, valuesOf } from '@/features/writing/format'
import { functionNames, tableOfWrite } from '@/features/writing/write-form'
import { describeRange, formatFunctionCode, tableInfo } from '@/lib/notation'
import { formatTime } from '@/lib/time'
import { overlaps, valueAt, type ValuesSnapshot } from '@/lib/values-snapshot'

interface WriteReviewProps {
  connection: Connection
  request: WriteRequest
  /** This write repeats one whose outcome was unknown or accepted, so it may apply the change twice. */
  repeatOf: 'unknown' | 'accepted' | null
  /** The latest read values, to compare with the new ones. */
  known: ValuesSnapshot | null
  /** The write was handed to Modbusly and its outcome is awaited. */
  sending: boolean
  returnFocus: RefObject<HTMLElement | null>
  onCancel: () => void
  onWrite: () => void
}

/**
 * The review before a write (workflows §3 step 3, wireframe W4): where it
 * goes, what each address holds now as far as the page knows, what it will
 * hold, and how it is sent. Focus starts on Cancel, so that Enter right
 * after opening does not write (criterion S3); Write must be activated
 * explicitly. While the write is sent, the dialog cannot be closed.
 */
export function WriteReview({ connection: c, request, repeatOf, known, sending, returnFocus, onCancel, onWrite }: WriteReviewProps) {
  const cancelRef = useRef<HTMLButtonElement>(null)
  const table = tableOfWrite(request.functionCode)
  const info = tableInfo[table]
  const count = countOf(request.values)
  const values = valuesOf(request.values)
  const connected = c.state === 'connected'
  const compared = known !== null && overlaps(known, table, request.address, count) ? known : null
  const rows = values.map((value, i) => {
    const address = request.address + i
    return { address, current: valueAt(compared, table, address), value }
  })
  const read = rows.filter((r) => r.current !== undefined)
  const changing = read.filter((r) => r.current !== r.value).length
  let comparison: string
  if (changing === 0) {
    comparison = read.length === 1 ? 'The new value equals the one read.' : 'The new values equal those read.'
  } else if (read.length === 1) {
    comparison = 'The value read will change.'
  } else {
    comparison = `${String(changing)} of the ${String(read.length)} values read will change.`
  }
  const target = describeRange(table, request.address, count)

  const warnings: string[] = []
  if (repeatOf === 'unknown') {
    warnings.push('Writing again may apply the change twice: the outcome of the earlier write is unknown.')
  } else if (repeatOf === 'accepted') {
    warnings.push('Writing again may apply the change twice: the device accepted the earlier write and may still be processing it.')
  }
  if (count > 1) {
    warnings.push(`This write changes ${String(count)} ${info.plural} at once.`)
  }
  if (c.unitId === 0) {
    warnings.push(
      'Unit identifier 0 is a broadcast on gateways: a gateway may pass the write to every device behind it, and none of them answers, so the outcome stays unknown.',
    )
  }

  return (
    <ModalDialog
      title="Review write"
      descriptionId="write-review-warning"
      initialFocus={cancelRef}
      returnFocus={returnFocus}
      dismissible={!sending}
      onDismiss={onCancel}
    >
      <div className="space-y-4">
        <p id="write-review-warning" className="flex gap-2 font-medium">
          <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
          This changes the device&rsquo;s behaviour.
        </p>

        <dl className="grid grid-cols-1 gap-x-5 gap-y-1.5 text-sm sm:grid-cols-[max-content_1fr]">
          <Item term="Connection">
            {c.name !== null && <span className="break-words">{c.name}, </span>}
            <span className="font-mono break-all">
              {c.host}:{c.port}
            </span>
            , unit identifier {c.unitId}
          </Item>
          <Item term="Target">
            {target.charAt(0).toUpperCase() + target.slice(1)}
          </Item>
          <Item term="Function">
            {formatFunctionCode(request.functionCode)} {functionNames[request.functionCode]}
          </Item>
          <Item term="Current values">
            {compared === null ? (
              `Not read. Read these ${info.plural} first to compare.`
            ) : (
              <>
                From the read at {formatTime(compared.receivedAt)} (<Age iso={compared.receivedAt} />)
                {compared.lostSince && ' (stale: read before the connection was lost)'}
                {!compared.lostSince && compared.writtenSince && ' (stale: a write followed that read)'}.{' '}
                {read.length < count && `${String(read.length)} of ${String(count)} ${info.plural} were read. `}
                {comparison}
              </>
            )}
          </Item>
        </dl>

        {warnings.length > 0 && (
          <ul className="space-y-1.5 rounded-md border border-warning bg-warning-muted p-3 text-sm">
            {warnings.map((w) => (
              <li key={w} className="flex gap-2">
                <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
                {w}
              </li>
            ))}
          </ul>
        )}

        <div role="region" aria-label="Changes" tabIndex={0} className="max-h-[40vh] overflow-auto rounded-md border">
          <table className="w-full text-sm whitespace-nowrap">
            <caption className="sr-only">
              Changes: {target}
            </caption>
            <thead className="sticky top-0 bg-muted">
              <tr>
                <th scope="col" className="px-2 py-1.5 sm:px-3 text-left font-medium">
                  Address
                </th>
                <th scope="col" className="px-2 py-1.5 sm:px-3 text-left font-medium">
                  Number
                </th>
                <th scope="col" className="px-2 py-1.5 sm:px-3 text-left font-medium">
                  Current
                </th>
                <th scope="col" className="px-2 py-1.5 sm:px-3 text-left font-medium">
                  New
                </th>
              </tr>
            </thead>
            <tbody className="font-mono tabular-nums">
              {rows.map((r) => (
                <tr key={r.address} className="border-t">
                  <th scope="row" className="px-2 py-1 text-left font-normal sm:px-3">
                    {r.address}
                  </th>
                  <td className="px-2 py-1 sm:px-3">#{r.address + 1}</td>
                  <td className="px-2 py-1 sm:px-3">
                    {r.current === undefined ? <span className="font-sans text-muted-foreground">not read</span> : formatWriteValue(r.current)}
                  </td>
                  <td className="px-2 py-1 font-semibold sm:px-3">
                    {formatWriteValue(r.value)}
                    {r.current === r.value && <span className="font-sans font-normal text-muted-foreground"> (no change)</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        <p className="text-sm text-muted-foreground">
          Modbusly sends this write once and tells you if its outcome is unknown. A write cannot be cancelled once it
          is sent.
        </p>

        {!connected && !sending && (
          <p className="text-sm font-medium text-destructive">
            The connection is not open, so nothing can be sent. Cancel, then use Reconnect at the top of the page.
          </p>
        )}
        <p role="status" className={sending ? 'flex items-center gap-2 text-sm' : 'sr-only'}>
          {sending && (
            <>
              <Loader2 aria-hidden="true" className="size-4 shrink-0 animate-spin" />
              Writing… Waiting up to {c.responseTimeoutMs / 1000} s for the device. The write cannot be cancelled now.
            </>
          )}
        </p>

        <div className="flex flex-wrap justify-end gap-2">
          {/* aria-disabled instead of disabled while sending: a disabled
              button loses focus, which would leave the modal dialog without
              a focused element. Presses are ignored instead. */}
          <Button
            ref={cancelRef}
            variant="outline"
            aria-disabled={sending}
            className="aria-disabled:opacity-50"
            onClick={() => {
              if (!sending) {
                onCancel()
              }
            }}
          >
            Cancel
          </Button>
          <Button
            aria-disabled={sending || !connected}
            className="aria-disabled:opacity-50"
            onClick={() => {
              if (!sending && connected) {
                onWrite()
              }
            }}
          >
            {sending && <Loader2 aria-hidden="true" className="animate-spin" />}
            {sending ? 'Writing…' : 'Write'}
          </Button>
        </div>
      </div>
    </ModalDialog>
  )
}

function Item({ term, children }: { term: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{term}</dt>
      <dd>{children}</dd>
    </>
  )
}
