import { useId, type ComponentProps } from 'react'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'

interface SelectFieldProps<T extends string> extends Omit<ComponentProps<'select'>, 'value' | 'onChange' | 'children'> {
  label: string
  value: T
  options: readonly { value: T; label: string }[]
  /** Visible help, linked with aria-describedby. */
  help?: string
  onValueChange: (value: T) => void
}

/**
 * A labelled native <select>: keyboard and screen reader behaviour come
 * from the browser, and it needs no overlay (which the
 * Content-Security-Policy would restrict).
 */
export function SelectField<T extends string>({ label, value, options, help, onValueChange, className, ...props }: SelectFieldProps<T>) {
  const uid = useId()
  const id = props.id ?? `${uid}-select`
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <select
        {...props}
        id={id}
        value={value}
        aria-describedby={help === undefined ? undefined : `${uid}-help`}
        onChange={(e) => {
          const next = options.find((o) => o.value === e.target.value)
          if (next !== undefined) {
            onValueChange(next.value)
          }
        }}
        className={cn(
          'h-10 w-full min-w-0 rounded-md border border-input bg-background px-3 py-1 text-base shadow-xs disabled:cursor-not-allowed disabled:opacity-50',
          className,
        )}
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      {help !== undefined && (
        <p id={`${uid}-help`} className="text-sm text-muted-foreground">
          {help}
        </p>
      )}
    </div>
  )
}
