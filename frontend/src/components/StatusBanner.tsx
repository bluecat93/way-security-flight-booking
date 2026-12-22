import { Link } from 'react-router-dom'
import type { OrderView } from '../api/types'

/** The final message once the order is finished (confirmed, expired or cancelled). */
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

  if (order.status === 'EXPIRED' || order.status === 'CANCELLED') {
    return (
      <section className="banner banner-error" role="alert">
        <h2>{order.status === 'EXPIRED' ? 'Your seat hold expired' : 'This booking was cleared'}</h2>
        <p>{order.failureReason}</p>
        <Link className="button button-primary" to="/">
          Start a new booking
        </Link>
      </section>
    )
  }

  return null
}
