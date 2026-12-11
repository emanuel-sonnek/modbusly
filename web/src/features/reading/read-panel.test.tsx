import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Connection } from "@/api/connections";
import { formatHex } from "@/lib/notation";
import { formatTime } from "@/lib/time";
import {
  bitAt,
  connection,
  deviceName,
  exceptionResponse,
  installFakeBackend,
  json,
  problem,
  readResponse,
  registerAt,
  timeoutResponse,
  transaction,
  type FakeBackend,
} from "@/test/fake-backend";
import { avoidedTerms, renderApp } from "@/test/render-app";

function panel() {
  return within(screen.getByRole("region", { name: "Read values" }));
}

function startField() {
  return panel().getByRole("textbox", { name: "Start" });
}

function quantityField() {
  return panel().getByRole("textbox", { name: "Quantity" });
}

function reads(backend: FakeBackend) {
  return backend.actions().filter((r) => r.path.endsWith("/read"));
}

/** The rows of the values table as text, header row first. */
function rows(): string[][] {
  const table = within(
    screen.getByRole("region", { name: "Values" }),
  ).getByRole("table");
  return within(table)
    .getAllByRole("row")
    .map((row) =>
      Array.from(row.querySelectorAll("th, td"), (cell) => cell.textContent),
    );
}

async function openConnection(overrides: Partial<Connection> = {}) {
  const backend = installFakeBackend();
  const c = connection(overrides);
  backend.connections.push(c);
  const app = renderApp(`/connections/${c.id}`);
  await screen.findByRole("region", { name: "Read values" });
  return { backend, c, ...app };
}

async function typeStart(
  user: ReturnType<typeof renderApp>["user"],
  text: string,
) {
  await user.clear(startField());
  await user.type(startField(), text);
}

describe("Reading: normal reads", () => {
  it("reads ten holding registers from address 0 and shows each value as the API returned it", async () => {
    const { backend, c, user } = await openConnection();

    expect(
      panel().getByRole("radio", { name: "Holding registers" }),
    ).toBeChecked();
    expect(startField()).toHaveValue("0");
    expect(quantityField()).toHaveValue("10");
    expect(
      panel().getByText(
        "FC 03 Read Holding Registers, holding registers at addresses 0–9 (#1–#10), 1 request",
      ),
    ).toBeInTheDocument();

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText("Read 10 holding registers."),
    ).toHaveAttribute("role", "status");
    expect(reads(backend)).toEqual([
      expect.objectContaining({
        method: "POST",
        path: `/connections/${c.id}/read`,
        body: { functionCode: 3, address: 0, quantity: 10 },
      }),
    ]);
    const expected = Array.from({ length: 10 }, (_, a) => {
      const v = registerAt(a);
      return [
        String(a),
        `#${String(a + 1)}`,
        String(v),
        `0x${v.toString(16).toUpperCase().padStart(4, "0")}`,
      ];
    });
    expect(rows()).toEqual([
      ["Address", "Number", "Decimal (unsigned)", "Hex"],
      ...expected,
    ]);
  });

  it("shows when the values were read, and that they are a snapshot", async () => {
    const { user } = await openConnection();

    await user.click(panel().getByRole("button", { name: "Read" }));

    const time = formatTime("2026-10-28T12:00:01.004Z");
    expect(
      await panel().findByText(time, { selector: "time" }),
    ).toHaveAttribute("datetime", "2026-10-28T12:00:01.004Z");
    expect(
      panel().getByText(/A snapshot: read again to update\./),
    ).toBeInTheDocument();
    expect(panel().getByText(/round trip 4\.2 ms/)).toBeInTheDocument();
    expect(panel().getByRole("table")).toHaveAccessibleName(
      `holding registers at addresses 0–9 (#1–#10), read at ${time}`,
    );
  });

  it("reads coils and shows each bit as ON or OFF with its value", async () => {
    const { backend, user } = await openConnection();

    await user.click(panel().getByRole("radio", { name: "Coils" }));
    await user.clear(quantityField());
    await user.type(quantityField(), "4{Enter}");

    await panel().findByText("Read 4 coils.");
    expect(reads(backend)[0]?.body).toEqual({
      functionCode: 1,
      address: 0,
      quantity: 4,
    });
    expect(rows()).toEqual([
      ["Address", "Number", "State", "Value"],
      ...[0, 1, 2, 3].map((a) => [
        String(a),
        `#${String(a + 1)}`,
        bitAt(a) ? "ON" : "OFF",
        bitAt(a) ? "1" : "0",
      ]),
    ]);
  });

  it.each([
    ["Discrete inputs", 2],
    ["Input registers", 4],
  ])("reads %s with function code %i", async (label, functionCode) => {
    const { backend, user } = await openConnection();

    await user.click(panel().getByRole("radio", { name: label }));
    await user.click(panel().getByRole("button", { name: "Read" }));

    await waitFor(() => {
      expect(reads(backend)[0]?.body).toEqual({
        functionCode,
        address: 0,
        quantity: 10,
      });
    });
  });

  it("selects the data table with the arrow keys", async () => {
    const { user } = await openConnection();

    panel().getByRole("radio", { name: "Holding registers" }).focus();
    // Radix moves focus after the key event and selects the focused item
    // while the arrow key is down; user-event would release it at once.
    await user.keyboard("{ArrowUp>}");
    await waitFor(() => {
      expect(
        panel().getByRole("radio", { name: "Input registers" }),
      ).toBeChecked();
    });
    await user.keyboard("{/ArrowUp}");
    expect(
      panel().getByRole("radio", { name: "Input registers" }),
    ).toHaveFocus();
    expect(
      panel().getByRole("radio", { name: "Input registers" }),
    ).toHaveAccessibleDescription("Read-only 16-bit values");
  });

  it("shows Responding after the device answered a read (S8)", async () => {
    const { user } = await openConnection();
    expect(screen.getByRole("main")).toHaveTextContent(
      "Connected, no response yet",
    );

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await within(screen.getByRole("main")).findByText("Responding"),
    ).toBeInTheDocument();
  });

  it("reads nothing on its own: no read before the first press, and none afterwards", async () => {
    const { backend, user } = await openConnection();
    // Longer than the connection list refresh (2 s), which keeps running.
    await waitFor(
      () => {
        expect(
          backend.requests.filter((r) => r.path === "/connections").length,
        ).toBeGreaterThan(1);
      },
      { timeout: 3000 },
    );
    expect(reads(backend)).toHaveLength(0);
    expect(
      panel().getByText(
        "Nothing read yet. Choose what to read, then press Read.",
      ),
    ).toBeInTheDocument();

    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");
    const refreshes = backend.requests.filter(
      (r) => r.path === "/connections",
    ).length;
    await waitFor(
      () => {
        expect(
          backend.requests.filter((r) => r.path === "/connections").length,
        ).toBeGreaterThan(refreshes + 1);
      },
      { timeout: 5000 },
    );
    expect(reads(backend)).toHaveLength(1);
  }, 10000);
});

describe("Reading: notation of the start (L2)", () => {
  it.each([
    ["40001", "→ legacy reference 40001: holding register at address 0 (#1)"],
    ["400001", "→ legacy reference 400001: holding register at address 0 (#1)"],
    ["#1", "→ number #1: holding register at address 0 (#1)"],
    ["0", "→ holding register at address 0 (#1)"],
  ])(
    "shows %s as address 0 before reading, and reads address 0",
    async (start, conversion) => {
      const { backend, user } = await openConnection();

      await typeStart(user, start);

      expect(panel().getByText(conversion)).toBeInTheDocument();
      expect(startField()).toHaveAccessibleDescription(
        expect.stringContaining(conversion) as string,
      );
      expect(reads(backend)).toHaveLength(0);

      await user.keyboard("{Enter}");

      await waitFor(() => {
        expect(reads(backend)[0]?.body).toEqual({
          functionCode: 3,
          address: 0,
          quantity: 10,
        });
      });
    },
  );

  it("asks how to read an ambiguous start and reads the address when chosen", async () => {
    const { backend, user } = await openConnection();

    await typeStart(user, "40001");
    const choice = panel().getByRole("radiogroup", {
      name: "40001 can be read two ways:",
    });
    expect(
      within(choice).getByRole("radio", { name: /^Legacy reference/ }),
    ).toBeChecked();

    await user.click(
      within(choice).getByRole("radio", { name: "Address 40001 (#40002)" }),
    );

    expect(
      panel().getByText("→ holding register at address 40001 (#40002)"),
    ).toBeInTheDocument();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await waitFor(() => {
      expect(reads(backend)[0]?.body).toEqual({
        functionCode: 3,
        address: 40001,
        quantity: 10,
      });
    });
  });

  it("switches the data table for a legacy reference to another table, says so, and switches back for the address", async () => {
    const { user } = await openConnection();

    await typeStart(user, "30001");

    expect(
      panel().getByRole("radio", { name: "Input registers" }),
    ).toBeChecked();
    expect(
      panel().getByText(
        /Data table switched to Input registers: the legacy reference 30001 starts with 3\./,
      ),
    ).toBeInTheDocument();
    expect(
      panel().getByText(
        "→ legacy reference 30001: input register at address 0 (#1)",
      ),
    ).toBeInTheDocument();

    await user.click(
      panel().getByRole("radio", { name: "Address 30001 (#30002)" }),
    );

    expect(
      panel().getByRole("radio", { name: "Holding registers" }),
    ).toBeChecked();
    expect(panel().queryByText(/Data table switched/)).not.toBeInTheDocument();
  });
});

describe("Reading: invalid input", () => {
  it.each([
    ["", "10", "start", /^Enter where to start/],
    ["x", "10", "start", /^Enter an address from 0 to 65535/],
    ["0", "0", "quantity", /^Enter a whole number from 1 to 125/],
    ["0", "126", "quantity", /^Enter a whole number from 1 to 125/],
    [
      "65535",
      "2",
      "quantity",
      /^From address 65535, at most 1 holding register fits/,
    ],
  ])(
    "start %j, quantity %j: shows the error on the %s field, focuses it and sends nothing",
    async (start, quantity, field, message) => {
      const { backend, user } = await openConnection();
      await user.clear(startField());
      if (start !== "") {
        await user.type(startField(), start);
      }
      await user.clear(quantityField());
      await user.type(quantityField(), quantity);

      await user.click(panel().getByRole("button", { name: "Read" }));

      const input = field === "start" ? startField() : quantityField();
      expect(input).toHaveFocus();
      expect(input).toBeInvalid();
      expect(input).toHaveAccessibleDescription(message);
      expect(
        panel().getByText(
          "Correct the start or quantity to see what will be read.",
        ),
      ).toBeInTheDocument();
      expect(reads(backend)).toHaveLength(0);
    },
  );

  it("keeps the input and shows a value Modbusly refused on its field", async () => {
    const { backend, user } = await openConnection();
    backend.override(
      `POST /connections/${backend.connections[0]?.id ?? ""}/read`,
      () =>
        problem(
          400,
          "invalid_field",
          "must be 1 to 125 for registers",
          "quantity",
        ),
    );

    await user.click(panel().getByRole("button", { name: "Read" }));

    await waitFor(() => {
      expect(quantityField()).toHaveFocus();
    });
    expect(quantityField()).toHaveAccessibleDescription(
      /^Modbusly refused this value: must be 1 to 125 for registers/,
    );
    expect(quantityField()).toHaveValue("10");
  });
});

describe("Reading: progress", () => {
  it("shows progress while reading and sends one request for repeated presses", async () => {
    const { backend, c, user } = await openConnection({
      responseTimeoutMs: 5000,
    });
    let answer: (r: Response) => void = () => undefined;
    backend.override(
      `POST /connections/${c.id}/read`,
      () =>
        new Promise<Response>((resolve) => {
          answer = resolve;
        }),
    );

    await user.click(panel().getByRole("button", { name: "Read" }));

    const button = panel().getByRole("button", { name: "Reading…" });
    expect(button).toBeDisabled();
    expect(panel().getByRole("status")).toHaveTextContent(
      "Reading holding registers at addresses 0–9 (#1–#10)… Waiting up to 5 s for the device.",
    );
    expect(panel().getByText("Waiting for the device…")).toBeInTheDocument();
    await user.type(startField(), "{Enter}");
    await user.click(button);
    expect(reads(backend)).toHaveLength(1);

    answer(
      json(200, readResponse({ functionCode: 3, address: 0, quantity: 10 })),
    );

    expect(await panel().findByRole("button", { name: "Read" })).toBeEnabled();
  });

  it("keeps the previous values during a new read and marks the region busy", async () => {
    const { backend, c, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");
    backend.override(
      `POST /connections/${c.id}/read`,
      () => new Promise<Response>(() => undefined),
    );

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(screen.getByRole("region", { name: "Values" })).toHaveAttribute(
      "aria-busy",
      "true",
    );
    expect(
      panel().getByText(
        "Reading… the values below are from the previous read.",
      ),
    ).toBeInTheDocument();
    expect(rows()).toHaveLength(11);
  });
});

describe("Reading: errors", () => {
  it("explains an exception response and shows the technical details on demand", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) => exceptionResponse(req, 2, "Illegal Data Address");
    await typeStart(user, "#100");

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText("The device has no data at this address range."),
    ).toBeInTheDocument();
    expect(panel().getByRole("status")).toHaveTextContent(
      "Read failed. The device has no data at this address range.",
    );
    expect(
      panel().getByText("Exception 02: Illegal Data Address"),
    ).toBeInTheDocument();
    expect(
      panel().getByRole("button", { name: "Read fewer" }),
    ).toBeInTheDocument();

    const details = panel().getByText("Technical details");
    expect(details.closest("details")).not.toHaveAttribute("open");
    await user.click(details);
    const dl = within(details.closest("details") as HTMLElement);
    expect(dl.getByText("0x02 Illegal Data Address (APP §7)")).toBeVisible();
    expect(dl.getByText("00 07 00 00 00 03 ff 83 02")).toBeVisible();
    expect(
      dl.getByText(/modbus exception 0x02 \(Illegal Data Address\)/),
    ).toBeVisible();
  });

  it("offers the previous address after exception 02 for a start entered as an address, and reads it in one click", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) =>
      req.address === 100
        ? exceptionResponse(req, 2, "Illegal Data Address")
        : readResponse(req);
    await typeStart(user, "100");
    await user.click(panel().getByRole("button", { name: "Read" }));

    await user.click(
      await panel().findByRole("button", { name: "Try address 99" }),
    );

    await panel().findByText("Read 10 holding registers.");
    expect(reads(backend).map((r) => r.body)).toEqual([
      { functionCode: 3, address: 100, quantity: 10 },
      { functionCode: 3, address: 99, quantity: 10 },
    ]);
    expect(startField()).toHaveValue("99");
    expect(
      panel().queryByText("The device has no data at this address range."),
    ).not.toBeInTheDocument();
  });

  it("explains a timeout with the connection’s response timeout and unit identifier", async () => {
    const { backend, user } = await openConnection({
      responseTimeoutMs: 500,
      unitId: 1,
    });
    backend.read = timeoutResponse;

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText("The device did not answer within 0.5 s."),
    ).toBeInTheDocument();
    expect(
      panel().getByText(/The unit identifier 1 may be wrong/),
    ).toBeInTheDocument();
    expect(panel().getByRole("button", { name: "Read again" })).toBeEnabled();
  });

  it("says when Modbusly does not answer", async () => {
    const { backend, c, user } = await openConnection();
    backend.override(`POST /connections/${c.id}/read`, () =>
      Promise.reject(new TypeError("Failed to fetch")),
    );

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText("Modbusly did not answer."),
    ).toBeInTheDocument();
    expect(
      panel().getByText(
        "Check that Modbusly is still running, then read again.",
      ),
    ).toBeInTheDocument();
  });

  it("shows no values from an answer it cannot interpret", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) => ({ ...readResponse(req), registers: [1, 2] });

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText(
        "Modbusly sent an answer this page cannot interpret. No values are shown.",
      ),
    ).toBeInTheDocument();
    expect(
      panel().getByText("read result: 2 values, but 10 were requested"),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("region", { name: "Values" }),
    ).not.toBeInTheDocument();
  });

  it("marks earlier values stale when a later read fails", async () => {
    const { backend, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");
    backend.read = timeoutResponse;

    await user.click(panel().getByRole("button", { name: "Read" }));

    await panel().findByText("The device did not answer within 2 s.");
    expect(
      panel().getByText(
        /^Stale: the latest read failed\. These values were read at/,
      ),
    ).toBeInTheDocument();
    expect(panel().getByRole("table")).toHaveAccessibleName(/\(stale\)$/);
    expect(rows()).toHaveLength(11);
  });
});

describe("Reading: connection state", () => {
  it.each([
    [
      "lost",
      "Reading needs an open connection. Use Reconnect at the top of the page.",
    ],
    [
      "disconnected",
      "Reading needs an open connection. Use Reconnect at the top of the page.",
    ],
    ["connecting", "Reading is possible once the connection is open."],
  ] as const)(
    "disables Read while the connection is %s and explains why",
    async (state, explanation) => {
      const { backend, user } = await openConnection({
        state,
        lastError: state === "lost" ? "closed by the server: EOF" : null,
      });

      const button = panel().getByRole("button", { name: "Read" });
      expect(button).toBeDisabled();
      expect(button).toHaveAccessibleDescription(explanation);

      await user.type(startField(), "{Enter}");
      expect(reads(backend)).toHaveLength(0);
    },
  );

  it("marks values stale when the connection is lost after reading, also after reconnecting", async () => {
    const { backend, c, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");

    backend.connections[0] = {
      ...c,
      state: "lost",
      lastError: "closed by the server: EOF",
    };

    expect(
      await panel().findByText(
        /^Stale: read before the connection was lost\./,
        {},
        { timeout: 4000 },
      ),
    ).toBeInTheDocument();
    expect(panel().getByRole("button", { name: "Read" })).toBeDisabled();

    await user.click(
      within(screen.getByRole("main")).getByRole("button", {
        name: "Reconnect",
      }),
    );

    await waitFor(() => {
      expect(panel().getByRole("button", { name: "Read" })).toBeEnabled();
    });
    expect(
      panel().getByText(/^Stale: read before the connection was lost\./),
    ).toBeInTheDocument();

    await user.click(panel().getByRole("button", { name: "Read" }));
    await waitFor(() => {
      expect(panel().queryByText(/^Stale:/)).not.toBeInTheDocument();
    });
  });

  it("says which values are shown when the form asks for another range", async () => {
    const { user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");

    await typeStart(user, "20");

    expect(
      panel().getByText(
        /The form now asks for holding registers at addresses 20–29 \(#21–#30\)\. Press Read to read them; the values below are from the earlier read\./,
      ),
    ).toBeInTheDocument();
  });

  it("reports a deviation from the specification without hiding the values", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) => ({
      ...readResponse(req),
      transaction: transaction(),
      deviations: [
        {
          field: "unit identifier",
          detail: "response 1, request 255",
          spec: "TCP §4.4.1.3",
        },
      ],
    });

    await user.click(panel().getByRole("button", { name: "Read" }));

    expect(
      await panel().findByText(
        "Deviation: the response departs from the specification",
      ),
    ).toBeInTheDocument();
    expect(rows()).toHaveLength(11);
    await user.click(panel().getByText("Technical details"));
    expect(
      panel().getByText(
        "unit identifier: response 1, request 255 (TCP §4.4.1.3)",
      ),
    ).toBeVisible();
  });

  it("uses none of the avoided terms of the glossary (T3)", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) =>
      exceptionResponse(req, 0x0b, "Gateway Target Device Failed to Respond");
    await typeStart(user, "40001");
    await user.click(panel().getByRole("button", { name: "Read" }));

    await panel().findByText(
      "The target device behind the gateway did not answer.",
    );
    expect(document.body.textContent).not.toMatch(avoidedTerms);
  });
});

describe("Reading: registers as text", () => {
  async function readDeviceName() {
    const opened = await openConnection();
    opened.backend.read = (req) =>
      req.functionCode >= 3
        ? { ...readResponse(req), ...deviceName }
        : readResponse(req);
    await typeStart(opened.user, "52");
    await opened.user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");
    return opened;
  }

  function textColumn(): (string | null)[] {
    return rows()
      .slice(1)
      .map((row) => row[4] ?? null);
  }

  it("shows numbers only until text is chosen", async () => {
    await readDeviceName();

    expect(panel().getByRole("combobox", { name: "Show" })).toHaveDisplayValue(
      "Numbers",
    );
    expect(
      panel().queryByRole("combobox", { name: "Byte order" }),
    ).not.toBeInTheDocument();
    expect(rows()[0]).toEqual([
      "Address",
      "Number",
      "Decimal (unsigned)",
      "Hex",
    ]);
  });

  it("shows the two characters of each register next to its unchanged numbers, and the text of the range", async () => {
    const { backend, user } = await readDeviceName();

    await user.selectOptions(
      panel().getByRole("combobox", { name: "Show" }),
      "Numbers and text",
    );

    expect(rows()).toEqual([
      ["Address", "Number", "Decimal (unsigned)", "Hex", "Text"],
      ...deviceName.registers.map((v, i) => [
        String(52 + i),
        `#${String(53 + i)}`,
        String(v),
        formatHex(v),
        deviceName.text.highByteFirst.registers[i],
      ]),
    ]);
    expect(
      panel().getByRole("combobox", { name: "Byte order" }),
    ).toHaveDisplayValue("High byte first");
    expect(panel().getByText("DA0000001-Name")).toBeInTheDocument();
    expect(reads(backend)).toHaveLength(1);
  });

  it("switches the byte order without reading again", async () => {
    const { backend, user } = await readDeviceName();
    await user.selectOptions(
      panel().getByRole("combobox", { name: "Show" }),
      "Numbers and text",
    );

    await user.selectOptions(
      panel().getByRole("combobox", { name: "Byte order" }),
      "Low byte first",
    );

    expect(textColumn()).toEqual(deviceName.text.lowByteFirst.registers);
    expect(panel().getByText("AD000000-1aNem")).toBeInTheDocument();
    expect(panel().queryByText("DA0000001-Name")).not.toBeInTheDocument();
    expect(reads(backend)).toHaveLength(1);
  });

  it("keeps the view and the byte order when reading again", async () => {
    const { backend, user } = await readDeviceName();
    await user.selectOptions(
      panel().getByRole("combobox", { name: "Show" }),
      "Numbers and text",
    );
    await user.selectOptions(
      panel().getByRole("combobox", { name: "Byte order" }),
      "Low byte first",
    );

    await user.click(panel().getByRole("button", { name: "Read again" }));

    await waitFor(() => {
      expect(reads(backend)).toHaveLength(2);
    });
    await waitFor(() => {
      expect(panel().getByRole("button", { name: "Read" })).toBeEnabled();
    });
    expect(panel().getByRole("combobox", { name: "Show" })).toHaveDisplayValue(
      "Numbers and text",
    );
    expect(
      panel().getByRole("combobox", { name: "Byte order" }),
    ).toHaveDisplayValue("Low byte first");
    expect(textColumn()).toEqual(deviceName.text.lowByteFirst.registers);
  });

  it("says when the text of the range is empty", async () => {
    const { backend, user } = await openConnection();
    backend.read = (req) => readResponse(req);
    await user.click(panel().getByRole("button", { name: "Read" }));
    await panel().findByText("Read 10 holding registers.");

    await user.selectOptions(
      panel().getByRole("combobox", { name: "Show" }),
      "Numbers and text",
    );

    expect(panel().getByText("empty (only 0x00 bytes)")).toBeInTheDocument();
    expect(textColumn()).toEqual(Array.from({ length: 10 }, () => "··"));
  });

  it.each([["Coils"], ["Discrete inputs"]])(
    "offers no text for %s, and shows it again for registers",
    async (label) => {
      const { user } = await readDeviceName();
      await user.selectOptions(
        panel().getByRole("combobox", { name: "Show" }),
        "Numbers and text",
      );

      await user.click(panel().getByRole("radio", { name: label }));
      await user.click(panel().getByRole("button", { name: "Read" }));
      await panel().findByText(/^Read 10 (coils|discrete inputs)\.$/);

      expect(
        panel().queryByRole("combobox", { name: "Show" }),
      ).not.toBeInTheDocument();
      expect(
        panel().queryByRole("combobox", { name: "Byte order" }),
      ).not.toBeInTheDocument();
      expect(rows()[0]).toEqual(["Address", "Number", "State", "Value"]);

      await user.click(
        panel().getByRole("radio", { name: "Holding registers" }),
      );
      await user.click(panel().getByRole("button", { name: "Read" }));
      await panel().findByText("Read 10 holding registers.");

      expect(rows()[0]).toEqual([
        "Address",
        "Number",
        "Decimal (unsigned)",
        "Hex",
        "Text",
      ]);
    },
  );
});
