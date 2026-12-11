import { QueryClient, QueryClientProvider, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { BackendUnreachableError, isSessionMissing } from '@/api/client'
import type { Connection, NewConnection, RecentConnection } from '@/api/connections'
import type { Device, DeviceDraft, DeviceListing, SavedRead } from '@/api/devices'
import { AppShell } from '@/components/app-shell'
import { Link } from '@/components/link'
import { SessionMissing } from '@/components/session-missing'
import { BackendUnreachableBanner, ExposedBanner, StatusBar, UnexpectedAnswerBanner } from '@/components/status-banners'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ConnectionNav } from '@/features/connections/connection-nav'
import { ConnectionView } from '@/features/connections/connection-view'
import { ConnectionForm, type DeviceActions, type FormSource } from '@/features/connections/connection-form'
import {
  queryKeys,
  useClearRecentConnections,
  useLinkToDevice,
  useConnections,
  useRecentConnections,
  useServerStatus,
  useSetReads,
  useStoreConnection,
} from '@/features/connections/queries'
import { StartView } from '@/features/connections/start-view'
import { defaultValues, formValuesOf, type FormValues } from '@/lib/connection-settings'
import { DiagnosticsView } from '@/features/diagnostics/diagnostics-view'
import { DeviceList, DevicesView } from '@/features/devices/devices-view'
import { deviceKeys, useCreateDevice, useDeleteDevice, useDeviceFile, useDevices, useUpdateDevice } from '@/features/devices/queries'
import { ReadPanel } from '@/features/reading/read-panel'
import { WritePanel } from '@/features/writing/write-panel'
import { newReadRow } from '@/lib/device-form'
import { connectionPath, devicePath, navigate, parseRoute, usePathname, type Route } from '@/lib/router'
import { overlaps, type ValuesSnapshot } from '@/lib/values-snapshot'

function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      // Errors show at once, with a Retry action; polling recovers by itself.
      queries: { retry: false },
      mutations: { retry: 0 },
    },
  })
}

export function App() {
  const [queryClient] = useState(createQueryClient)
  return (
    <QueryClientProvider client={queryClient}>
      <TooltipProvider>
        <Shell />
      </TooltipProvider>
    </QueryClientProvider>
  )
}

function title(route: Route, connections: Connection[] | undefined, devices: Device[] | undefined): string {
  switch (route.name) {
    case 'start':
      return 'Modbusly'
    case 'newConnection':
      return 'New connection – Modbusly'
    case 'connection': {
      const c = connections?.find((x) => x.id === route.id)
      const view = route.view === 'diagnostics' ? 'Diagnostics – ' : ''
      return c ? `${view}${c.name ?? `${c.host}:${String(c.port)}`} – Modbusly` : `${view}Connection – Modbusly`
    }
    case 'devices':
      return 'Devices – Modbusly'
    case 'device': {
      const p = devices?.find((x) => x.id === route.id)
      return p ? `Device ${p.name} – Modbusly` : 'Device – Modbusly'
    }
    case 'notFound':
      return 'Page not found – Modbusly'
  }
}

function Shell() {
  const queryClient = useQueryClient()
  const storeConnection = useStoreConnection()
  const pathname = usePathname()
  const route = parseRoute(pathname)
  const status = useServerStatus()
  const connections = useConnections()
  const devices = useDevices()
  const deviceFile = useDeviceFile()
  const recent = useRecentConnections()
  const clearRecent = useClearRecentConnections()
  const createDevice = useCreateDevice()
  const updateDevice = useUpdateDevice()
  const deleteDevice = useDeleteDevice()
  const linkToDevice = useLinkToDevice()

  const [draft, setDraft] = useState<FormValues>(defaultValues)
  const [draftSource, setDraftSource] = useState<FormSource>(null)
  const [closed, setClosed] = useState<NewConnection | null>(null)
  // What the last save or delete of a device did; shown once on the device list.
  const [deviceNotice, setDeviceNotice] = useState<string | null>(null)
  if (deviceNotice !== null && route.name !== 'devices') {
    setDeviceNotice(null)
  }
  // How a device's form opens: with focus on Connect after Connect…, or on
  // the notice after the device was created. It applies to that path only.
  const [deviceArrival, setDeviceArrival] = useState<DeviceArrival | null>(null)
  if (deviceArrival !== null && deviceArrival.path !== pathname) {
    setDeviceArrival(null)
  }
  // The menu (below 768 px) is open for the path it was opened on, so any
  // navigation closes it.
  const [navOpenOn, setNavOpenOn] = useState<string | null>(null)

  const errors = [status.error, connections.error]
  const sessionMissing = errors.some(isSessionMissing)
  const unreachable = errors.some((e) => e instanceof BackendUnreachableError)
  const unexpected = errors.find((e) => e instanceof TypeError)

  useEffect(() => {
    document.title = sessionMissing ? 'Launch link needed – Modbusly' : title(route, connections.data, devices.data)
  })

  // After navigation, move focus into the new view (its marked field, or
  // its heading) so that keyboard and screen reader users start there.
  // The initial page load keeps the browser's focus, so the skip link
  // stays the first tab stop.
  const previousPath = useRef(pathname)
  useEffect(() => {
    if (previousPath.current === pathname) {
      return
    }
    previousPath.current = pathname
    const target =
      document.querySelector<HTMLElement>('#main [data-autofocus]') ?? document.querySelector<HTMLElement>('#main h1')
    target?.focus()
  }, [pathname])

  function retry() {
    void queryClient.refetchQueries({ queryKey: queryKeys.status })
    void queryClient.refetchQueries({ queryKey: queryKeys.connections })
  }

  /**
   * Opens the new connection form with saved settings and focus on
   * Connect: one more press connects (criterion E2). Nothing is sent before.
   */
  function connectWith(values: FormValues, source: FormSource) {
    setDraft(values)
    setDraftSource(source)
    navigate('/connections/new')
  }

  /** Opens the device's form with focus on Connect: one more press connects (E2). */
  function connectWithDevice(p: Device) {
    setDeviceArrival({ path: devicePath(p.id), focus: 'connect', notice: null })
    navigate(devicePath(p.id))
  }

  const deviceActions: DeviceActions = {
    create: async (draft: DeviceDraft) => {
      const created = await createDevice.mutateAsync(draft)
      // Known at once, so that its form opens without waiting for the list.
      queryClient.setQueryData<DeviceListing>(deviceKeys.all, (old) =>
        old === undefined || old.devices.some((d) => d.id === created.id) ? old : { ...old, devices: [...old.devices, created] },
      )
      return created
    },
    update: (id, draft) => updateDevice.mutateAsync({ id, draft }),
    remove: (id) => deleteDevice.mutateAsync(id),
  }

  function connected(c: Connection) {
    setClosed(null)
    void queryClient.invalidateQueries({ queryKey: queryKeys.recent })
    navigate(connectionPath(c.id))
  }

  function deviceDeleted(name: string) {
    setDeviceNotice(`Deleted the device ${name}.`)
    navigate('/devices')
  }

  function connectRecent(r: RecentConnection) {
    const p = r.deviceId === null ? undefined : devices.data?.find((x) => x.id === r.deviceId)
    connectWith(formValuesOf(r), p === undefined ? { kind: 'recent' } : { kind: 'device', id: p.id, name: p.name })
  }

  const deviceList = (
    <DeviceList
      devices={devices.data}
      error={devices.error}
      retrying={devices.isFetching}
      onRetry={() => {
        void devices.refetch()
      }}
      onConnect={connectWithDevice}
    />
  )

  let content
  if (sessionMissing) {
    content = <SessionMissing />
  } else {
    switch (route.name) {
      case 'start':
        content = (
          <StartView
            connections={connections.data}
            closed={closed}
            onConnectAgain={(settings) => {
              setClosed(null)
              const p = settings.deviceId === undefined ? undefined : devices.data?.find((x) => x.id === settings.deviceId)
              connectWith(formValuesOf(settings), p === undefined ? null : { kind: 'device', id: p.id, name: p.name })
            }}
            onDismissClosed={() => {
              setClosed(null)
            }}
            devices={deviceList}
            recent={recent.data}
            onConnectRecent={connectRecent}
            onClearRecent={() => {
              clearRecent.mutate()
            }}
            clearingRecent={clearRecent.isPending}
          />
        )
        break
      case 'newConnection':
        content = (
          <ConnectionForm
            values={draft}
            onValuesChange={setDraft}
            mode={{ kind: 'new', source: draftSource, deviceFile: deviceFile.data }}
            devices={deviceActions}
            onConnected={connected}
            onDeviceCreated={(d) => {
              // The settings now live in the device; the next new form starts empty.
              setDraft(defaultValues)
              setDraftSource(null)
              setDeviceArrival({ path: devicePath(d.id), focus: 'notice', notice: `Saved the new device ${d.name}.` })
              navigate(devicePath(d.id))
            }}
            onDeviceDeleted={deviceDeleted}
          />
        )
        break
      case 'connection':
        content = (
          <ConnectionView
            id={route.id}
            connections={connections.data}
            view={route.view}
            onClosed={(settings) => {
              setClosed(settings)
              navigate('/')
            }}
            renderData={(c) => <ConnectionData connection={c} />}
            deviceNameOf={(c) => devices.data?.find((d) => d.id === c.deviceId)?.name ?? null}
            deviceFile={deviceFile.data}
            onSaveAsDevice={async (c, name) => {
              const created = await deviceActions.create({
                name,
                host: c.host,
                port: c.port,
                unitId: c.unitId,
                connectTimeoutMs: c.connectTimeoutMs,
                responseTimeoutMs: c.responseTimeoutMs,
                reads: c.reads,
              })
              try {
                await linkToDevice.mutateAsync({ id: c.id, deviceId: created.id, name: created.name })
              } catch (err) {
                throw new Error(
                  `The device ${created.name} was saved, but this connection could not refer to it: ${err instanceof Error ? err.message : String(err)}`,
                  { cause: err },
                )
              }
            }}
            onSaveToDevice={async (c, settings) => {
              const d = devices.data?.find((x) => x.id === c.deviceId)
              if (d === undefined) {
                throw new Error('The device of this connection no longer exists.')
              }
              // The settings only: the device keeps its name and saved reads.
              await updateDevice.mutateAsync({
                id: d.id,
                draft: {
                  name: d.name,
                  host: settings.host,
                  port: settings.port,
                  unitId: settings.unitId,
                  connectTimeoutMs: settings.connectTimeoutMs,
                  responseTimeoutMs: settings.responseTimeoutMs,
                  reads: d.reads,
                },
              })
            }}
            renderDiagnostics={(c) => (
              <DiagnosticsView
                connection={c}
                entry={route.view === 'diagnostics' ? route.entry : null}
                onConnectionChanged={storeConnection}
                onSettled={() => {
                  void queryClient.invalidateQueries({ queryKey: queryKeys.connections })
                }}
              />
            )}
          />
        )
        break
      case 'devices':
        content = (
          <DevicesView
            devices={devices.data}
            file={deviceFile.data}
            error={devices.error}
            notice={deviceNotice}
            retrying={devices.isFetching}
            onRetry={() => {
              void devices.refetch()
            }}
            onConnect={connectWithDevice}
          />
        )
        break
      case 'device': {
        const p = devices.data?.find((x) => x.id === route.id)
        if (p === undefined) {
          content = devices.data === undefined && devices.error === null ? (
            <p role="status" className="flex items-center gap-2 text-muted-foreground">
              <Loader2 aria-hidden="true" className="size-4 animate-spin" />
              Loading device…
            </p>
          ) : (
            <section aria-labelledby="view-title" className="space-y-4">
              <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
                Device not found
              </h1>
              <p>No device has this address. It may have been deleted.</p>
              <Link href="/devices" className="underline underline-offset-4">
                Go to the devices
              </Link>
            </section>
          )
          break
        }
        content = (
          <DeviceForm
            key={p.id}
            device={p}
            arrival={deviceArrival}
            actions={deviceActions}
            onConnected={connected}
            onDeleted={deviceDeleted}
          />
        )
        break
      }
      case 'notFound':
        content = (
          <section aria-labelledby="view-title" className="space-y-4">
            <h1 id="view-title" tabIndex={-1} className="text-2xl font-semibold">
              Page not found
            </h1>
            <p>Modbusly has no page at this address.</p>
            <Link href="/" className="underline underline-offset-4">
              Go to the start page
            </Link>
          </section>
        )
        break
    }
  }

  return (
    <AppShell
      nav={sessionMissing ? undefined : <ConnectionNav connections={connections.data} pathname={pathname} />}
      navOpen={navOpenOn === pathname}
      onNavOpenChange={(open) => {
        setNavOpenOn(open ? pathname : null)
      }}
      banners={
        <>
          {unreachable && (
            <BackendUnreachableBanner onRetry={retry} retrying={status.isFetching || connections.isFetching} />
          )}
          {!unreachable && unexpected !== undefined && <UnexpectedAnswerBanner message={unexpected.message} onRetry={retry} />}
          {status.data?.exposed === true && <ExposedBanner />}
        </>
      }
      statusBar={
        <StatusBar
          exposed={status.data?.exposed}
          version={status.data?.version}
          connectionCount={sessionMissing ? undefined : connections.data?.length}
        />
      }
    >
      {content}
    </AppShell>
  )
}

interface DeviceArrival {
  path: string
  focus: 'connect' | 'notice'
  notice: string | null
}

interface DeviceFormProps {
  device: Device
  arrival: DeviceArrival | null
  actions: DeviceActions
  onConnected: (connection: Connection) => void
  onDeleted: (name: string) => void
}

/**
 * The form of a saved device. Its input starts from the saved device and
 * is kept while the page is open; keyed by the device, so another device
 * starts afresh.
 */
function DeviceForm({ device, arrival, actions, onConnected, onDeleted }: DeviceFormProps) {
  const [values, setValues] = useState<FormValues>(() => formValuesOf(device))
  const [reads, setReads] = useState(() => device.reads.map(newReadRow))
  return (
    <ConnectionForm
      values={values}
      onValuesChange={setValues}
      mode={{ kind: 'device', device, reads, onReadsChange: setReads, notice: arrival?.notice ?? null, focus: arrival?.focus ?? 'name' }}
      devices={actions}
      onConnected={onConnected}
      onDeviceCreated={() => undefined}
      onDeviceDeleted={onDeleted}
    />
  )
}

/**
 * The data area of a connection: reading and writing, which share the
 * values of the latest read. The write review compares new values with
 * them, and a write that may have changed some of them marks them stale.
 * Rendered inside the connection's keyed workspace, so it starts empty for
 * each connection.
 */
function ConnectionData({ connection: c }: { connection: Connection }) {
  const queryClient = useQueryClient()
  const devices = useDevices()
  const updateDevice = useUpdateDevice()
  const setReads = useSetReads()
  const [shown, setShown] = useState<ValuesSnapshot | null>(null)
  const device = c.deviceId === null ? null : (devices.data?.find((d) => d.id === c.deviceId) ?? null)
  // Values read before the connection was lost stay stale, also after a
  // reconnect (GLOSSARY.md "Stale value"). Recorded while rendering, as the
  // connection state comes in through props.
  if (shown !== null && !shown.lostSince && c.state !== 'connected') {
    setShown({ ...shown, lostSince: true })
  }

  function refresh() {
    // A request may have made the device Responding, or shown that the
    // connection is gone.
    void queryClient.invalidateQueries({ queryKey: queryKeys.connections })
  }

  /** The device with other saved reads, as the API saves it; the rest of the device stays. */
  function withReads(d: Device, reads: SavedRead[]): DeviceDraft {
    return {
      name: d.name,
      host: d.host,
      port: d.port,
      unitId: d.unitId,
      connectTimeoutMs: d.connectTimeoutMs,
      responseTimeoutMs: d.responseTimeoutMs,
      reads,
    }
  }

  /**
   * Keeps a read: in the connection's device, saved at once, or, without a
   * device, with the connection in Modbusly's memory. Nothing is sent to
   * the Modbus device.
   */
  async function saveRead(read: SavedRead): Promise<void> {
    if (device !== null) {
      await updateDevice.mutateAsync({ id: device.id, draft: withReads(device, [...device.reads, read]) })
      return
    }
    await setReads.mutateAsync({ id: c.id, reads: [...c.reads, read] })
  }

  async function removeRead(read: SavedRead): Promise<void> {
    if (device !== null) {
      await updateDevice.mutateAsync({ id: device.id, draft: withReads(device, device.reads.filter((r) => r.label !== read.label)) })
      return
    }
    await setReads.mutateAsync({ id: c.id, reads: c.reads.filter((r) => r.label !== read.label) })
  }

  return (
    <>
      <ReadPanel
        connection={c}
        shown={shown}
        onValuesRead={setShown}
        onSettled={refresh}
        savedReads={device === null ? { reads: c.reads, deviceName: null } : { reads: device.reads, deviceName: device.name }}
        onSaveRead={saveRead}
        onRemoveRead={removeRead}
      />
      <WritePanel
        connection={c}
        known={shown}
        onValuesRead={setShown}
        onWritten={(table, address, count) => {
          setShown((s) => (s !== null && overlaps(s, table, address, count) ? { ...s, writtenSince: true } : s))
        }}
        onSettled={refresh}
      />
    </>
  )
}
