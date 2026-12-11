import { useEffect, useState } from 'react'
import { formatAge } from '@/lib/time'

/**
 * The age of the values, updated every second. A component of its own, so
 * that the clock re-renders this text only, not the table.
 */
export function Age({ iso }: { iso: string }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = window.setInterval(() => {
      setNow(Date.now())
    }, 1000)
    return () => {
      window.clearInterval(timer)
    }
  }, [])
  return formatAge(iso, now)
}
