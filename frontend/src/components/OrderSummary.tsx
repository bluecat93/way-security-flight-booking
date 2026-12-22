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

export function OrderSummary({ order, flight }: { order: OrderView; flight: Flight | undefined }) {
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
        <dt>Seats</dt>
        <dd>{order.seats.length > 0 ? order.seats.join(', ') : 'None yet'}</dd>
        <dt>Order</dt>
        <dd className="mono">{order.orderId}</dd>
      </dl>
    </section>
  )
}
