// Server state of the diagnostics feature, wrapped in TanStack Query. The
// history is read from the backend only; listing it sends nothing to the
// device. A device identification is a mutation, sent only on an explicit
// user action, like every read.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { setTrace, type Connection } from '@/api/connections'
import {
  clearHistory,
  getHistory,
  getHistoryEntry,
  readDeviceIdentification,
  type DeviceIdentificationRequest,
} from '@/api/diagnostics'

export const diagnosticsKeys = {
  history: (connectionId: string) => ['history', connectionId] as const,
  entry: (connectionId: string, entry: number) => ['history', connectionId, entry] as const,
}

/**
 * How often the history is refreshed while the diagnostics view is open, so
 * that operations from other tabs and connection losses appear.
 */
export const HISTORY_REFRESH_MS = 2000

export function useHistory(connectionId: string) {
  return useQuery({
    queryKey: diagnosticsKeys.history(connectionId),
    queryFn: () => getHistory(connectionId),
    refetchInterval: HISTORY_REFRESH_MS,
  })
}

/** One entry with its annotated frames. Entries never change once recorded. */
export function useHistoryEntry(connectionId: string, entry: number | null) {
  return useQuery({
    queryKey: diagnosticsKeys.entry(connectionId, entry ?? 0),
    queryFn: () => getHistoryEntry(connectionId, entry ?? 0),
    enabled: entry !== null,
    staleTime: Infinity,
  })
}

export function useClearHistory(connectionId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => clearHistory(connectionId),
    retry: 0,
    onSuccess: () => {
      // The entries are gone; their cached details must not be shown again.
      queryClient.removeQueries({
        queryKey: diagnosticsKeys.history(connectionId),
        predicate: (q) => q.queryKey.length === 3,
      })
      void queryClient.invalidateQueries({ queryKey: diagnosticsKeys.history(connectionId), exact: true })
    },
  })
}

/**
 * Switches protocol tracing; onChanged receives the updated connection, and
 * the switch counts as done when its promise resolves.
 */
export function useSetTrace(connectionId: string, onChanged: (c: Connection) => Promise<void>) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (trace: boolean) => setTrace(connectionId, trace),
    retry: 0,
    onSuccess: async (c) => {
      await onChanged(c)
      void queryClient.invalidateQueries({ queryKey: diagnosticsKeys.history(connectionId), exact: true })
    },
  })
}

export function useReadDeviceIdentification(connectionId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (req: DeviceIdentificationRequest) => readDeviceIdentification(connectionId, req),
    retry: 0,
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: diagnosticsKeys.history(connectionId), exact: true })
    },
  })
}
