// Plain-language explanations of failed connection attempts and lost
// connections (docs/ux/workflows.md §5): what happened, the likely cause and
// one primary action. The API reports the cause only as the Go error text in
// `lastError`, so it is classified by the operating system's wording, which
// Go passes through unchanged; anything unrecognised gets a generic
// explanation, and the original text is always shown under Details.

export type RecoveryAction = 'checkPort' | 'editHost' | 'tryAgain' | 'reconnect'

export interface Explanation {
  title: string
  cause: string
  action: RecoveryAction
}

interface Endpoint { host: string; port: number; connectTimeoutMs: number }

function address({ host, port }: { host: string; port: number }): string {
  return host.includes(':') ? `[${host}]:${String(port)}` : `${host}:${String(port)}`
}

function seconds(ms: number): string {
  return `${String(ms / 1000)} s`
}

/** Explains why a connection attempt to endpoint failed. */
export function explainConnectFailure(lastError: string | null, endpoint: Endpoint): Explanation {
  const e = (lastError ?? '').toLowerCase()
  if (e.includes('connection refused') || e.includes('actively refused')) {
    return {
      title: `The device at ${address(endpoint)} refused the connection.`,
      cause: 'The port may be wrong, Modbus TCP may be disabled on the device, or the device accepts no further connections.',
      action: 'checkPort',
    }
  }
  if (e.includes('no such host') || e.includes('server misbehaving') || e.includes('lookup ')) {
    return {
      title: `${endpoint.host} could not be found.`,
      cause: 'The host name may be misspelt, or this computer’s name service does not know it.',
      action: 'editHost',
    }
  }
  if (e.includes('network is unreachable') || e.includes('no route to host') || e.includes('host is down') || e.includes('host is unreachable')) {
    return {
      title: `${endpoint.host} could not be reached.`,
      cause: 'The address may be wrong, the device may be on another network, or a VPN connection may be off.',
      action: 'editHost',
    }
  }
  if (e.includes('connect timeout') || e.includes('i/o timeout')) {
    return {
      title: `No answer from ${address(endpoint)} within ${seconds(endpoint.connectTimeoutMs)}.`,
      cause: 'The device may be switched off, a firewall may drop the connection, or the address may be wrong.',
      action: 'tryAgain',
    }
  }
  return {
    title: `Could not connect to ${address(endpoint)}.`,
    cause: 'The details below show the reason the operating system gave.',
    action: 'tryAgain',
  }
}

/** Explains why an established connection ended. */
export function explainLoss(lastError: string | null): Explanation {
  const e = (lastError ?? '').toLowerCase()
  if (e.includes('closed by the server') || e.includes('reset by peer') || e.includes('broken pipe')) {
    return {
      title: 'The device closed the connection.',
      cause: 'The device may have restarted, or it closes connections that stay idle.',
      action: 'reconnect',
    }
  }
  // internal/modbus/client ends the connection when the byte stream cannot
  // be split into frames (TCP §3.1.3): a malformed MBAP header, or a frame
  // that stops half-way.
  if (e.includes('protocol error') || e.includes('frame incomplete')) {
    return {
      title: 'The device sent data that is not Modbus TCP.',
      cause: 'The port may belong to another service, or the device does not follow the specification.',
      action: 'reconnect',
    }
  }
  return {
    title: 'The connection was interrupted.',
    cause: 'The network or the device stopped responding.',
    action: 'reconnect',
  }
}

export { address as formatAddress }
