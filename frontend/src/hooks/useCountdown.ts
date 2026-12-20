import { useEffect, useState } from 'react'
import { serverNow } from '../api/client'

/** Milliseconds left until `expiresAt` (never negative). */
export function remainingMs(expiresAt: string, nowMs: number): number {
  return Math.max(0, Date.parse(expiresAt) - nowMs)
}

/** 125_000 ms → "02:05". Rounds up, so "00:00" only shows when time is truly up. */
export function formatRemaining(ms: number): string {
  const totalSeconds = Math.ceil(ms / 1000)
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  return `${String(minutes).padStart(2, '0')}:${String(seconds).padStart(2, '0')}`
}

/**
 * Live countdown to `expiresAt` (an ISO time from the server), using the
 * server's clock. Returns null when there is no running timer.
 * The clock ticks 4× per second so the display never lags a whole second.
 */
export function useCountdown(expiresAt: string | null, now: () => number = serverNow): number | null {
  const [nowMs, setNowMs] = useState(now)

  useEffect(() => {
    if (!expiresAt) return
    const id = setInterval(() => setNowMs(now()), 250)
    return () => clearInterval(id)
  }, [expiresAt, now])

  // Derived during render: no extra state to keep in sync.
  return expiresAt ? remainingMs(expiresAt, nowMs) : null
}
