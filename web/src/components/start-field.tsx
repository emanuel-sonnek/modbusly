import { useId, type ReactNode, type RefObject } from 'react'
import { TextField } from '@/components/text-field'
import { Label } from '@/components/ui/label'
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group'
import { formatAddress, parseStart, resolveStart, tableInfo, type DataTable, type ReadAs } from '@/lib/notation'

interface StartFieldProps {
  start: string
  readAs: ReadAs
  table: DataTable
  error: string | undefined
  inputRef: RefObject<HTMLInputElement | null>
  onChange: (start: string) => void
  onReadAsChange: (readAs: ReadAs) => void
}

/** The start field with its live conversion (criterion L2) and, for ambiguous input, the choice between reference and address. */
export function StartField({ start: text, readAs, table, error, inputRef, onChange, onReadAsChange }: StartFieldProps) {
  const uid = useId()
  const input = parseStart(text)
  const start = resolveStart(input, readAs)
  const info = tableInfo[table]
  let conversion: string | null = null
  if (start !== undefined && error === undefined) {
    const target = `${info.singular} at address ${formatAddress(start.address)}`
    conversion =
      start.via === 'reference'
        ? `→ legacy reference ${start.reference?.text ?? ''}: ${target}`
        : start.via === 'number'
          ? `→ number #${String(start.address + 1)}: ${target}`
          : `→ ${target}`
  }

  return (
    <TextField
      label="Start"
      value={text}
      error={error}
      inputRef={inputRef}
      help="An address (0–65535, sent to the device as is), a number (#1 is address 0, as many manuals count) or a legacy reference such as 40001."
      conversion={conversion}
      onChange={onChange}
    >
      {input.kind === 'ambiguous' && (
        <div className="space-y-2 rounded-md border border-info bg-info-muted p-3">
          <p id={`${uid}-ambiguous`} className="text-sm font-medium">
            {text.trim()} can be read two ways:
          </p>
          <RadioGroup
            value={readAs}
            onValueChange={(v) => {
              onReadAsChange(v as ReadAs)
            }}
            aria-labelledby={`${uid}-ambiguous`}
            className="gap-2"
          >
            <ReadAsOption id={`${uid}-reference`} value="reference">
              Legacy reference: {tableInfo[input.reference.table].singular} at address {formatAddress(input.reference.address)}
            </ReadAsOption>
            <ReadAsOption id={`${uid}-address`} value="address">
              Address {input.address} (#{input.address + 1})
            </ReadAsOption>
          </RadioGroup>
        </div>
      )}
    </TextField>
  )
}

function ReadAsOption({ id, value, children }: { id: string; value: ReadAs; children: ReactNode }) {
  return (
    <div className="flex items-start gap-2.5">
      <RadioGroupItem id={id} value={value} className="mt-0.5" />
      <Label htmlFor={id} className="leading-5 font-normal">
        {children}
      </Label>
    </div>
  )
}
