// Writes and read-backs as TanStack Query mutations: each runs only on an
// explicit user action and is never retried (ADR 0003). A write that is
// retried could be applied twice; a read-back that is retried would send
// a request nobody asked for.
import { useMutation } from '@tanstack/react-query'
import { readTable, type ReadRequest } from '@/api/reads'
import { writeValues, type WriteRequest } from '@/api/writes'

export function useWrite(connectionId: string) {
  return useMutation({
    mutationFn: (req: WriteRequest) => writeValues(connectionId, req),
    retry: 0,
  })
}

export function useReadBack(connectionId: string) {
  return useMutation({
    mutationFn: (req: ReadRequest) => readTable(connectionId, req),
    retry: 0,
  })
}
