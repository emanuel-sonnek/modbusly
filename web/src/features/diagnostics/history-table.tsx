// The operation history as a table (TanStack Table, shadcn/ui Data Table
// pattern), newest first: when, what, on what, how it ended and how long
// it took. Each row links to the entry in the frame inspector.
import { createColumnHelper, tableFeatures, useTable } from '@tanstack/react-table'
import { useMemo } from 'react'
import type { HistoryEntry } from '@/api/diagnostics'
import { Link } from '@/components/link'
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { lastRoundTrip, operationLabel, resultSummary, targetLabel } from '@/features/diagnostics/describe'
import { ResultStatus } from '@/features/diagnostics/result-status'
import { diagnosticsPath } from '@/lib/router'
import { formatRoundTrip, formatTime } from '@/lib/time'
import { cn } from '@/lib/utils'

const features = tableFeatures({})

// The entry number names a row and Inspect acts on it, so both stay in view
// while a narrow screen scrolls the table sideways. Pinned
// cells need an opaque background: the card, or the row's hover tint mixed
// onto it.
const pinned = 'sticky bg-card in-[tr:hover]:bg-[color-mix(in_oklch,var(--muted)_50%,var(--card))]'
const helper = createColumnHelper<typeof features, HistoryEntry>()

const columns = helper.columns([
  helper.accessor('id', { id: 'id', header: 'Entry', cell: (info) => `#${String(info.getValue())}` }),
  helper.accessor('at', { id: 'time', header: 'Time', cell: (info) => formatTime(info.getValue()) }),
  helper.accessor(operationLabel, { id: 'operation', header: 'Operation', cell: (info) => info.getValue() }),
  helper.accessor(targetLabel, { id: 'target', header: 'Target', cell: (info) => info.getValue() }),
  helper.accessor(resultSummary, { id: 'result', header: 'Result', cell: (info) => <ResultStatus summary={info.getValue()} /> }),
  helper.accessor(lastRoundTrip, {
    id: 'roundTrip',
    header: 'Round trip',
    cell: (info) => {
      const v = info.getValue()
      return v === null ? '—' : formatRoundTrip(v)
    },
  }),
  helper.accessor('durationMicros', { id: 'duration', header: 'Duration', cell: (info) => formatRoundTrip(info.getValue()) }),
])

interface HistoryTableProps {
  connectionId: string
  /** Oldest first, as the API lists them. */
  entries: HistoryEntry[]
  /** The entry shown in the frame inspector. */
  selected: number | null
}

export function HistoryTable({ connectionId, entries, selected }: HistoryTableProps) {
  const data = useMemo(() => [...entries].reverse(), [entries])
  const table = useTable({ features, columns, data, getRowId: (row) => String(row.id) })

  return (
    <Table
      container={{
        role: 'region',
        'aria-label': 'History entries',
        // Focusable, so that keyboard users can scroll the region (A5).
        tabIndex: 0,
        className: 'max-h-[28rem] overflow-y-auto rounded-lg border bg-card',
      }}
      className="tabular-nums"
    >
      <TableCaption className="sr-only">Operations on this connection, newest first</TableCaption>
      <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
        {table.getHeaderGroups().map((group) => (
          <TableRow key={group.id} className="hover:bg-transparent">
            {group.headers.map((header) => (
              <TableHead key={header.id} scope="col" className={cn('px-3', header.column.id === 'id' && 'sticky left-0 bg-card')}>
                {header.isPlaceholder ? null : <table.FlexRender header={header} />}
              </TableHead>
            ))}
            <TableHead scope="col" className="sticky right-0 bg-card px-3">
              <span className="sr-only">Frames</span>
            </TableHead>
          </TableRow>
        ))}
      </TableHeader>
      <TableBody>
        {table.getRowModel().rows.map((row) => {
          const current = row.original.id === selected
          return (
            <TableRow key={row.id} className={cn(current && 'bg-muted')}>
              {row.getAllCells().map((cell) =>
                // The entry number names the row for screen readers.
                cell.column.id === 'id' ? (
                  <TableHead
                    key={cell.id}
                    scope="row"
                    className={cn('left-0 h-auto px-3 py-2 font-mono font-normal', pinned, current && 'bg-muted')}
                  >
                    <table.FlexRender cell={cell} />
                  </TableHead>
                ) : (
                  <TableCell
                    key={cell.id}
                    className={cn(
                      'px-3',
                      (cell.column.id === 'time' || cell.column.id === 'roundTrip' || cell.column.id === 'duration') && 'font-mono',
                      // Words, not numbers, may wrap, so that the table fits more often.
                      (cell.column.id === 'operation' || cell.column.id === 'target' || cell.column.id === 'result') &&
                        'min-w-[8rem] whitespace-normal',
                    )}
                  >
                    <table.FlexRender cell={cell} />
                  </TableCell>
                ),
              )}
              <TableCell className={cn('right-0 px-3', pinned, current && 'bg-muted')}>
                <Link
                  href={diagnosticsPath(connectionId, row.original.id)}
                  aria-current={current ? 'true' : undefined}
                  // The visible label starts the accessible name (WCAG 2.5.3).
                  aria-label={`${current ? 'Shown below' : 'Inspect'}: entry #${String(row.original.id)}`}
                  className="font-medium underline underline-offset-4"
                >
                  {current ? 'Shown below' : 'Inspect'}
                </Link>
              </TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}
