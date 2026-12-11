import { createServer, type Server, type Socket } from 'node:net'

// A Modbus TCP stand-in for the specs that need control over the device's
// timing: it can hold every response until the test releases it, never
// answer, or answer with an exception, and it records every request ADU
// and every TCP connection, so that a test sees exactly what reached the
// device. Read values and confirmed writes against an independent server
// are checked with PyModbus in the other specs; this stand-in exists
// because PyModbus cannot be told to wait for the test.

export interface Request {
  functionCode: number
  address: number
}

export interface DeviceOptions {
  /** Hold every response until release() is called. */
  hold?: boolean
  /** Never answer requests with these function codes. */
  silentOn?: number[]
  /** Answer a request with this exception code instead of data (APP §7). */
  exception?: (request: Request) => number | undefined
}

export interface Device {
  port: string
  /** Every request ADU received, in order. */
  requests: () => Request[]
  /** The write requests (0x05, 0x06, 0x0F, 0x10) received. */
  writes: () => Request[]
  /** TCP connections accepted so far. */
  connections: () => number
  /** Holding register value at address. */
  register: (address: number) => number
  /** Holds every response from now on, until release(). */
  hold: () => void
  /** Sends the held responses and answers at once from now on. */
  release: () => void
  close: () => void
}

const writeCodes = [0x05, 0x06, 0x0f, 0x10]

/** Initial holding register value of an address: neighbours differ. */
export function initialRegister(address: number): number {
  return (address * 3 + 1) & 0xffff
}

export async function startDevice(options: DeviceOptions = {}): Promise<Device> {
  const requests: Request[] = []
  const registers = new Map<number, number>()
  const coils = new Map<number, boolean>()
  const sockets = new Set<Socket>()
  const held: (() => void)[] = []
  let holding = options.hold === true
  let accepted = 0

  const server: Server = createServer((socket) => {
    accepted += 1
    sockets.add(socket)
    socket.on('error', () => undefined)
    let buffer = Buffer.alloc(0)
    socket.on('data', (chunk) => {
      buffer = Buffer.concat([buffer, chunk])
      // MBAP header: transaction, protocol, length, unit (TCP §3.1.3).
      while (buffer.length >= 7 && buffer.length >= 6 + buffer.readUInt16BE(4)) {
        const frame = buffer.subarray(0, 6 + buffer.readUInt16BE(4))
        buffer = buffer.subarray(frame.length)
        const request = { functionCode: frame[7] ?? 0, address: frame.readUInt16BE(8) }
        requests.push(request)
        if (options.silentOn?.includes(request.functionCode) === true) {
          continue
        }
        const code = options.exception?.(request)
        let pdu: Buffer
        if (code !== undefined) {
          pdu = Buffer.from([request.functionCode | 0x80, code])
        } else {
          apply(frame, registers, coils)
          pdu = answer(frame, registers, coils)
        }
        const mbap = Buffer.alloc(7)
        frame.copy(mbap, 0, 0, 4)
        mbap.writeUInt16BE(pdu.length + 1, 4)
        mbap[6] = frame[6] ?? 0
        const send = () => {
          if (!socket.destroyed) {
            socket.write(Buffer.concat([mbap, pdu]))
          }
        }
        if (holding) {
          held.push(send)
        } else {
          send()
        }
      }
    })
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const bound = server.address()
  if (bound === null || typeof bound === 'string') {
    throw new Error('no port')
  }
  return {
    port: String(bound.port),
    requests: () => [...requests],
    writes: () => requests.filter((r) => writeCodes.includes(r.functionCode)),
    connections: () => accepted,
    register: (address) => registers.get(address) ?? initialRegister(address),
    hold: () => {
      holding = true
    },
    release: () => {
      holding = false
      for (const send of held.splice(0)) {
        send()
      }
    },
    close: () => {
      for (const s of sockets) {
        s.destroy()
      }
      server.close()
    },
  }
}

// Applies Write Single Coil, Write Single Register, Write Multiple Coils and
// Write Multiple Registers (APP §6.5, §6.6, §6.11, §6.12).
function apply(frame: Buffer, registers: Map<number, number>, coils: Map<number, boolean>) {
  const fc = frame[7]
  const address = frame.readUInt16BE(8)
  if (fc === 0x05) {
    coils.set(address, frame.readUInt16BE(10) === 0xff00)
  } else if (fc === 0x06) {
    registers.set(address, frame.readUInt16BE(10))
  } else if (fc === 0x0f) {
    const quantity = frame.readUInt16BE(10)
    for (let i = 0; i < quantity; i++) {
      coils.set(address + i, ((frame[13 + (i >> 3)] ?? 0) >> (i & 7)) % 2 === 1)
    }
  } else if (fc === 0x10) {
    const quantity = frame.readUInt16BE(10)
    for (let i = 0; i < quantity; i++) {
      registers.set(address + i, frame.readUInt16BE(13 + 2 * i))
    }
  }
}

// The response PDU: the echo for single writes, address and quantity for
// multiple writes (APP §6.5, §6.6, §6.11, §6.12), values for Read Coils and
// Read Holding Registers (APP §6.1, §6.3), exception 01 for anything else.
function answer(frame: Buffer, registers: Map<number, number>, coils: Map<number, boolean>): Buffer {
  const fc = frame[7] ?? 0
  const address = frame.readUInt16BE(8)
  const quantity = frame.readUInt16BE(10)
  if (writeCodes.includes(fc)) {
    return frame.subarray(7, 12)
  }
  if (fc === 0x03) {
    const pdu = Buffer.alloc(2 + 2 * quantity)
    pdu[0] = 0x03
    pdu[1] = 2 * quantity
    for (let i = 0; i < quantity; i++) {
      pdu.writeUInt16BE(registers.get(address + i) ?? initialRegister(address + i), 2 + 2 * i)
    }
    return pdu
  }
  if (fc === 0x01) {
    const bytes = Math.ceil(quantity / 8)
    const pdu = Buffer.alloc(2 + bytes)
    pdu[0] = 0x01
    pdu[1] = bytes
    for (let i = 0; i < quantity; i++) {
      if (coils.get(address + i) === true) {
        pdu[2 + (i >> 3)] = (pdu[2 + (i >> 3)] ?? 0) | (1 << (i & 7))
      }
    }
    return pdu
  }
  return Buffer.from([fc | 0x80, 0x01])
}
