import type { Flight, OrderStatus, OrderView } from '../api/types'
import { formatDeparture } from '../format'

const STATUS_TEXT: Record<OrderStatus, string> = {
  CREATED: 'Choose your seats',
  SEATS_HELD: 'Seats held',
  PAYMENT_PENDING: 'Processing payment',
  CONFIRMED: 'Confirmed',
  EXPIRED: 'Expired',
  FAILED: 'Payment failed',
  CANCELLED: 'Cancelled',
}

// In these states the order's seats went back to the flight. The API still
// lists them (the order's last selection), so we label them as released.
const RELEASED: readonly OrderStatus[] = ['EXPIRED', 'FAILED', 'CANCELLED']

export function OrderSummary({ order, flight }: { order: OrderView; flight: Flight | undefined }) {
  const released = RELEASED.includes(order.status)
  return (
    <section className="card summary" aria-label="Order summary">
      <div className="summary-head">
        <h2>
          {flight ? `${flight.from} → ${flight.to}` : order.flightId}
        </h2>
        <span className={`badge badge-${order.status.toLowerCase()}`}>{STATUS_TEXT[order.status]}</span>
      </div>
      {flight && (
        <p className="muted">
          Flight {flight.id} · {formatDeparture(flight.departureTime)} · {flight.aircraft}
        </p>
      )}
      <dl className="summary-list">
        <dt>{released && order.seats.length > 0 ? 'Seats (released)' : 'Seats'}</dt>
        <dd className={released ? 'seats-released' : undefined}>
          {order.seats.length > 0 ? order.seats.join(', ') : 'None yet'}
        </dd>
        <dt>Order</dt>
        <dd className="mono">{order.orderId}</dd>
      </dl>
    </section>
  )
}
