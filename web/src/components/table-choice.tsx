import { useId, type RefObject } from 'react'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { tableInfo, type DataTable } from '@/lib/notation'

interface TableChoiceProps<T extends DataTable> {
  /** The data tables offered, in the order of workflows §2. */
  tables: readonly T[]
  value: T
  groupRef: RefObject<HTMLDivElement | null>
  onChange: (table: T) => void
}

/** Data table options with their one-line explanations; arrow keys move between them. */
export function TableChoice<T extends DataTable>({ tables, value, groupRef, onChange }: TableChoiceProps<T>) {
  const uid = useId()
  return (
    <div className="space-y-2">
      <p id={`${uid}-label`} className="text-sm font-medium">
        Data table
      </p>
      <RadioGroup
        ref={groupRef}
        value={value}
        onValueChange={(v) => {
          const table = tables.find((t) => t === v)
          if (table !== undefined) {
            onChange(table)
          }
        }}
        aria-labelledby={`${uid}-label`}
        className="grid gap-3 sm:grid-cols-2"
      >
        {tables.map((table) => (
          <div key={table} className="flex items-start gap-2.5">
            <RadioGroupItem
              id={`${uid}-${table}`}
              value={table}
              aria-describedby={`${uid}-${table}-help`}
              className="mt-0.5"
            />
            <div className="space-y-0.5">
              <Label htmlFor={`${uid}-${table}`} className="leading-5">
                {tableInfo[table].label}
              </Label>
              <p id={`${uid}-${table}-help`} className="text-sm text-muted-foreground">
                {tableInfo[table].description}
              </p>
            </div>
          </div>
        ))}
      </RadioGroup>
    </div>
  )
}
