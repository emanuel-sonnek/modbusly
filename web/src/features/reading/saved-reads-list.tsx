// The saved reads of a connection in its Data view (docs/ux/workflows.md
// §4): a list, not a popup, so that the values stay in view while reads
// are chosen again and again. Each row reads its range once; a filter
// appears once the list is long enough to search.
import { Search, Trash2 } from 'lucide-react'
import { useId, useState } from 'react'
import type { SavedRead } from '@/api/devices'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { describeRange, tableInfo } from '@/lib/notation'

/** From this many reads on, a filter field appears. */
export const FILTER_FROM = 6

interface SavedReadsListProps {
  reads: readonly SavedRead[]
  /** The device the reads are saved in, or null: then they are kept with the connection only. */
  deviceName: string | null
  /** Reading is not possible now (reading, polling or not connected). */
  readDisabled: boolean
  /** Describes why reading is not possible, by ID, while it is not. */
  readDisabledId?: string
  /** A removal is being saved. */
  removing: boolean
  onRead: (read: SavedRead) => void
  onRemove: (read: SavedRead) => void
}

/** Whether a read matches the filter text: its label, data table or addresses. */
export function matches(read: SavedRead, filter: string): boolean {
  const words = filter.trim().toLowerCase().split(/\s+/).filter((w) => w !== '')
  if (words.length === 0) {
    return true
  }
  const text = `${read.label} ${tableInfo[read.table].label} ${describeRange(read.table, read.address, read.quantity)}`.toLowerCase()
  return words.every((w) => text.includes(w))
}

export function SavedReadsList({ reads, deviceName, readDisabled, readDisabledId, removing, onRead, onRemove }: SavedReadsListProps) {
  const [filter, setFilter] = useState('')
  const filterId = useId()
  const showFilter = reads.length >= FILTER_FROM
  const shown = showFilter ? reads.filter((r) => matches(r, filter)) : reads

  return (
    <section aria-labelledby="saved-reads-title" className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <h3 id="saved-reads-title" className="font-semibold">
          Saved reads
        </h3>
        <p className="text-sm text-muted-foreground">
          {deviceName === null
            ? 'Kept with this connection until you save it as a device.'
            : `Saved in the device ${deviceName}.`}
        </p>
      </div>
      {reads.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          None yet. Choose what to read, then press <span className="font-medium text-foreground">Save read…</span> to keep
          it here.
        </p>
      ) : (
        <>
          {showFilter && (
            <div className="relative max-w-sm">
              <Label htmlFor={filterId} className="sr-only">
                Filter saved reads
              </Label>
              <Search aria-hidden="true" className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                id={filterId}
                type="search"
                value={filter}
                placeholder="Filter by label, table or address"
                autoComplete="off"
                onChange={(e) => {
                  setFilter(e.target.value)
                }}
                className="pl-8"
              />
            </div>
          )}
          {shown.length === 0 ? (
            <p role="status" className="text-sm text-muted-foreground">
              No saved read matches &ldquo;{filter.trim()}&rdquo;.
            </p>
          ) : (
            <ul aria-label="Saved reads" className="max-h-72 divide-y overflow-y-auto rounded-lg border bg-card">
              {shown.map((r) => (
                <li key={r.label} className="flex items-center gap-2 px-2 py-1">
                  <Button
                    type="button"
                    variant="ghost"
                    className="h-auto min-w-0 flex-1 flex-col items-start gap-0 py-1.5 text-left whitespace-normal"
                    disabled={readDisabled}
                    aria-describedby={readDisabled ? readDisabledId : undefined}
                    aria-label={`Read ${r.label}: ${describeRange(r.table, r.address, r.quantity)}`}
                    onClick={() => {
                      onRead(r)
                    }}
                  >
                    <span className="font-medium break-words">{r.label}</span>
                    <span className="text-xs font-normal text-muted-foreground">{describeRange(r.table, r.address, r.quantity)}</span>
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={`Remove ${r.label}`}
                    disabled={removing}
                    onClick={() => {
                      onRemove(r)
                    }}
                  >
                    <Trash2 aria-hidden="true" />
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </section>
  )
}
