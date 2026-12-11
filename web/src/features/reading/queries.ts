// Reads as TanStack Query mutations: a read is sent only on an explicit
// user action. A query would refetch on its own (window focus, remount),
// which would send Modbus requests the user did not ask for; continuous
// reading is a poll.
import { useMutation } from '@tanstack/react-query'
import { readTable, type ReadRequest } from '@/api/reads'

export function useReadTable(connectionId: string) {
  return useMutation({
    mutationFn: (req: ReadRequest) => readTable(connectionId, req),
    retry: 0,
  })
}
