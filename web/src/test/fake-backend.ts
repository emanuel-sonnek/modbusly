// An in-memory stand-in for the Modbusly API at the network boundary: it
// replaces fetch, answers like docs/api.md describes and records every
// request, so that tests can assert what the page sent.
import type { Connection, RecentConnection } from "@/api/connections";
import type { Device, DeviceDraft } from "@/api/devices";
import { vi } from "vitest";

export interface RecordedRequest {
  method: string;
  path: string;
  body: unknown;
  contentType: string | null;
  /** The request's abort signal, if the page gave one. */
  signal?: AbortSignal;
}

type Handler = (req: RecordedRequest) => Response | Promise<Response>;

export function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

export function problem(
  status: number,
  code: string,
  detail: string,
  field?: string,
): Response {
  return new Response(
    JSON.stringify({
      type: "about:blank",
      title: "Error",
      status,
      code,
      detail,
      field,
    }),
    {
      status,
      headers: { "Content-Type": "application/problem+json" },
    },
  );
}

let nextId = 1;

export function connection(overrides: Partial<Connection> = {}): Connection {
  const id = (nextId++).toString(16).padStart(32, "0");
  return {
    id,
    name: null,
    deviceId: null,
    host: "192.0.2.10",
    port: 502,
    unitId: 255,
    connectTimeoutMs: 3000,
    responseTimeoutMs: 2000,
    reads: [],
    writeMode: "readOnly",
    trace: false,
    state: "connected",
    responding: false,
    lastError: null,
    discardedResponses: 0,
    createdAt: "2026-10-28T12:00:00.000Z",
    ...overrides,
  };
}

/** Fixture register value of an address: odd multiplier, so neighbours differ. */
export function registerAt(address: number): number {
  return (address * 7919 + 0x1234) % 0x10000;
}

/** Fixture bit of an address. */
export function bitAt(address: number): boolean {
  return address % 3 === 0 || address % 7 === 2;
}

/** A transaction as the API reports it for an answered request. */
export function transaction(overrides: Record<string, unknown> = {}) {
  return {
    sent: true,
    transactionId: 7,
    unitId: 255,
    request: "000700000006ff0300000001",
    response: "000700000005ff03021234",
    sentAt: "2026-10-28T12:00:01.000Z",
    receivedAt: "2026-10-28T12:00:01.004Z",
    roundTripMicros: 4210,
    responseFunctionCode: 3,
    ...overrides,
  };
}

/** The body of a successful read with fixture values (docs/api.md). */
export function readResponse(req: {
  functionCode: number;
  address: number;
  quantity: number;
}) {
  const addresses = Array.from(
    { length: req.quantity },
    (_, i) => req.address + i,
  );
  const values =
    req.functionCode <= 2
      ? { bits: addresses.map(bitAt) }
      : {
          registers: addresses.map(registerAt),
          text: {
            highByteFirst: placeholderText(req.quantity),
            lowByteFirst: placeholderText(req.quantity),
          },
        };
  return {
    ...req,
    ...values,
    error: null,
    transaction: transaction({ responseFunctionCode: req.functionCode }),
    deviations: [],
    historyId: 2,
  };
}

// The page shows the backend's text as it is; tests that look at it set their own.
function placeholderText(quantity: number) {
  return {
    registers: Array.from({ length: quantity }, () => "··"),
    combined: "",
  };
}

/**
 * Ten registers of a device name, as a device answered FC 03 at address 52,
 * with the text the backend decodes from them (internal/values).
 */
export const deviceName = {
  registers: [
    0x4441, 0x3030, 0x3030, 0x3030, 0x312d, 0x4e61, 0x6d65, 0x0000, 0x0000,
    0x0000,
  ],
  text: {
    highByteFirst: {
      registers: ["DA", "00", "00", "00", "1-", "Na", "me", "··", "··", "··"],
      combined: "DA0000001-Name",
    },
    lowByteFirst: {
      registers: ["AD", "00", "00", "00", "-1", "aN", "em", "··", "··", "··"],
      combined: "AD000000-1aNem",
    },
  },
};

/** The body of a read that ended with an exception response. */
export function exceptionResponse(
  req: { functionCode: number; address: number; quantity: number },
  code: number,
  name: string,
) {
  return {
    ...req,
    error: {
      code: "exception",
      message: `modbus transaction 0x0007 (sent): modbus exception 0x${code.toString(16).padStart(2, "0")} (${name}) for function code 0x0${String(req.functionCode)}`,
      sent: true,
      exceptionCode: code,
      exceptionName: name,
    },
    transaction: transaction({
      response: "000700000003ff8302",
      responseFunctionCode: 0x80 + req.functionCode,
    }),
    deviations: [],
    historyId: 2,
  };
}

/** The body of a read whose response did not arrive in time. */
export function timeoutResponse(req: {
  functionCode: number;
  address: number;
  quantity: number;
}) {
  return {
    ...req,
    error: {
      code: "timeout",
      message: "modbus transaction 0x0007 (sent): response timeout",
      sent: true,
    },
    transaction: transaction({
      response: null,
      receivedAt: null,
      roundTripMicros: null,
      responseFunctionCode: null,
    }),
    deviations: [],
    historyId: 2,
  };
}

/** A write as the page sends it (docs/api.md). */
export interface WriteBody {
  requestId: string;
  functionCode: number;
  address: number;
  coils?: boolean[];
  registers?: number[];
}

/** The body of a write result: the echo of the write, its outcome and the transaction (docs/api.md). */
export function writeResponse(
  req: WriteBody,
  outcome:
    | "confirmed"
    | "notSent"
    | "rejected"
    | "accepted"
    | "unknown" = "confirmed",
  error: Record<string, unknown> | null = null,
  tx: Record<string, unknown> = {},
) {
  return {
    ...req,
    at: "2026-10-28T12:00:02.000Z",
    outcome,
    replayed: false,
    error,
    transaction: transaction({ responseFunctionCode: req.functionCode, ...tx }),
    deviations: [],
    historyId: 3,
  };
}

/** A write that ended with an exception response; the outcome follows docs/compliance.md §7. */
export function writeException(req: WriteBody, code: number, name: string) {
  const outcome = [0x01, 0x02, 0x03, 0x06, 0x0a].includes(code)
    ? "rejected"
    : code === 0x05
      ? "accepted"
      : "unknown";
  return writeResponse(
    req,
    outcome,
    {
      code: "exception",
      message: `modbus transaction 0x0007 (sent): modbus exception 0x${code.toString(16).padStart(2, "0")} (${name})`,
      sent: true,
      exceptionCode: code,
      exceptionName: name,
    },
    { responseFunctionCode: 0x80 + req.functionCode },
  );
}

/** A write sent without a response in time: outcome unknown. */
export function writeTimeout(req: WriteBody) {
  return writeResponse(
    req,
    "unknown",
    {
      code: "timeout",
      message: "modbus transaction 0x0007 (sent): response timeout",
      sent: true,
    },
    {
      response: null,
      receivedAt: null,
      roundTripMicros: null,
      responseFunctionCode: null,
    },
  );
}

/** The body of a device identification of the basic category (docs/api.md). */
export function deviceIdentificationResponse(req: {
  readDeviceIdCode: number;
  objectId?: number;
}) {
  const text = (s: string) => ({
    hex: Array.from(s, (ch) =>
      ch.charCodeAt(0).toString(16).padStart(2, "0"),
    ).join(""),
    text: s,
  });
  return {
    readDeviceIdCode: req.readDeviceIdCode,
    objectId: req.objectId ?? null,
    conformity: { level: 0x81, category: "basic", individualAccess: true },
    objects: [
      {
        id: 0,
        name: "VendorName",
        category: "basic",
        ...text("Example vendor"),
      },
      { id: 1, name: "ProductCode", category: "basic", ...text("EX-1") },
      {
        id: 2,
        name: "MajorMinorRevision",
        category: "basic",
        hex: "0102",
        text: null,
      },
    ],
    error: null,
    transactions: [
      transaction({
        request: "000700000005ff2b0e0100",
        responseFunctionCode: 0x2b,
      }),
    ],
    deviations: [],
    historyId: 4,
  };
}

/** A history entry as GET …/history lists it (docs/api.md). */
export function historyEntry(overrides: Record<string, unknown> = {}) {
  return {
    id: 2,
    kind: "read",
    at: "2026-10-28T12:00:01.000Z",
    durationMicros: 4500,
    functionCode: 3,
    functionName: "Read Holding Registers",
    address: 0,
    quantity: 1,
    readDeviceIdCode: null,
    objectId: null,
    outcome: null,
    error: null,
    traced: false,
    omittedTransactions: 0,
    transactions: [
      {
        sent: true,
        transactionId: 7,
        unitId: 255,
        sentAt: "2026-10-28T12:00:01.000Z",
        receivedAt: "2026-10-28T12:00:01.004Z",
        roundTripMicros: 4210,
        request: null,
        response: null,
        deviations: [],
      },
    ],
    settingsChange: null,
    ...overrides,
  };
}

let nextDeviceId = 1;

/** A saved device as the API returns it. */
export function device(overrides: Partial<Device> = {}): Device {
  const id = (nextDeviceId++).toString(16).padStart(32, "a");
  return {
    id,
    name: "Boiler room meter",
    host: "192.0.2.40",
    port: 502,
    unitId: 1,
    connectTimeoutMs: 3000,
    responseTimeoutMs: 2000,
    reads: [],
    createdAt: "2026-10-29T12:00:00.000Z",
    updatedAt: "2026-10-29T12:00:00.000Z",
    ...overrides,
  };
}

/** The device file GET /devices names. */
export const DEVICE_FILE = "/home/user/.config/modbusly/devices.json";

export interface FakeBackend {
  connections: Connection[];
  /** The saved devices; POST, PUT and DELETE change this list. */
  devices: Device[];
  /** The recent connections GET /recent-connections lists. */
  recent: RecentConnection[];
  requests: RecordedRequest[];
  exposed: boolean;
  /** Decides the outcome of POST /connections; default: connected. */
  connect: (
    settings: Record<string, unknown>,
  ) => Connection | Promise<Connection>;
  /**
   * Answers POST /connections/{id}/read with the body of a 200 response;
   * default: readResponse with fixture values. The connection becomes
   * Responding after a read that the device answered.
   */
  read: (
    req: { functionCode: number; address: number; quantity: number },
    c: Connection,
  ) => unknown;
  /**
   * Answers POST /connections/{id}/write with the body of a 200 response,
   * once the connection's write mode is enabled (otherwise 409, as the API
   * does); default: confirmed. Every write is also in `requests`.
   */
  write: (req: WriteBody, c: Connection) => unknown;
  /** Answers POST /connections/{id}/device-identification; default: deviceIdentificationResponse. */
  deviceIdentification: (
    req: { readDeviceIdCode: number; objectId?: number },
    c: Connection,
  ) => unknown;
  /** The entries GET /connections/{id}/history lists, oldest first; default none. */
  history: unknown[];
  /** Answers GET /connections/{id}/history/{entry}; default: the listed entry, or 404. */
  historyEntry: (entry: number, c: Connection) => unknown;
  /** Overrides one route, for example `'GET /status'`. */
  override: (route: string, handler: Handler) => void;
  /** Requests other than GET /status and GET /connections. */
  actions: () => RecordedRequest[];
}

/** Installs a fake backend as fetch for the current test. */
export function installFakeBackend(): FakeBackend {
  const overrides = new Map<string, Handler>();
  const backend: FakeBackend = {
    connections: [],
    devices: [],
    recent: [],
    requests: [],
    exposed: false,
    connect: (s) =>
      connection({
        name: typeof s.name === "string" ? s.name : null,
        deviceId: typeof s.deviceId === "string" ? s.deviceId : null,
        host: String(s.host),
        port: Number(s.port),
        unitId: Number(s.unitId),
        connectTimeoutMs: Number(s.connectTimeoutMs),
        responseTimeoutMs: Number(s.responseTimeoutMs),
      }),
    read: (req) => readResponse(req),
    write: (req) => writeResponse(req),
    deviceIdentification: (req) => deviceIdentificationResponse(req),
    history: [],
    historyEntry: (entry) =>
      backend.history.find((e) => (e as { id: number }).id === entry),
    override: (route, handler) => {
      overrides.set(route, handler);
    },
    actions: () =>
      backend.requests.filter(
        (r) =>
          !(
            r.method === "GET" &&
            [
              "/status",
              "/connections",
              "/devices",
              "/recent-connections",
            ].includes(r.path)
          ),
      ),
  };

  async function route(req: RecordedRequest): Promise<Response> {
    const custom = overrides.get(`${req.method} ${req.path}`);
    if (custom) {
      return custom(req);
    }
    if (req.method === "GET" && req.path === "/status") {
      return json(200, {
        version: "test",
        exposed: backend.exposed,
        session: {
          expiresAt: "2026-10-29T00:00:00.000Z",
          idleTimeoutSeconds: 43200,
        },
        limits: {
          maxConnections: 16,
          journalSize: 1000,
          maxBodyBytes: 65536,
          maxRequestIdLength: 64,
        },
      });
    }
    if (req.method === "GET" && req.path === "/connections") {
      return json(200, { connections: backend.connections });
    }
    if (req.path === "/recent-connections") {
      if (req.method === "DELETE") {
        backend.recent = [];
        return new Response(null, { status: 204 });
      }
      return json(200, { recent: backend.recent });
    }
    if (req.path === "/devices") {
      if (req.method === "POST") {
        const draft = req.body as DeviceDraft;
        if (
          backend.devices.some(
            (p) => p.name.toLowerCase() === draft.name.toLowerCase(),
          )
        ) {
          return problem(
            409,
            "device_name_taken",
            "another device has this name",
            "name",
          );
        }
        const p = device(draft);
        backend.devices.push(p);
        return json(201, p);
      }
      return json(200, { devices: backend.devices, file: DEVICE_FILE });
    }
    const deviceMatch = /^\/devices\/([0-9a-f]{32})$/.exec(req.path);
    if (deviceMatch) {
      const i = backend.devices.findIndex((p) => p.id === deviceMatch[1]);
      const existing = backend.devices[i];
      if (existing === undefined) {
        return problem(
          404,
          "device_not_found",
          "no device with this ID",
        );
      }
      if (req.method === "PUT") {
        const draft = req.body as DeviceDraft;
        if (
          backend.devices.some(
            (p) =>
              p.id !== existing.id &&
              p.name.toLowerCase() === draft.name.toLowerCase(),
          )
        ) {
          return problem(
            409,
            "device_name_taken",
            "another device has this name",
            "name",
          );
        }
        const updated = {
          ...existing,
          ...(req.body as DeviceDraft),
          updatedAt: "2026-10-29T13:00:00.000Z",
        };
        backend.devices[i] = updated;
        return json(200, updated);
      }
      if (req.method === "DELETE") {
        backend.devices.splice(i, 1);
        return new Response(null, { status: 204 });
      }
      return json(200, existing);
    }
    if (req.method === "POST" && req.path === "/connections") {
      const c = await backend.connect(req.body as Record<string, unknown>);
      backend.connections.push(c);
      return json(201, c);
    }
    const reconnect = /^\/connections\/([0-9a-f]{32})\/reconnect$/.exec(
      req.path,
    );
    const read = /^\/connections\/([0-9a-f]{32})\/read$/.exec(req.path);
    const write = /^\/connections\/([0-9a-f]{32})\/write$/.exec(req.path);
    const single = /^\/connections\/([0-9a-f]{32})$/.exec(req.path);
    const devid = /^\/connections\/([0-9a-f]{32})\/device-identification$/.exec(
      req.path,
    );
    const history = /^\/connections\/([0-9a-f]{32})\/history(?:\/(\d+))?$/.exec(
      req.path,
    );
    const id =
      reconnect?.[1] ??
      read?.[1] ??
      write?.[1] ??
      single?.[1] ??
      devid?.[1] ??
      history?.[1];
    const index = backend.connections.findIndex((c) => c.id === id);
    if (id !== undefined && index < 0) {
      return problem(404, "connection_not_found", "no such connection");
    }
    const c = backend.connections[index];
    if (read && req.method === "POST" && c !== undefined) {
      const body = await backend.read(
        req.body as { functionCode: number; address: number; quantity: number },
        c,
      );
      const answered = (body as { transaction?: { receivedAt?: unknown } })
        .transaction?.receivedAt;
      if (typeof answered === "string") {
        backend.connections[index] = { ...c, responding: true };
      }
      return json(200, body);
    }
    if (write && req.method === "POST" && c !== undefined) {
      if (c.writeMode !== "enabled") {
        return problem(
          409,
          "write_mode_read_only",
          "writes are not enabled on this connection; nothing was sent",
        );
      }
      const body = await backend.write(req.body as WriteBody, c);
      if (
        (body as { transaction?: { receivedAt?: unknown } }).transaction
          ?.receivedAt
      ) {
        backend.connections[index] = { ...c, responding: true };
      }
      return json(200, body);
    }
    if (devid && req.method === "POST" && c !== undefined) {
      return json(
        200,
        await backend.deviceIdentification(
          req.body as { readDeviceIdCode: number },
          c,
        ),
      );
    }
    if (history && c !== undefined) {
      if (history[2] !== undefined && req.method === "GET") {
        const entry = backend.historyEntry(Number(history[2]), c);
        return entry === undefined
          ? problem(404, "history_entry_not_found", "no such entry")
          : json(200, entry);
      }
      if (req.method === "GET") {
        return json(200, {
          trace: c.trace,
          size: 200,
          dropped: 0,
          entries: backend.history,
        });
      }
      if (req.method === "DELETE") {
        backend.history = [];
        return new Response(null, { status: 204 });
      }
    }
    if (single && req.method === "PATCH" && c !== undefined) {
      const body = req.body as Partial<Connection>;
      const updated = { ...c, ...body };
      // As the backend: an empty name is none, and a new endpoint returns
      // the write mode to read-only (ADR 0003).
      if (body.name === "") {
        updated.name = null;
      }
      if (
        (body.host !== undefined && body.host !== c.host) ||
        (body.port !== undefined && body.port !== c.port) ||
        (body.unitId !== undefined && body.unitId !== c.unitId)
      ) {
        updated.writeMode = "readOnly";
      }
      backend.connections[index] = updated;
      return json(200, updated);
    }
    if (reconnect && req.method === "POST") {
      const updated = {
        ...backend.connections[index],
        state: "connected",
        lastError: null,
      } as Connection;
      backend.connections[index] = updated;
      return json(200, updated);
    }
    if (single && req.method === "DELETE") {
      backend.connections.splice(index, 1);
      return new Response(null, { status: 204 });
    }
    return problem(404, "not_found", "no such endpoint");
  }

  const fetchMock = vi.fn(
    async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(
        typeof input === "string"
          ? input
          : input instanceof URL
            ? input.href
            : input.url,
        "http://127.0.0.1:7502",
      );
      const headers = new Headers(init?.headers);
      const req: RecordedRequest = {
        method: init?.method ?? "GET",
        path: url.pathname.replace(/^\/api\/v1/, ""),
        body:
          typeof init?.body === "string"
            ? (JSON.parse(init.body) as unknown)
            : undefined,
        contentType: headers.get("Content-Type"),
        ...(init?.signal ? { signal: init.signal } : {}),
      };
      backend.requests.push(req);
      return route(req);
    },
  );
  vi.stubGlobal("fetch", fetchMock);
  return backend;
}
