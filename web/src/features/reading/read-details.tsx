import type { ReadResult } from '@/api/reads'
import { TransactionDetails } from '@/components/transaction-details'
import { formatFunctionCode, tableInfo, tableOf } from '@/lib/notation'
import { diagnosticsPath } from '@/lib/router'

/** The technical details of one read, with a link to its entry in the diagnostics view. */
export function ReadDetails({ result, connectionId }: { result: ReadResult; connectionId: string }) {
  const req = result.request
  return (
    <TransactionDetails
      functionLabel={`${formatFunctionCode(req.functionCode)} ${tableInfo[tableOf(req.functionCode)].functionName}`}
      requestLabel={`address ${String(req.address)}, quantity ${String(req.quantity)}`}
      transaction={result.transaction}
      error={result.status === 'error' ? result.error : null}
      deviations={result.deviations}
      diagnostics={{ href: diagnosticsPath(connectionId, result.historyId), entry: result.historyId }}
    />
  )
}
