// Where Modbusly keeps the saved devices (docs/devices.md, "Where the
// file is"), so that the user can find the file, for example to back it
// up. The path is shown only: it is set when Modbusly starts.
import { Copy } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'

interface DeviceFileProps {
  /** Absolute path of devices.json, as the API reports it. */
  file: string
}

export function DeviceFile({ file }: DeviceFileProps) {
  const [copyStatus, setCopyStatus] = useState('')
  // navigator.clipboard exists only in a secure context (loopback or
  // HTTPS), although the DOM types declare it always; elsewhere the path
  // can still be selected and copied by hand.
  const clipboard = navigator.clipboard as Clipboard | undefined

  async function copy() {
    setCopyStatus('')
    try {
      await clipboard?.writeText(file)
      setCopyStatus('Path copied.')
    } catch {
      setCopyStatus('The path could not be copied. Select it and copy it instead.')
    }
  }

  return (
    <div className="space-y-1">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <p className="min-w-0 text-sm">
          Stored in <span className="font-mono break-all select-all">{file}</span> on the computer that runs Modbusly.
        </p>
        {clipboard !== undefined && (
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => {
              void copy()
            }}
          >
            <Copy aria-hidden="true" />
            Copy path
          </Button>
        )}
      </div>
      <p className="text-sm text-muted-foreground">
        To back up your devices, copy this file. When Modbusly runs in a container, the path is inside the container:
        copy the file from the volume mounted there.
      </p>
      {/* A polite live region, present before it is filled, so that the result is announced (WCAG 4.1.3). */}
      <p aria-live="polite" className="text-sm empty:hidden">
        {copyStatus}
      </p>
    </div>
  )
}
