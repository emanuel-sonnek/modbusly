// Plain-language explanations of failed reads (docs/ux/workflows.md §5):
// what happened, the likely cause and one primary action. The exception
// codes and their meaning are those of APP §7; the classification of the
// other errors is the API's (docs/api.md, "Modbus errors").
import type { ModbusError } from '@/api/transactions'
import { formatExceptionCode } from '@/lib/exceptions'

export type ReadAction = 'readAgain' | 'tryPreviousAddress' | 'readFewer' | 'chooseTable' | 'reconnect'

export interface ReadExplanation {
  title: string
  cause: string
  action: ReadAction | null
}

export interface ReadContext {
  /** The address that was read. */
  address: number
  /** True when the start was entered as an address, so a number may have been meant (off by one). */
  enteredAsAddress: boolean
  functionName: string
  unitId: number
  responseTimeoutMs: number
}

export function explainReadError(error: ModbusError, ctx: ReadContext): ReadExplanation {
  if (error.code === 'exception' && error.exceptionCode !== null) {
    return explainException(error.exceptionCode, ctx)
  }
  switch (error.code) {
    case 'timeout':
      return {
        title: `The device did not answer within ${seconds(ctx.responseTimeoutMs)}.`,
        cause: `The unit identifier ${String(ctx.unitId)} may be wrong (255 for a device addressed directly, its address for a device behind a gateway), the device may be busy, or the response timeout may be too short for this link.`,
        action: 'readAgain',
      }
    case 'not_connected':
      return {
        title: 'Nothing was sent: the connection is not open.',
        cause: 'The connection was closed or lost before this read.',
        action: 'reconnect',
      }
    case 'connection_lost':
      return {
        title: 'The connection was lost while waiting for the answer.',
        cause: 'The device may have restarted or closed the connection, or the network failed.',
        action: 'reconnect',
      }
    case 'closed':
      return {
        title: 'The connection was closed before the answer arrived.',
        cause: 'It was disconnected, in this tab or another one.',
        action: null,
      }
    case 'cancelled':
      return {
        title: 'The read was cancelled before the answer arrived.',
        cause: 'The page stopped waiting for Modbusly, for example because it was reloaded.',
        action: 'readAgain',
      }
    case 'protocol_error':
      return {
        title: 'The device sent a response Modbusly cannot interpret.',
        cause: 'The device may not follow the Modbus specification, or the port may belong to another service. The details name the rule the response breaks.',
        action: 'readAgain',
      }
    default:
      return {
        title: 'The read failed.',
        cause: 'The details below show the reason Modbusly reported.',
        action: 'readAgain',
      }
  }
}

function explainException(code: number, ctx: ReadContext): ReadExplanation {
  switch (code) {
    case 0x01:
      return {
        title: 'The device does not support this function.',
        cause: `The device implements only part of Modbus, and ${ctx.functionName} is not among it. Its manual may list the data in another data table.`,
        action: 'chooseTable',
      }
    case 0x02:
      return {
        title: 'The device has no data at this address range.',
        cause: ctx.enteredAsAddress && ctx.address > 0
          ? `The address may be off by one: a manual that counts from 1 lists address ${String(ctx.address - 1)} as number #${String(ctx.address)}. The range may also be longer than the device provides.`
          : 'The range may start or end outside the addresses the device provides. Read fewer values, or check the address in the device’s manual.',
        action: ctx.enteredAsAddress && ctx.address > 0 ? 'tryPreviousAddress' : 'readFewer',
      }
    case 0x03:
      return {
        title: 'The device rejected the request’s values.',
        cause: 'The device does not accept this quantity in one request.',
        action: 'readFewer',
      }
    case 0x04:
      return {
        title: 'The device reported an internal failure.',
        cause: 'The device could not complete the read. Its documentation or status display may say why.',
        action: 'readAgain',
      }
    case 0x05:
      return {
        title: 'The device accepted the request and is still processing it.',
        cause: 'It is a long-running operation. Modbusly does not ask again on its own; read again later.',
        action: 'readAgain',
      }
    case 0x06:
      return {
        title: 'The device is busy.',
        cause: 'It is processing a long-running request. Modbusly does not ask again on its own; read again later.',
        action: 'readAgain',
      }
    case 0x0a:
      return {
        title: 'The gateway could not reach the target device.',
        cause: `The gateway has no path for unit identifier ${String(ctx.unitId)}: it may be wrong, or not configured on the gateway. To use another one, disconnect and connect again with it.`,
        action: 'readAgain',
      }
    case 0x0b:
      return {
        title: 'The target device behind the gateway did not answer.',
        cause: `The device may be offline, or unit identifier ${String(ctx.unitId)} may be wrong. To use another one, disconnect and connect again with it.`,
        action: 'readAgain',
      }
    default:
      return {
        title: `The device refused the read with exception ${formatExceptionCode(code)}.`,
        cause: 'The device’s manual may explain this code.',
        action: 'readAgain',
      }
  }
}

function seconds(ms: number): string {
  return `${String(ms / 1000)} s`
}
