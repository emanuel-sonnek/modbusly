import { parseReadResult, readTable, type ReadRequest } from "@/api/reads";
import {
  connection,
  deviceName,
  exceptionResponse,
  installFakeBackend,
  readResponse,
  transaction,
} from "@/test/fake-backend";
import { describe, expect, it } from "vitest";

const holding: ReadRequest = { functionCode: 3, address: 4, quantity: 2 };
const coils: ReadRequest = { functionCode: 1, address: 0, quantity: 3 };
const text = {
  highByteFirst: { registers: ["··", "··"], combined: "" },
  lowByteFirst: { registers: ["··", "··"], combined: "" },
};

describe("readTable", () => {
  it("posts the request to the connection and returns its values", async () => {
    const backend = installFakeBackend();
    const c = connection();
    backend.connections.push(c);
    backend.read = () => ({
      ...holding,
      registers: [1000, 65535],
      text,
      error: null,
      transaction: transaction(),
      deviations: [],
      historyId: 9,
    });

    const result = await readTable(c.id, holding);

    expect(backend.actions()).toEqual([
      {
        method: "POST",
        path: `/connections/${c.id}/read`,
        body: holding,
        contentType: "application/json",
      },
    ]);
    expect(result).toMatchObject({
      status: "ok",
      request: holding,
      values: { kind: "registers", registers: [1000, 65535] },
      historyId: 9,
    });
  });
});

describe("parseReadResult", () => {
  it("returns bits for coils and discrete inputs", () => {
    expect(parseReadResult(readResponse(coils), coils)).toMatchObject({
      status: "ok",
      values: { kind: "bits", bits: [true, false, true] },
    });
  });

  it("returns the text of registers in both byte orders as the backend decoded it", () => {
    const deviceRead: ReadRequest = {
      functionCode: 3,
      address: 52,
      quantity: 10,
    };
    expect(
      parseReadResult(
        { ...readResponse(deviceRead), ...deviceName },
        deviceRead,
      ),
    ).toMatchObject({
      status: "ok",
      values: {
        kind: "registers",
        registers: deviceName.registers,
        text: deviceName.text,
      },
    });
  });

  it("keeps the transaction and the deviations", () => {
    const deviations = [
      {
        field: "unit identifier",
        detail: "response 1, request 255",
        spec: "TCP §4.4.1.3",
      },
    ];
    const result = parseReadResult(
      { ...readResponse(holding), deviations },
      holding,
    );
    expect(result.deviations).toEqual(deviations);
    expect(result.transaction).toEqual({
      ...transaction(),
      responseFunctionCode: 3,
    });
  });

  it("returns the error of an exception response", () => {
    expect(
      parseReadResult(
        exceptionResponse(holding, 2, "Illegal Data Address"),
        holding,
      ),
    ).toMatchObject({
      status: "error",
      error: {
        code: "exception",
        sent: true,
        exceptionCode: 2,
        exceptionName: "Illegal Data Address",
        spec: null,
      },
    });
  });

  it.each<[string, Record<string, unknown>, RegExp]>([
    [
      "another address than requested",
      { address: 5 },
      /"address" is 5, but 4 was requested/,
    ],
    [
      "another function code than requested",
      { functionCode: 4 },
      /"functionCode"/,
    ],
    [
      "fewer values than requested",
      { registers: [1] },
      /1 values, but 2 were requested/,
    ],
    [
      "a value above 65535",
      { registers: [1, 65536] },
      /not a 16-bit unsigned integer/,
    ],
    [
      "a negative value",
      { registers: [1, -1] },
      /not a 16-bit unsigned integer/,
    ],
    ["a fraction", { registers: [1, 1.5] }, /not a 16-bit unsigned integer/],
    [
      "bits instead of registers",
      { registers: undefined, bits: [true, false] },
      /"registers" is not an array/,
    ],
    [
      "values together with an error",
      { error: { code: "timeout", message: "x", sent: true } },
      /values together with an error/,
    ],
    [
      "text together with an error",
      {
        registers: undefined,
        error: { code: "timeout", message: "x", sent: true },
      },
      /values together with an error/,
    ],
    [
      "registers without text",
      { text: undefined },
      /"text": not a JSON object/,
    ],
    [
      "text without one byte order",
      { text: { highByteFirst: text.highByteFirst } },
      /"text.lowByteFirst": not a JSON object/,
    ],
    [
      "text of fewer registers than read",
      { text: { ...text, lowByteFirst: { registers: ["··"], combined: "" } } },
      /"text.lowByteFirst.registers" is not a list of 2 strings/,
    ],
    [
      "text that is not a string",
      {
        text: {
          ...text,
          highByteFirst: { registers: ["··", 0], combined: "" },
        },
      },
      /"text.highByteFirst.registers" is not a list of 2 strings/,
    ],
    [
      "no combined text",
      { text: { ...text, highByteFirst: { registers: ["··", "··"] } } },
      /"combined" is not a string/,
    ],
    ["no error field", { error: undefined }, /read error: not a JSON object/],
    [
      "no transaction",
      { transaction: undefined },
      /transaction: not a JSON object/,
    ],
    [
      "no deviations list",
      { deviations: null },
      /"deviations" is not an array/,
    ],
    [
      "no history entry",
      { historyId: undefined },
      /"historyId" is not a number/,
    ],
  ])("rejects an answer with %s", (_, change, message) => {
    expect(() =>
      parseReadResult({ ...readResponse(holding), ...change }, holding),
    ).toThrow(message);
  });

  it("rejects bits that are not booleans", () => {
    expect(() =>
      parseReadResult({ ...readResponse(coils), bits: [1, 0, 1] }, coils),
    ).toThrow(/not a boolean/);
  });

  it("rejects text for bits, which have no characters", () => {
    expect(() =>
      parseReadResult({ ...readResponse(coils), text }, coils),
    ).toThrow(/text for bits/);
  });
});
