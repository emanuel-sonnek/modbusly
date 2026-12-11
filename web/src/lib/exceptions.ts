// Exception codes as people read them (APP §7): two hexadecimal digits and
// the name the API reports.
import type { ModbusError } from '@/api/transactions'

/** `02` or `0A`: exception codes as two hexadecimal digits, as APP §7 lists them. */
export function formatExceptionCode(code: number): string {
  return code.toString(16).toUpperCase().padStart(2, '0')
}

/** "Exception 02: Illegal Data Address". */
export function exceptionLabel(error: ModbusError): string | null {
  if (error.exceptionCode === null) {
    return null
  }
  const name = error.exceptionName === null ? '' : `: ${error.exceptionName}`
  return `Exception ${formatExceptionCode(error.exceptionCode)}${name}`
}

// What an exception code means for the request, in plain language (workflows
// §5, APP §7); the code and its name stay visible next to it.
const meanings: Record<number, string> = {
  0x01: 'The device does not support this function.',
  0x02: 'The device has no data at this address range.',
  0x03: "The device rejected the request's values.",
  0x04: 'The device reported an internal failure.',
  0x05: 'The device accepted the request and is still processing it.',
  0x06: 'The device is busy.',
  0x08: 'The device found a memory parity error.',
  0x0a: 'The gateway has no path to the target device.',
  0x0b: 'The gateway could not reach the target device.',
}

/** The plain-language meaning of an exception code; undefined codes say so. */
export function exceptionMeaning(code: number): string {
  return meanings[code] ?? 'The device answered with an exception code the specification does not define.'
}
