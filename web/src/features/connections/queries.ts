// Server state of the connections feature, wrapped in TanStack Query.
import { useMutation, useQuery, useQueryClient, type Query } from '@tanstack/react-query'
import { isSessionMissing } from '@/api/client'
import {
  clearRecentConnections,
  createConnection,
  deleteConnection,
  getStatus,
  listConnections,
  listRecentConnections,
  reconnect,
  linkToDevice,
  setReads,
  setWriteMode,
  updateSettings,
  type Connection,
  type NewConnection,
  type WriteMode,
} from '@/api/connections'
import type { SavedRead } from '@/api/devices'

export const queryKeys = {
  status: ['status'] as const,
  connections: ['connections'] as const,
  recent: ['recent-connections'] as const,
}

/**
 * How often the connection list is refreshed while connections exist, so
 * that a connection lost on the device side shows within this time. Listing
 * reads the backend's state only; it sends nothing to any device.
 */
export const CONNECTIONS_REFRESH_MS = 2000

export function useServerStatus() {
  return useQuery({ queryKey: queryKeys.status, queryFn: getStatus, staleTime: Infinity })
}

export function useConnections() {
  return useQuery({
    queryKey: queryKeys.connections,
    queryFn: listConnections,
    refetchInterval: (query: Query<Connection[]>) =>
      isSessionMissing(query.state.error) || !query.state.data?.length ? false : CONNECTIONS_REFRESH_MS,
  })
}

/**
 * Puts a connection into the cached list, replacing an older copy. A
 * refresh of the list that started before this answer is cancelled first,
 * so that its older data cannot overwrite the answer when it arrives.
 */
export function useStoreConnection() {
  const queryClient = useQueryClient()
  return async (connection: Connection) => {
    await queryClient.cancelQueries({ queryKey: queryKeys.connections })
    queryClient.setQueryData<Connection[]>(queryKeys.connections, (list = []) =>
      list.some((c) => c.id === connection.id)
        ? list.map((c) => (c.id === connection.id ? connection : c))
        : [...list, connection],
    )
  }
}

function useForgetConnection() {
  const queryClient = useQueryClient()
  return (id: string) => {
    queryClient.setQueryData<Connection[]>(queryKeys.connections, (list = []) => list.filter((c) => c.id !== id))
  }
}

/**
 * Creates and connects a connection. Never retried: each attempt is a user
 * action. The caller decides whether the result enters the list, because a
 * failed or cancelled attempt is removed again.
 */
export function useCreateConnection() {
  return useMutation({
    mutationFn: (settings: NewConnection) => createConnection(settings),
    retry: 0,
  })
}

export function useReconnect() {
  const store = useStoreConnection()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => reconnect(id),
    retry: 0,
    onSuccess: async (c) => {
      await store(c)
      // A successful reconnect moves the settings to the top of the recent connections.
      void queryClient.invalidateQueries({ queryKey: queryKeys.recent })
    },
  })
}

/** Closes a connection and removes it from the session (DELETE). */
export function useDeleteConnection() {
  const forget = useForgetConnection()
  return useMutation({
    mutationFn: (id: string) => deleteConnection(id),
    retry: 0,
    onSuccess: (_, id) => {
      forget(id)
    },
  })
}

/** Switches between read-only and writes enabled. Never retried. */
export function useSetWriteMode() {
  const store = useStoreConnection()
  return useMutation({
    mutationFn: ({ id, mode }: { id: string; mode: WriteMode }) => setWriteMode(id, mode),
    retry: 0,
    onSuccess: store,
  })
}

/** Replaces a connection's own saved reads; nothing is sent to the device. Never retried. */
export function useSetReads() {
  const store = useStoreConnection()
  return useMutation({
    mutationFn: ({ id, reads }: { id: string; reads: SavedRead[] }) => setReads(id, reads),
    retry: 0,
    onSuccess: store,
  })
}

/** Refers a connection to the device it was saved as and clears its own reads. Never retried. */
export function useLinkToDevice() {
  const store = useStoreConnection()
  return useMutation({
    mutationFn: ({ id, deviceId, name }: { id: string; deviceId: string; name: string }) => linkToDevice(id, deviceId, name),
    retry: 0,
    onSuccess: store,
  })
}

/** Changes the settings of an open connection and reconnects it. Never retried. */
export function useUpdateSettings() {
  const store = useStoreConnection()
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, settings }: { id: string; settings: Omit<NewConnection, 'deviceId'> }) => updateSettings(id, settings),
    retry: 0,
    onSuccess: async (c) => {
      await store(c)
      void queryClient.invalidateQueries({ queryKey: queryKeys.recent })
      // The change is an entry of the operation history.
      void queryClient.invalidateQueries({ queryKey: ['history', c.id] })
    },
  })
}

/** The settings this session connected with recently; Modbusly keeps them in memory only. */
export function useRecentConnections() {
  return useQuery({ queryKey: queryKeys.recent, queryFn: listRecentConnections })
}

export function useClearRecentConnections() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: clearRecentConnections,
    retry: 0,
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.recent }),
  })
}
