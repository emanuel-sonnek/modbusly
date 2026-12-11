// Server state of the devices feature, wrapped in TanStack Query. Devices
// live in Modbusly's device file; reading or saving them sends nothing to
// any device.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createDevice, deleteDevice, listDevices, updateDevice, type DeviceDraft, type DeviceListing } from '@/api/devices'

export const deviceKeys = {
  all: ['devices'] as const,
}

/** The saved devices. */
export function useDevices() {
  return useQuery({ queryKey: deviceKeys.all, queryFn: listDevices, select: selectDevices })
}

/** The path of the device file, from the same answer as useDevices. */
export function useDeviceFile() {
  return useQuery({ queryKey: deviceKeys.all, queryFn: listDevices, select: selectFile })
}

function selectDevices(list: DeviceListing) {
  return list.devices
}

function selectFile(list: DeviceListing) {
  return list.file
}

/** Saves a new device; never retried, each save is a user action. */
export function useCreateDevice() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (draft: DeviceDraft) => createDevice(draft),
    retry: 0,
    onSettled: () => queryClient.invalidateQueries({ queryKey: deviceKeys.all }),
  })
}

export function useUpdateDevice() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, draft }: { id: string; draft: DeviceDraft }) => updateDevice(id, draft),
    retry: 0,
    onSettled: () => queryClient.invalidateQueries({ queryKey: deviceKeys.all }),
  })
}

export function useDeleteDevice() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteDevice(id),
    retry: 0,
    onSettled: () => queryClient.invalidateQueries({ queryKey: deviceKeys.all }),
  })
}
