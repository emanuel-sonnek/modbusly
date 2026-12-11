import { CircleAlert } from 'lucide-react'
import { useId, type ReactNode, type RefObject } from 'react'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'

interface TextFieldProps {
  label: string
  value: string
  error: string | undefined
  help: string
  /** What the input means, shown while typing (start fields only). */
  conversion?: string | null
  inputMode?: 'numeric' | 'text'
  inputRef: RefObject<HTMLInputElement | null>
  className?: string
  onChange: (value: string) => void
  children?: ReactNode
}

/** A labelled input whose error, conversion and help are linked with aria-describedby. */
export function TextField({
  label,
  value,
  error,
  help,
  conversion = null,
  inputMode = 'text',
  inputRef,
  className = 'max-w-xs',
  onChange,
  children,
}: TextFieldProps) {
  const uid = useId()
  const id = `${uid}-input`
  const described = [error !== undefined && `${uid}-error`, conversion !== null && `${uid}-conversion`, `${uid}-help`]
    .filter(Boolean)
    .join(' ')
  return (
    <div className="space-y-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input
        ref={inputRef}
        id={id}
        value={value}
        inputMode={inputMode}
        autoComplete="off"
        spellCheck={false}
        aria-invalid={error !== undefined}
        aria-describedby={described}
        onChange={(e) => {
          onChange(e.target.value)
        }}
        className={cn(className, 'font-mono tabular-nums')}
      />
      {error !== undefined && (
        <p id={`${uid}-error`} className="flex gap-1.5 text-sm font-medium text-destructive">
          <CircleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
          {error}
        </p>
      )}
      {conversion !== null && (
        <p id={`${uid}-conversion`} className="font-mono text-sm font-medium">
          {conversion}
        </p>
      )}
      <p id={`${uid}-help`} className="text-sm text-muted-foreground">
        {help}
      </p>
      {children}
    </div>
  )
}
