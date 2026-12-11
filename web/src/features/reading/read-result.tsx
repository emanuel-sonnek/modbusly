import {
  Clock,
  Info,
  Pause,
  Radio,
  RotateCw,
  TriangleAlert,
} from "lucide-react";
import { useEffect, useState } from "react";
import type { ByteOrder, ReadRequest } from "@/api/reads";
import { Age } from "@/components/age";
import { SelectField } from "@/components/select-field";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  describeRange,
  formatFunctionCode,
  tableInfo,
  tableOf,
} from "@/lib/notation";
import { ReadDetails } from "@/features/reading/read-details";
import { ValuesTable } from "@/features/reading/values-table";
import { formatRoundTrip, formatTime } from "@/lib/time";
import { cn } from "@/lib/utils";
import type { ValuesSnapshot } from "@/lib/values-snapshot";

interface ReadResultViewProps {
  /** The values on screen: the latest successful read. */
  shown: ValuesSnapshot | null;
  /** A read after the shown one failed. */
  latestFailed: boolean;
  /** A read is running. */
  busy: boolean;
  /** What the form would read now, if its input is valid. */
  formRequest: ReadRequest | null;
  connectionId: string;
  /** The running poll, or null. */
  poll: { intervalMs: number; paused: boolean; skipped: number } | null;
  canReadAgain: boolean;
  onReadAgain: () => void;
}

/** A poll promises values no older than this many intervals (criterion S6). */
const staleAfterIntervals = 2;

/** Registers are shown as numbers, optionally also as text; bits have no text. */
type RegisterView = "numbers" | "numbersAndText";

const viewOptions: readonly { value: RegisterView; label: string }[] = [
  { value: "numbers", label: "Numbers" },
  { value: "numbersAndText", label: "Numbers and text" },
];

const byteOrderOptions: readonly { value: ByteOrder; label: string }[] = [
  { value: "highByteFirst", label: "High byte first" },
  { value: "lowByteFirst", label: "Low byte first" },
];

/** The current time, updated every periodMs while it is not null. */
function useNow(periodMs: number | null): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (periodMs === null) {
      return;
    }
    const timer = window.setInterval(() => {
      setNow(Date.now());
    }, periodMs);
    return () => {
      window.clearInterval(timer);
    };
  }, [periodMs]);
  return periodMs === null ? 0 : now;
}

function sameRequest(a: ReadRequest, b: ReadRequest | null): boolean {
  return (
    b !== null &&
    a.functionCode === b.functionCode &&
    a.address === b.address &&
    a.quantity === b.quantity
  );
}

/**
 * The values of the latest successful read, with what they are (data table
 * and range), when they were read, and whether they are still current.
 * Values are stale when the connection was lost after they were read or a
 * later read failed; they are never presented as live (docs/ux/README.md,
 * principle 2).
 */
export function ReadResultView({
  shown,
  latestFailed,
  busy,
  formRequest,
  connectionId,
  poll,
  canReadAgain,
  onReadAgain,
}: ReadResultViewProps) {
  // Checked often enough to mark values stale within one interval (S6).
  const now = useNow(poll === null ? null : Math.min(500, poll.intervalMs));
  // Kept while the panel is mounted, so that every read and poll cycle shows the same view.
  const [view, setView] = useState<RegisterView>("numbers");
  const [byteOrder, setByteOrder] = useState<ByteOrder>("highByteFirst");

  if (shown === null) {
    return (
      <div className="space-y-2">
        <h3 className="font-semibold">Values</h3>
        <p className="text-sm text-muted-foreground">
          {busy || poll !== null
            ? "Waiting for the device…"
            : "Nothing read yet. Choose what to read, then press Read."}
        </p>
      </div>
    );
  }

  const { result, receivedAt } = shown;
  const req = result.request;
  const shownTable = tableOf(req.functionCode);
  const range = describeRange(shownTable, req.address, req.quantity);
  const time = formatTime(receivedAt);
  const overdue =
    poll !== null &&
    !poll.paused &&
    now - shown.storedAt > staleAfterIntervals * poll.intervalMs;
  const staleReason = shown.lostSince
    ? "read before the connection was lost"
    : shown.writtenSince
      ? "a write to these addresses followed this read"
      : latestFailed
        ? "the latest read failed"
        : overdue
          ? `no update for more than ${seconds(staleAfterIntervals * poll.intervalMs)}, although polling every ${seconds(poll.intervalMs)}`
          : null;
  const t = result.transaction;
  const values = result.values;
  const text =
    values.kind === "registers" && view === "numbersAndText"
      ? values.text[byteOrder]
      : null;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">Values</h3>
        {poll === null && (
          <Button
            size="sm"
            variant="outline"
            onClick={onReadAgain}
            disabled={!canReadAgain}
          >
            <RotateCw aria-hidden="true" />
            Read again
          </Button>
        )}
      </div>
      <div className="space-y-1 text-sm">
        <p>
          {range.charAt(0).toUpperCase() + range.slice(1)},{" "}
          {formatFunctionCode(req.functionCode)}{" "}
          {tableInfo[shownTable].functionName}
          {t.roundTripMicros !== null &&
            `, round trip ${formatRoundTrip(t.roundTripMicros)}`}
        </p>
        {staleReason !== null ? (
          <p className="flex items-center gap-1.5 font-medium text-stale">
            <Clock aria-hidden="true" className="size-4 shrink-0" />
            <span>
              Stale: {staleReason}. These values were read at {time} (
              <Age iso={receivedAt} />
              ).
            </span>
          </p>
        ) : poll !== null ? (
          <p className="flex items-center gap-1.5">
            {poll.paused ? (
              <Pause aria-hidden="true" className="size-4 shrink-0" />
            ) : (
              <Radio
                aria-hidden="true"
                className="size-4 shrink-0 text-success"
              />
            )}
            <span>
              <span className="font-medium">
                {poll.paused ? "Paused while this tab is hidden" : "Live"}
              </span>
              : polling every {seconds(poll.intervalMs)}. Last update at{" "}
              <time dateTime={receivedAt}>{time}</time> (
              <Age iso={receivedAt} />
              ).
            </span>
          </p>
        ) : (
          <p className="text-muted-foreground">
            Read at <time dateTime={receivedAt}>{time}</time> (
            <Age iso={receivedAt} />
            ). A snapshot: read again to update.
          </p>
        )}
        {poll !== null && poll.skipped > 0 && (
          <p className="text-muted-foreground">
            {poll.skipped} {poll.skipped === 1 ? "cycle" : "cycles"} skipped:
            the device answered more slowly than the interval, and Modbusly
            sends one request at a time.
          </p>
        )}
        {busy && (
          <p className="text-muted-foreground">
            Reading… the values below are from the previous read.
          </p>
        )}
      </div>

      {!busy &&
        poll === null &&
        formRequest !== null &&
        !sameRequest(req, formRequest) && (
          <p className="flex gap-1.5 text-sm text-info">
            <Info aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
            The form now asks for{" "}
            {describeRange(
              tableOf(formRequest.functionCode),
              formRequest.address,
              formRequest.quantity,
            )}
            . Press Read to read them; the values below are from the earlier
            read.
          </p>
        )}

      {result.deviations.length > 0 && (
        <Alert variant="warning">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>
            Deviation: the response departs from the specification
          </AlertTitle>
          <AlertDescription>
            <p>
              The values could still be decoded. The technical details name each
              deviation and its rule.
            </p>
          </AlertDescription>
        </Alert>
      )}

      {values.kind === "registers" && (
        <div className="flex flex-wrap items-end gap-3">
          <div className="w-48">
            <SelectField
              label="Show"
              value={view}
              options={viewOptions}
              onValueChange={setView}
            />
          </div>
          {view === "numbersAndText" && (
            <div className="w-48">
              <SelectField
                label="Byte order"
                value={byteOrder}
                options={byteOrderOptions}
                onValueChange={setByteOrder}
              />
            </div>
          )}
        </div>
      )}
      {text !== null && (
        <div className="space-y-1 text-sm">
          <p>
            <span className="font-medium">
              Text of all{" "}
              {req.quantity === 1
                ? "the register"
                : `${String(req.quantity)} registers`}
              :
            </span>{" "}
            {text.combined === "" ? (
              <span className="text-muted-foreground">
                empty (only 0x00 bytes)
              </span>
            ) : (
              <samp
                className={cn(
                  "rounded-sm bg-muted px-1 font-mono break-all whitespace-pre-wrap",
                  staleReason !== null && "text-stale",
                )}
              >
                {text.combined}
              </samp>
            )}
          </p>
          <p className="text-muted-foreground">
            Read as ASCII, two characters per register,{" "}
            {byteOrder === "highByteFirst"
              ? "high byte first"
              : "low byte first"}
            : a convention of the device, not part of Modbus. A &ldquo;·&rdquo; stands for a
            byte that is not printable, such as 0x00; trailing 0x00 bytes are
            padding and left out of the text.
          </p>
        </div>
      )}

      <ValuesTable
        address={req.address}
        values={values}
        text={text === null ? null : text.registers}
        caption={`${range}, read at ${time}${staleReason === null ? "" : " (stale)"}`}
        stale={staleReason !== null}
        busy={busy}
      />
      <ReadDetails result={result} connectionId={connectionId} />
    </div>
  );
}

function seconds(ms: number): string {
  return `${String(ms / 1000)} s`;
}
