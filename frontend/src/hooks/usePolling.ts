import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * Calls `fetcher` now and then every `intervalMs` while `enabled` is true.
 * This is how the page stays "real-time" (decision D11 in PROJECT_PLAN.md).
 *
 * - A new call only starts after the previous one finished, so slow
 *   responses never pile up.
 * - `keepGoing(data)` (optional) stops the polling once it returns false,
 *   e.g. when an order is finished and can't change any more.
 * - `refresh()` fetches immediately (e.g. right after the user acts).
 */
export function usePolling<T>(
  fetcher: () => Promise<T>,
  intervalMs: number,
  enabled = true,
  keepGoing?: (data: T) => boolean,
) {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<unknown>(null)

  // Keep the latest callbacks without restarting the polling loop.
  const fetcherRef = useRef(fetcher)
  const keepGoingRef = useRef(keepGoing)
  useEffect(() => {
    fetcherRef.current = fetcher
    keepGoingRef.current = keepGoing
  }, [fetcher, keepGoing])

  const refresh = useCallback(async () => {
    try {
      const result = await fetcherRef.current()
      setData(result)
      setError(null)
      return result
    } catch (err) {
      setError(err)
      return null // keep polling after errors: the server may come back
    }
  }, [])

  useEffect(() => {
    if (!enabled) return
    let stopped = false
    let timer: ReturnType<typeof setTimeout> | undefined

    const tick = async () => {
      const result = await refresh()
      const more = result === null || !keepGoingRef.current || keepGoingRef.current(result)
      if (!stopped && more) timer = setTimeout(tick, intervalMs)
    }
    tick()

    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [enabled, intervalMs, refresh, fetcher])

  return { data, error, refresh }
}
