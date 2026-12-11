// Devices (docs/api.md, "Devices"): saved connection settings and saved
// reads, stored by Modbusly in one file on the computer it runs on.
// Answers are narrowed from unknown before they reach components.
import { request } from '@/api/client'
import { number, record, string } from '@/api/parse'

/** A data table as the API names it. */
export type DeviceTable = 'coils' | 'discreteInputs' | 'inputRegisters' | 'holdingRegisters'

export const deviceTables: readonly DeviceTable[] = ['coils', 'discreteInputs', 'inputRegisters', 'holdingRegisters']

/** A saved read: a labelled read request of one data table. */
export interface SavedRead {
  label: string
  table: DeviceTable
  /** Zero-based start address 0–65535 (APP §4.4). */
  address: number
  /** 1–2000 for coils and discrete inputs, 1–125 for registers (APP §6.1–§6.4). */
  quantity: number
}

/** What the user saves: a device without its ID and timestamps. */
export interface DeviceDraft {
  name: string
  host: string
  port: number
  unitId: number
  connectTimeoutMs: number
  responseTimeoutMs: number
  reads: SavedRead[]
}

export interface Device extends DeviceDraft {
  id: string
  createdAt: string
  updatedAt: string
}

/** Limits of docs/devices.md; the backend enforces them as well. */
export const MAX_READS = 256
export const MAX_NAME_LENGTH = 64

/** Every device, and the device file Modbusly keeps them in. */
export interface DeviceListing {
  devices: Device[]
  /** Absolute path of devices.json on the computer that runs Modbusly; shown, never sent. */
  file: string
}

export function listDevices(): Promise<DeviceListing> {
  return request('/devices').then((body) => {
    const list = record(body, 'device list')
    if (!Array.isArray(list.devices)) {
      throw new TypeError('device list: "devices" is not an array')
    }
    const file = string(list, 'file')
    if (file === '') {
      throw new TypeError('device list: "file" is empty')
    }
    return { devices: list.devices.map(parseDevice), file }
  })
}

export function getDevice(id: string): Promise<Device> {
  return request(`/devices/${encodeURIComponent(id)}`).then(parseDevice)
}

/** Saves a new device. Nothing is sent to any server. */
export function createDevice(draft: DeviceDraft): Promise<Device> {
  return request('/devices', { method: 'POST', body: draft }).then(parseDevice)
}

/** Replaces a device. Open connections keep the settings they were opened with. */
export function updateDevice(id: string, draft: DeviceDraft): Promise<Device> {
  return request(`/devices/${encodeURIComponent(id)}`, { method: 'PUT', body: draft }).then(parseDevice)
}

export function deleteDevice(id: string): Promise<void> {
  return request(`/devices/${encodeURIComponent(id)}`, { method: 'DELETE' }).then(() => undefined)
}

export function parseDevice(body: unknown): Device {
  const d = record(body, 'device')
  const reads = d.reads
  if (!Array.isArray(reads)) {
    throw new TypeError('device: "reads" is not an array')
  }
  return {
    id: string(d, 'id'),
    name: string(d, 'name'),
    host: string(d, 'host'),
    port: number(d, 'port'),
    unitId: number(d, 'unitId'),
    connectTimeoutMs: number(d, 'connectTimeoutMs'),
    responseTimeoutMs: number(d, 'responseTimeoutMs'),
    reads: reads.map(parseSavedRead),
    createdAt: string(d, 'createdAt'),
    updatedAt: string(d, 'updatedAt'),
  }
}

export function parseSavedRead(body: unknown): SavedRead {
  const r = record(body, 'saved read')
  const table = r.table
  if (typeof table !== 'string' || !(deviceTables as readonly string[]).includes(table)) {
    throw new TypeError(`saved read: unknown table ${JSON.stringify(table)}`)
  }
  const address = number(r, 'address')
  if (!Number.isInteger(address) || address < 0 || address > 0xffff) {
    throw new TypeError('saved read: "address" is not an address 0–65535')
  }
  const quantity = number(r, 'quantity')
  if (!Number.isInteger(quantity) || quantity < 1 || address + quantity > 0x10000) {
    throw new TypeError('saved read: "quantity" is not a quantity within the data table')
  }
  return { label: string(r, 'label'), table: table as DeviceTable, address, quantity }
}
