// Reads of the four data tables (docs/api.md, "POST /api/v1/connections/{id}/read").
// The answer is narrowed from unknown and checked against the request
// before it reaches components: values are shown only if the API returned
// exactly the quantity asked for, from the address asked for.
import { request } from "@/api/client";
import { number, record, string } from "@/api/parse";
import {
  parseDeviations,
  parseError,
  parseTransaction,
  type Deviation,
  type ModbusError,
  type Transaction,
} from "@/api/transactions";

/** Read Coils, Read Discrete Inputs, Read Holding Registers, Read Input Registers (APP §6.1–§6.4). */
export type ReadFunctionCode = 1 | 2 | 3 | 4;

export interface ReadRequest {
  functionCode: ReadFunctionCode;
  /** Zero-based PDU address 0–65535 (APP §4.4). */
  address: number;
  quantity: number;
}

/** The order in which the two bytes of a register become characters; high byte first is the order on the wire (APP §4.2). */
export type ByteOrder = "highByteFirst" | "lowByteFirst";

/** Registers as ASCII text, decoded by the backend; bytes that are not printable ASCII arrive as "·". */
export interface RegisterText {
  /** The two characters of each register. */
  registers: string[];
  /** The text of the whole range, without its trailing 0x00 padding. */
  combined: string;
}

export type ReadValues =
  | { kind: "bits"; bits: boolean[] }
  | {
      kind: "registers";
      registers: number[];
      text: Record<ByteOrder, RegisterText>;
    };

interface ReadOutcome {
  request: ReadRequest;
  transaction: Transaction;
  deviations: Deviation[];
  /** The read's entry in the connection's operation history. */
  historyId: number;
}

/** A read as the API reports it: values, or the error that prevented them. */
export type ReadResult =
  | (ReadOutcome & { status: "ok"; values: ReadValues })
  | (ReadOutcome & { status: "error"; error: ModbusError });

export function isBitFunction(fc: ReadFunctionCode): boolean {
  return fc === 1 || fc === 2;
}

/**
 * Sends one read; resolves with the device's answer, whatever it was.
 * Aborting it while it waits for its turn on the connection keeps it from
 * being sent; once sent, the backend still completes the transaction.
 */
export function readTable(
  connectionId: string,
  req: ReadRequest,
  signal?: AbortSignal,
): Promise<ReadResult> {
  return request(`/connections/${encodeURIComponent(connectionId)}/read`, {
    method: "POST",
    body: req,
    signal,
  }).then((body) => parseReadResult(body, req));
}

export function parseReadResult(body: unknown, req: ReadRequest): ReadResult {
  const r = record(body, "read result");
  for (const key of ["functionCode", "address", "quantity"] as const) {
    if (number(r, key) !== req[key]) {
      throw new TypeError(
        `read result: "${key}" is ${String(r[key])}, but ${String(req[key])} was requested`,
      );
    }
  }
  const outcome: ReadOutcome = {
    request: req,
    transaction: parseTransaction(r.transaction),
    deviations: parseDeviations(r.deviations),
    historyId: number(r, "historyId"),
  };
  if (r.error !== null) {
    const error = parseError(r.error, "read error");
    if (
      r.bits !== undefined ||
      r.registers !== undefined ||
      r.text !== undefined
    ) {
      throw new TypeError("read result: values together with an error");
    }
    return { ...outcome, status: "error", error };
  }
  return { ...outcome, status: "ok", values: parseValues(r, req) };
}

function parseValues(r: Record<string, unknown>, req: ReadRequest): ReadValues {
  const bits = isBitFunction(req.functionCode);
  const key = bits ? "bits" : "registers";
  const list = r[key];
  if (!Array.isArray(list)) {
    throw new TypeError(`read result: "${key}" is not an array`);
  }
  if (list.length !== req.quantity) {
    throw new TypeError(
      `read result: ${String(list.length)} values, but ${String(req.quantity)} were requested`,
    );
  }
  if (bits) {
    if (!list.every((v): v is boolean => typeof v === "boolean")) {
      throw new TypeError(
        'read result: "bits" holds a value that is not a boolean',
      );
    }
    if (r.text !== undefined) {
      throw new TypeError("read result: text for bits");
    }
    return { kind: "bits", bits: list };
  }
  if (
    !list.every(
      (v): v is number =>
        Number.isInteger(v) && (v as number) >= 0 && (v as number) <= 0xffff,
    )
  ) {
    throw new TypeError(
      'read result: "registers" holds a value that is not a 16-bit unsigned integer',
    );
  }
  const text = record(r.text, 'read result: "text"');
  return {
    kind: "registers",
    registers: list,
    text: {
      highByteFirst: parseRegisterText(
        text.highByteFirst,
        "highByteFirst",
        req.quantity,
      ),
      lowByteFirst: parseRegisterText(
        text.lowByteFirst,
        "lowByteFirst",
        req.quantity,
      ),
    },
  };
}

function parseRegisterText(
  value: unknown,
  order: ByteOrder,
  quantity: number,
): RegisterText {
  const t = record(value, `read result: "text.${order}"`);
  const list = t.registers;
  if (
    !Array.isArray(list) ||
    list.length !== quantity ||
    !list.every((s): s is string => typeof s === "string")
  ) {
    throw new TypeError(
      `read result: "text.${order}.registers" is not a list of ${String(quantity)} strings`,
    );
  }
  return { registers: list, combined: string(t, "combined") };
}
