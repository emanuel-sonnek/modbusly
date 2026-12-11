import { useEffect, useEffectEvent, useId, useRef, type ReactNode, type RefObject } from 'react'
import { cn } from '@/lib/utils'

interface ModalDialogProps {
  /** The heading, which is also the dialog's accessible name. */
  title: string
  /** ID of the element that describes the dialog. */
  descriptionId?: string
  /** Receives focus on opening. For confirmations this is Cancel, so that Enter right after opening does not confirm (criterion S3). */
  initialFocus: RefObject<HTMLElement | null>
  /** Receives focus on closing; by default the element that had focus before the dialog opened. */
  returnFocus?: RefObject<HTMLElement | null>
  /** False while the dialog must stay open, for example while a write is being sent: Escape then does nothing. */
  dismissible: boolean
  /** Escape, while dismissible. */
  onDismiss: () => void
  /** alertdialog (the default) confirms an action with consequences; dialog holds a small form. */
  role?: 'alertdialog' | 'dialog'
  className?: string
  children: ReactNode
}

/**
 * A modal confirmation dialog on the native <dialog> element, open while
 * mounted. showModal() makes the rest of the page inert, so focus stays in
 * the dialog; focus moves to initialFocus on opening and back on closing
 * (a11y instructions K3, K7). Radix's AlertDialog is not used because its
 * scroll lock injects a <style> element, which the Content-Security-Policy
 * (style-src 'self') blocks.
 */
export function ModalDialog({
  title,
  descriptionId,
  initialFocus,
  returnFocus,
  dismissible,
  onDismiss,
  role = 'alertdialog',
  className,
  children,
}: ModalDialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  // A browser may close the dialog without a cancelable cancel event (for
  // example a second Escape without user activation in between). Then the
  // close counts as dismissing it, or, while it must stay open, it opens
  // again.
  const closedByBrowser = useEffectEvent((dialog: HTMLDialogElement) => {
    if (dismissible) {
      onDismiss()
    } else {
      dialog.showModal()
      initialFocus.current?.focus()
    }
  })
  const focusOnClose = useEffectEvent((previous: HTMLElement | null) => {
    const target = returnFocus?.current ?? previous
    if (target?.isConnected === true) {
      target.focus()
    }
  })

  useEffect(() => {
    const dialog = ref.current
    if (dialog === null) {
      return
    }
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    let closing = false
    const onClose = () => {
      if (!closing) {
        closedByBrowser(dialog)
      }
    }
    dialog.addEventListener('close', onClose)
    dialog.showModal()
    initialFocus.current?.focus()
    return () => {
      closing = true
      dialog.removeEventListener('close', onClose)
      dialog.close()
      focusOnClose(previous)
    }
  }, [initialFocus])

  return (
    <dialog
      ref={ref}
      role={role}
      aria-labelledby={titleId}
      aria-describedby={descriptionId}
      onCancel={(e) => {
        e.preventDefault()
        if (dismissible) {
          onDismiss()
        }
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.preventDefault()
          if (dismissible) {
            onDismiss()
          }
        }
      }}
      className={cn(
        'm-auto max-h-[calc(100dvh-2rem)] w-[min(42rem,calc(100%-2rem))] max-w-none overflow-y-auto rounded-lg border bg-popover p-5 text-popover-foreground shadow-lg backdrop:bg-black/50',
        className,
      )}
    >
      <h2 id={titleId} className="mb-3 text-lg font-semibold">
        {title}
      </h2>
      {children}
    </dialog>
  )
}
