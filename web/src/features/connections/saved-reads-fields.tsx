// The saved reads of a device as numbered rows of the connection form
// (docs/ux/workflows.md §4): label, data table, start address and
// quantity, with Add saved read and Remove. Validation lives in
// lib/device-form; this component shows its errors.
import { CircleAlert, Plus, Trash2 } from 'lucide-react'
import { useId, useRef } from 'react'
import { flushSync } from 'react-dom'
import { MAX_READS, type DeviceTable } from '@/api/devices'
import { SelectField } from '@/components/select-field'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { newReadRow, type ReadErrors, type ReadField, type ReadRow } from '@/lib/device-form'
import { dataTables, tableInfo } from '@/lib/notation'
import { cn } from '@/lib/utils'

export const readLabels: Record<ReadField, string> = { label: 'Label', table: 'Data table', address: 'Start address', quantity: 'Quantity' }

const tableOptions = dataTables.map((t) => ({ value: t, label: tableInfo[t].label }))

/** The element ID of a field of a saved read, for focus and the error summary. */
export function readId(key: string, field: ReadField): string {
  return `${key}-${field}`
}

interface SavedReadsFieldsProps {
  rows: ReadRow[]
  errors: Record<string, ReadErrors>
  /** A problem with the list itself, such as too many saved reads. */
  listError: string | undefined
  onRowsChange: (rows: ReadRow[]) => void
  /** Called when a field of a row changed, so that a server error on it can be cleared. */
  onFieldChange: (key: string, field: ReadField) => void
  onAnnounce: (message: string) => void
}

export function SavedReadsFields({ rows, errors, listError, onRowsChange, onFieldChange, onAnnounce }: SavedReadsFieldsProps) {
  const helpId = useId()
  const addRef = useRef<HTMLButtonElement>(null)

  function change(key: string, field: ReadField, value: string) {
    onRowsChange(rows.map((row) => (row.key === key ? { ...row, [field]: value } : row)))
    onFieldChange(key, field)
  }

  function add() {
    const row = newReadRow()
    flushSync(() => {
      onRowsChange([...rows, row])
    })
    document.getElementById(readId(row.key, 'label'))?.focus()
  }

  function remove(index: number) {
    const next = rows[index + 1] ?? rows[index - 1]
    flushSync(() => {
      onRowsChange(rows.filter((_, i) => i !== index))
      onAnnounce(`Saved read ${String(index + 1)} removed.`)
    })
    if (next === undefined) {
      addRef.current?.focus()
    } else {
      document.getElementById(readId(next.key, 'label'))?.focus()
    }
  }

  return (
    <fieldset className="space-y-4">
      <legend className="mb-1 text-lg font-semibold">Saved reads</legend>
      <p id={helpId} className="max-w-prose text-sm text-muted-foreground">
        Ranges of the device&rsquo;s data tables you read often, each with a label such as &ldquo;Device name&rdquo;. The
        start address is zero-based, as sent in the request: number #1 is address 0. One read covers at most 125 registers
        or 2000 coils or discrete inputs. Up to {MAX_READS} saved reads.
      </p>
      {rows.length === 0 ? (
        <p className="text-sm">No saved reads yet.</p>
      ) : (
        <ol className="space-y-3">
          {rows.map((row, index) => (
            <ReadRowFields
              key={row.key}
              row={row}
              index={index}
              errors={errors[row.key] ?? {}}
              helpId={helpId}
              onChange={change}
              onRemove={() => {
                remove(index)
              }}
            />
          ))}
        </ol>
      )}
      {listError !== undefined && (
        <p className="flex gap-1.5 text-sm font-medium text-destructive">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {listError}
        </p>
      )}
      <Button ref={addRef} type="button" variant="outline" onClick={add} disabled={rows.length >= MAX_READS}>
        <Plus aria-hidden="true" />
        Add saved read
      </Button>
    </fieldset>
  )
}

interface ReadRowFieldsProps {
  row: ReadRow
  index: number
  errors: ReadErrors
  helpId: string
  onChange: (key: string, field: ReadField, value: string) => void
  onRemove: () => void
}

/** One saved read: label, data table, start address and quantity, each labelled with the read's number. */
function ReadRowFields({ row, index, errors, helpId, onChange, onRemove }: ReadRowFieldsProps) {
  const n = String(index + 1)
  return (
    <li className="rounded-lg border bg-card p-3">
      <fieldset className="grid gap-3 sm:grid-cols-[minmax(0,1.5fr)_minmax(0,1.75fr)_minmax(0,1fr)_minmax(0,1fr)_auto] sm:items-start">
        <legend className="mb-2 text-sm font-medium">Saved read {n}</legend>
        <ReadInput row={row} field="label" index={index} error={errors.label} onChange={onChange} />
        <SelectField<DeviceTable>
          id={readId(row.key, 'table')}
          label={readLabels.table}
          aria-label={`Data table of saved read ${n}`}
          value={row.table}
          options={tableOptions}
          onValueChange={(table) => {
            onChange(row.key, 'table', table)
          }}
        />
        <ReadInput row={row} field="address" index={index} error={errors.address} helpId={helpId} onChange={onChange} />
        <ReadInput row={row} field="quantity" index={index} error={errors.quantity} helpId={helpId} onChange={onChange} />
        <Button type="button" variant="ghost" className="sm:mt-6" onClick={onRemove}>
          <Trash2 aria-hidden="true" />
          Remove{' '}
          <span className="sr-only">saved read {n}</span>
        </Button>
      </fieldset>
    </li>
  )
}

function ReadInput({
  row,
  field,
  index,
  error,
  helpId,
  onChange,
}: {
  row: ReadRow
  field: 'label' | 'address' | 'quantity'
  index: number
  error: string | undefined
  helpId?: string
  onChange: (key: string, field: ReadField, value: string) => void
}) {
  const id = readId(row.key, field)
  const numeric = field !== 'label'
  const describedBy = [error !== undefined && `${id}-error`, helpId].filter(Boolean).join(' ')
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{readLabels[field]}</Label>
      <Input
        id={id}
        value={row[field]}
        aria-label={`${readLabels[field]} of saved read ${String(index + 1)}`}
        aria-invalid={error !== undefined}
        aria-describedby={describedBy === '' ? undefined : describedBy}
        inputMode={numeric ? 'numeric' : undefined}
        autoComplete="off"
        onChange={(e) => {
          onChange(row.key, field, e.target.value)
        }}
        className={cn(numeric && 'font-mono tabular-nums')}
      />
      {error !== undefined && (
        <p id={`${id}-error`} className="flex gap-1.5 text-sm font-medium text-destructive">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {error}
        </p>
      )}
    </div>
  )
}
