// The values of one read as a table (TanStack Table, shadcn/ui Data Table
// pattern): address and number of every item, registers as unsigned
// decimal and hexadecimal, bits as ON/OFF with 1/0. Values are shown
// exactly as the API returned them; nothing is combined or converted. On
// request, a Text column shows the two characters the backend decoded from
// each register, next to the numbers.
import {
  createColumnHelper,
  tableFeatures,
  useTable,
} from "@tanstack/react-table";
import { memo, useMemo } from "react";
import type { ReadValues } from "@/api/reads";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatHex } from "@/lib/notation";
import { cn } from "@/lib/utils";

interface ValueRow {
  address: number;
  /** A register value 0–65535, or 1/0 for a bit. */
  value: number;
  /** The register's two characters, or null without the Text column. */
  text: string | null;
}

const features = tableFeatures({});
const helper = createColumnHelper<typeof features, ValueRow>();

const addressColumns = [
  helper.accessor("address", {
    id: "address",
    header: "Address",
    cell: (info) => String(info.getValue()),
  }),
  helper.accessor((row) => row.address + 1, {
    id: "number",
    header: "Number",
    cell: (info) => `#${String(info.getValue())}`,
  }),
];

const registerValueColumns = [
  helper.accessor("value", {
    id: "decimal",
    header: "Decimal (unsigned)",
    cell: (info) => String(info.getValue()),
  }),
  helper.accessor("value", {
    id: "hex",
    header: "Hex",
    cell: (info) => formatHex(info.getValue()),
  }),
];

const bitValueColumns = [
  helper.accessor("value", {
    id: "state",
    header: "State",
    cell: (info) => (info.getValue() === 1 ? "ON" : "OFF"),
  }),
  helper.accessor("value", {
    id: "bit",
    header: "Value",
    cell: (info) => String(info.getValue()),
  }),
];

const textColumn = helper.accessor("text", {
  id: "text",
  header: "Text",
  cell: (info) => info.getValue() ?? "",
});

const columnSets = {
  registers: helper.columns([...addressColumns, ...registerValueColumns]),
  registersWithText: helper.columns([
    ...addressColumns,
    ...registerValueColumns,
    textColumn,
  ]),
  bits: helper.columns([...addressColumns, ...bitValueColumns]),
};

function columnSet(
  bits: boolean,
  withText: boolean,
): keyof typeof columnSets {
  if (bits) {
    return "bits";
  }
  return withText ? "registersWithText" : "registers";
}

const valueColumns = new Set(["decimal", "hex", "state", "bit", "text"]);

interface ValuesTableProps {
  address: number;
  values: ReadValues;
  /** The two characters of each register for a Text column, or null for none. */
  text: readonly string[] | null;
  /** Describes the table for screen readers, for example "Holding registers 0–9, read at 12:00:01". */
  caption: string;
  stale: boolean;
  /** True while a newer read is running. */
  busy: boolean;
}

/**
 * Memoized, so that a clock in the surrounding view (the age of the values,
 * a poll's freshness check) does not re-render every row.
 */
export const ValuesTable = memo(function ValuesTable({
  address,
  values,
  text,
  caption,
  stale,
  busy,
}: ValuesTableProps) {
  const data = useMemo<ValueRow[]>(
    () =>
      values.kind === "bits"
        ? values.bits.map((bit, i) => ({
            address: address + i,
            value: bit ? 1 : 0,
            text: null,
          }))
        : values.registers.map((value, i) => ({
            address: address + i,
            value,
            text: text?.[i] ?? null,
          })),
    [address, values, text],
  );
  const table = useTable({
    features,
    columns:
      columnSets[columnSet(values.kind === "bits", text !== null)],
    data,
    getRowId: (row) => String(row.address),
  });

  return (
    <Table
      container={{
        role: "region",
        "aria-label": "Values",
        "aria-busy": busy,
        // Focusable, so that keyboard users can scroll the region (A5).
        tabIndex: 0,
        className: "max-h-[32rem] overflow-y-auto rounded-lg border bg-card",
      }}
      className="font-mono tabular-nums"
    >
      <TableCaption className="sr-only">{caption}</TableCaption>
      <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
        {table.getHeaderGroups().map((group) => (
          <TableRow key={group.id} className="hover:bg-transparent">
            {group.headers.map((header) => (
              <TableHead key={header.id} scope="col" className="px-3 font-sans">
                {header.isPlaceholder ? null : (
                  <table.FlexRender header={header} />
                )}
              </TableHead>
            ))}
          </TableRow>
        ))}
      </TableHeader>
      <TableBody>
        {table.getRowModel().rows.map((row) => (
          <TableRow key={row.id}>
            {row.getAllCells().map((cell) =>
              // The address names the row for screen readers.
              cell.column.id === "address" ? (
                <TableHead
                  key={cell.id}
                  scope="row"
                  className="h-auto px-3 py-2 font-normal"
                >
                  <table.FlexRender cell={cell} />
                </TableHead>
              ) : (
                <TableCell
                  key={cell.id}
                  className={cn(
                    "px-3",
                    cell.column.id === "name" && "font-sans break-words",
                    // Keeps spaces visible; the backend sends no other whitespace.
                    cell.column.id === "text" && "whitespace-pre",
                    valueColumns.has(cell.column.id) && stale && "text-stale",
                  )}
                >
                  <table.FlexRender cell={cell} />
                </TableCell>
              ),
            )}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
});
