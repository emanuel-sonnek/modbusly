import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "@/App";
import type { Connection } from "@/api/connections";
import {
  connection,
  deviceName,
  exceptionResponse,
  installFakeBackend,
  device,
  readResponse,
  timeoutResponse,
  transaction,
  type FakeBackend,
} from "@/test/fake-backend";

type ReadBody = Parameters<typeof readResponse>[0];

// Polling runs on timers: these tests use Vitest's fake timers for
// setTimeout, setInterval, Date and performance, and advance them by hand.
// user-event waits on timers of its own, so events are fired directly.
beforeEach(() => {
  vi.useFakeTimers({ now: new Date("2026-10-29T12:00:00.000Z") });
});
afterEach(() => {
  vi.useRealTimers();
});

/** Advances the fake clock and lets the page react to what happened meanwhile. */
async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

function panel() {
  return within(screen.getByRole("region", { name: "Read values" }));
}

function reads(backend: FakeBackend) {
  return backend.actions().filter((r) => r.path.endsWith("/read"));
}

/** Clicks, selects and types as the user would, without user-event's own timers. */
const user = {
  click: async (element: HTMLElement) => {
    element.focus();
    fireEvent.click(element);
    await advance(0);
  },
  selectOptions: async (select: HTMLElement, label: string) => {
    const option = Array.from((select as HTMLSelectElement).options).find(
      (o) => o.text === label,
    );
    fireEvent.change(select, { target: { value: option?.value } });
    await advance(0);
  },
  clear: async (input: HTMLElement) => {
    fireEvent.change(input, { target: { value: "" } });
    await advance(0);
  },
  type: async (input: HTMLElement, text: string) => {
    fireEvent.change(input, {
      target: { value: (input as HTMLInputElement).value + text },
    });
    await advance(0);
  },
};

async function openConnection(
  overrides: Partial<Connection> = {},
  setup?: (backend: FakeBackend) => void,
) {
  const backend = installFakeBackend();
  const c = connection({ responding: true, ...overrides });
  backend.connections.push(c);
  setup?.(backend);
  window.history.replaceState(null, "", `/connections/${c.id}`);
  render(<App />);
  await advance(0);
  await advance(0);
  expect(
    screen.getByRole("region", { name: "Read values" }),
  ).toBeInTheDocument();
  return { backend, c, user };
}

/** A device that answers each read after delayMs, counting how many reads are outstanding at once. */
function slowDevice(backend: FakeBackend, delayMs: (n: number) => number) {
  let outstanding = 0;
  let most = 0;
  let n = 0;
  backend.read = (req: ReadBody) => {
    const wait = delayMs(n++);
    outstanding += 1;
    most = Math.max(most, outstanding);
    return new Promise((resolve) => {
      setTimeout(() => {
        outstanding -= 1;
        resolve(readResponse(req));
      }, wait);
    });
  };
  return { mostAtOnce: () => most };
}

describe("Polling", () => {
  it("starts with one press, reads at the interval with the range of the form, and shows the values as live", async () => {
    const { backend, c, user } = await openConnection();

    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    expect(reads(backend)).toHaveLength(1);
    await advance(1000);
    expect(reads(backend)).toHaveLength(2);
    await advance(2000);
    expect(reads(backend)).toHaveLength(4);
    for (const r of reads(backend)) {
      expect(r).toMatchObject({
        method: "POST",
        path: `/connections/${c.id}/read`,
        body: { functionCode: 3, address: 0, quantity: 10 },
      });
    }
    expect(panel().getByText(/^Live/).parentElement).toHaveTextContent(
      /^Live: polling every 1 s\. Last update at/,
    );
    // The range is fixed while polling.
    expect(panel().getByRole("textbox", { name: "Start" })).toBeDisabled();
    expect(panel().getByRole("button", { name: "Read" })).toBeDisabled();
    expect(
      panel().getByRole("combobox", { name: "Poll every" }),
    ).toBeDisabled();
  });

  it("reads at the interval chosen; 0.5 s is the shortest offered", async () => {
    const { backend, user } = await openConnection();
    const select = panel().getByRole("combobox", { name: "Poll every" });
    expect(
      Array.from((select as HTMLSelectElement).options, (o) => o.text),
    ).toEqual(["0.5 s", "1 s", "2 s", "5 s", "10 s", "30 s", "60 s"]);
    await user.selectOptions(select, "5 s");
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(4999);
    expect(reads(backend)).toHaveLength(1);
    await advance(1);
    expect(reads(backend)).toHaveLength(2);
  });

  it("never sends a read while the previous one is outstanding, and counts the cycles it skips", async () => {
    let device: ReturnType<typeof slowDevice> | undefined;
    const { backend, user } = await openConnection({}, (b) => {
      device = slowDevice(b, () => 2500);
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(2499);
    expect(reads(backend)).toHaveLength(1);
    await advance(1);
    // Answered at 2.5 s: the cycles due at 1 s and 2 s were skipped; the
    // next read goes out at 3 s.
    expect(reads(backend)).toHaveLength(1);
    await advance(500);
    expect(reads(backend)).toHaveLength(2);
    expect(panel().getByText(/cycles skipped/)).toHaveTextContent(
      "2 cycles skipped: the device answered more slowly than the interval, and Modbusly sends one request at a time.",
    );
    await advance(10_000);
    expect(device?.mostAtOnce()).toBe(1);
  });

  it("stops on Stop polling: nothing more is sent, and the values stay as a snapshot", async () => {
    const { backend, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(1000);
    await user.click(panel().getByRole("button", { name: "Stop polling" }));
    expect(panel().getByRole("status")).toHaveTextContent(
      "Polling stopped. The values below are the last ones read.",
    );
    await advance(10_000);
    expect(reads(backend)).toHaveLength(2);
    expect(
      panel().getByText(/A snapshot: read again to update\./),
    ).toBeInTheDocument();
    expect(
      panel().getByRole("button", { name: "Start polling" }),
    ).toHaveFocus();
  });

  it("keeps the text view and byte order of registers across poll cycles", async () => {
    const { backend, user } = await openConnection({}, (b) => {
      b.read = (req: ReadBody) => ({ ...readResponse(req), ...deviceName });
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    await user.selectOptions(
      panel().getByRole("combobox", { name: "Show" }),
      "Numbers and text",
    );
    await user.selectOptions(
      panel().getByRole("combobox", { name: "Byte order" }),
      "Low byte first",
    );

    await advance(2000);

    expect(reads(backend)).toHaveLength(3);
    expect(panel().getByRole("combobox", { name: "Show" })).toHaveDisplayValue(
      "Numbers and text",
    );
    expect(
      panel().getByRole("combobox", { name: "Byte order" }),
    ).toHaveDisplayValue("Low byte first");
    expect(
      panel().getByRole("columnheader", { name: "Text" }),
    ).toBeInTheDocument();
    expect(panel().getByText("AD000000-1aNem")).toBeInTheDocument();
  });

  it("marks the values stale when no update came for two intervals (S6)", async () => {
    const { user } = await openConnection({}, (b) => {
      slowDevice(b, (n) => (n === 0 ? 0 : 60_000));
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    expect(panel().getByText(/^Live/)).toBeInTheDocument();
    await advance(1900);
    expect(panel().queryByText(/^Stale/)).not.toBeInTheDocument();
    // Within one interval after two intervals have passed.
    await advance(600);
    expect(panel().getByText(/^Stale/).parentElement).toHaveTextContent(
      /Stale: no update for more than 2 s, although polling every 1 s\. These values were read at/,
    );
    expect(
      within(screen.getByRole("region", { name: "Values" })).getByRole("table"),
    ).toHaveAccessibleName(/\(stale\)$/);
  });

  it("does not announce poll updates (A3): the status region keeps the start message", async () => {
    const { user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    const status = panel().getByRole("status");
    const started =
      "Polling holding registers at addresses 0–9 (#1–#10) every 1 s. Updates are not announced.";
    expect(status).toHaveTextContent(started);
    await advance(5000);
    expect(status).toHaveTextContent(started);
  });

  it("stops when a read finds the connection lost, and says so", async () => {
    const { backend, user } = await openConnection({}, (b) => {
      let n = 0;
      b.read = (req: ReadBody) =>
        n++ === 0
          ? readResponse(req)
          : {
              ...req,
              error: {
                code: "connection_lost",
                message: "connection lost: closed by the server",
                sent: true,
              },
              transaction: transaction({
                response: null,
                receivedAt: null,
                roundTripMicros: null,
                responseFunctionCode: null,
              }),
              deviations: [],
              historyId: 3,
            };
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(1000);
    expect(
      panel().getByText("Polling stopped: the connection is not open."),
    ).toBeInTheDocument();
    await advance(10_000);
    expect(reads(backend)).toHaveLength(2);
  });

  it("stops as soon as the connection list shows the connection lost, without another read", async () => {
    const { backend, c, user } = await openConnection({}, (b) => {
      slowDevice(b, (n) => (n === 0 ? 0 : 60_000));
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    backend.connections[0] = {
      ...c,
      state: "lost",
      lastError: "connection lost: closed by the server",
    };
    // The connection list is refreshed every 2 s; its answer lands a moment later.
    await advance(2100);
    expect(screen.getByRole("alert")).toHaveTextContent(/^Connection lost/);
    expect(
      panel().getByText("Polling stopped: the connection is not open.", {
        selector: "p:not([role])",
      }),
    ).toBeInTheDocument();
    expect(
      panel().getByRole("button", { name: "Start polling" }),
    ).toBeDisabled();
    // The read that was outstanding when the loss showed was aborted.
    expect(reads(backend)[1]?.signal?.aborted).toBe(true);
    await advance(10_000);
    expect(reads(backend)).toHaveLength(2);
  });

  it("stops on an exception response, which a repeat would only get again", async () => {
    const { backend, user } = await openConnection({}, (b) => {
      b.read = (req: ReadBody) =>
        exceptionResponse(req, 2, "Illegal Data Address");
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    expect(
      panel().getByText("Exception 02: Illegal Data Address"),
    ).toBeInTheDocument();
    expect(
      panel().getByText(
        /Polling stopped: the device answered with an exception/,
        { selector: "p:not([role])" },
      ),
    ).toBeInTheDocument();
    await advance(10_000);
    expect(reads(backend)).toHaveLength(1);
  });

  it("goes on after a timeout, but stops after three failed reads in a row", async () => {
    const answers = [
      "ok",
      "timeout",
      "timeout",
      "ok",
      "timeout",
      "timeout",
      "timeout",
      "ok",
    ];
    const { backend, user } = await openConnection({}, (b) => {
      let n = 0;
      b.read = (req: ReadBody) =>
        answers[n++] === "ok" ? readResponse(req) : timeoutResponse(req);
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(2000);
    expect(panel().getByText(/^Stale/)).toHaveTextContent(
      /the latest read failed/,
    );
    await advance(1000);
    // A success after two failures resets the count.
    expect(panel().queryByText(/^Stale/)).not.toBeInTheDocument();
    await advance(3000);
    expect(
      panel().getByText("Polling stopped after 3 failed reads in a row."),
    ).toBeInTheDocument();
    await advance(10_000);
    expect(reads(backend)).toHaveLength(7);
  });

  it("stops when Modbusly does not answer", async () => {
    const { backend, user } = await openConnection({}, (b) => {
      b.override(`POST /connections/${b.connections[0]?.id ?? ""}/read`, () =>
        Promise.reject(new TypeError("Failed to fetch")),
      );
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    expect(panel().getByText("Modbusly did not answer.")).toBeInTheDocument();
    expect(
      panel().getByText("Polling stopped: the read could not be sent."),
    ).toBeInTheDocument();
    await advance(10_000);
    expect(reads(backend)).toHaveLength(1);
  });

  it("stops when the page leaves the connection, and aborts the read in flight", async () => {
    const { backend, user } = await openConnection({}, (b) => {
      slowDevice(b, (n) => (n === 0 ? 0 : 60_000));
    });
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(1000);
    expect(reads(backend)).toHaveLength(2);
    await user.click(screen.getByRole("link", { name: "Start" }));
    await advance(0);
    expect(
      screen.getByRole("heading", { level: 1, name: "Welcome to Modbusly" }),
    ).toBeInTheDocument();
    expect(reads(backend)[1]?.signal?.aborted).toBe(true);
    await advance(120_000);
    expect(reads(backend)).toHaveLength(2);
  });

  it("pauses while the tab is hidden and goes on when it is shown again", async () => {
    let state: DocumentVisibilityState = "visible";
    vi.spyOn(document, "visibilityState", "get").mockImplementation(
      () => state,
    );
    const { backend, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(500);

    state = "hidden";
    document.dispatchEvent(new Event("visibilitychange"));
    await advance(60_000);
    expect(reads(backend)).toHaveLength(1);
    expect(
      panel().getByText(/^Paused while this tab is hidden/),
    ).toBeInTheDocument();

    state = "visible";
    document.dispatchEvent(new Event("visibilitychange"));
    await advance(0);
    expect(reads(backend)).toHaveLength(2);
    expect(panel().getByText(/^Live/)).toBeInTheDocument();
  });
});

describe("Read again", () => {
  it("reads the range shown once more, also after the form changed", async () => {
    const { backend, c, user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Read" }));
    await advance(0);
    await user.clear(panel().getByRole("textbox", { name: "Start" }));
    await user.type(panel().getByRole("textbox", { name: "Start" }), "50");
    await user.click(panel().getByRole("button", { name: "Read again" }));
    await advance(0);
    expect(reads(backend).map((r) => r.body)).toEqual([
      { functionCode: 3, address: 0, quantity: 10 },
      { functionCode: 3, address: 0, quantity: 10 },
    ]);
    expect(reads(backend)[1]?.path).toBe(`/connections/${c.id}/read`);
  });

  it("is not offered while polling", async () => {
    const { user } = await openConnection();
    await user.click(panel().getByRole("button", { name: "Start polling" }));
    await advance(0);
    expect(
      panel().queryByRole("button", { name: "Read again" }),
    ).not.toBeInTheDocument();
  });
});

describe("Connections of a device", () => {
  it("shows the values without a Name column", async () => {
    const d = device({
      reads: [
        { label: "Device name", table: "holdingRegisters", address: 0, quantity: 10 },
      ],
    });
    const { user } = await openConnection({ deviceId: d.id }, (b) => {
      b.devices.push(d);
    });
    await user.click(panel().getByRole("button", { name: "Read" }));
    await advance(0);
    const table = within(
      screen.getByRole("region", { name: "Values" }),
    ).getByRole("table");
    const header = within(table)
      .getAllByRole("columnheader")
      .map((cell) => cell.textContent);
    expect(header).toEqual(["Address", "Number", "Decimal (unsigned)", "Hex"]);
  });
});
