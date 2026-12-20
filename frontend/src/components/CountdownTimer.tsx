import type { OrderStatus } from '../api/types'
import { formatRemaining, useCountdown } from '../hooks/useCountdown'

interface CountdownTimerProps {
  holdExpiresAt: string | null
  status: OrderStatus
}

/** Shows how long the seats stay held. Paused (no countdown) during payment. */
export function CountdownTimer({ holdExpiresAt, status }: CountdownTimerProps) {
  const left = useCountdown(holdExpiresAt)

  if (status === 'PAYMENT_PENDING') {
    return (
      <div className="timer timer-paused" role="timer">
        <span className="timer-label">Seat hold</span>
        <span className="timer-value">Paused</span>
        <span className="timer-hint">while your payment is processed</span>
      </div>
    )
  }
  if (left === null) return null

  const urgent = left < 60_000
  return (
    <div className={urgent ? 'timer timer-urgent' : 'timer'} role="timer" aria-live={urgent ? 'polite' : 'off'}>
      <span className="timer-label">{status === 'CREATED' ? 'Pick seats within' : 'Seats held for'}</span>
      <span className="timer-value">{formatRemaining(left)}</span>
      <span className="timer-hint">{left === 0 ? 'Releasing seats…' : 'Changing seats restarts the timer'}</span>
    </div>
  )
}
