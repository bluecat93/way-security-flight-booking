import { Link } from 'react-router-dom'
import type { OrderView } from '../api/types'

const FAILURE_TITLES: Partial<Record<OrderView['status'], string>> = {
  EXPIRED: 'Your seat hold expired',
  FAILED: 'Payment failed',
  CANCELLED: 'This booking was cleared',
}

/**
 * The final message once the order is finished. For a failed order the text
 * comes from the server (failureReason), so the UI never makes up its own.
 */
export function StatusBanner({ order }: { order: OrderView }) {
  if (order.status === 'CONFIRMED') {
    return (
      <section className="banner banner-success" role="status">
        <h2>You're booked! ✈️</h2>
        <p>
          Seats <strong>{order.seats.join(', ')}</strong> are confirmed. Your booking reference is{' '}
          <strong className="mono">{order.confirmationCode}</strong>. A confirmation has been sent.
        </p>
        <Link className="button" to="/">
          Book another flight
        </Link>
      </section>
    )
  }

  const title = FAILURE_TITLES[order.status]
  if (title) {
    return (
      <section className="banner banner-error" role="alert">
        <h2>{title}</h2>
        <p>{order.failureReason}</p>
        <Link className="button button-primary" to="/">
          Start a new booking
        </Link>
      </section>
    )
  }

  return null
}
