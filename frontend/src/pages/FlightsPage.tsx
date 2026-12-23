import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { api } from '../api/client'
import { isTerminal, type Flight, type OrderView } from '../api/types'
import { clearActiveOrderId, getActiveOrderId, setActiveOrderId } from '../activeOrder'
import { DebugReset } from '../components/DebugReset'
import { errorMessage, formatDeparture, formatDuration } from '../format'

/** Home page: pick a flight. Booking creates an order and opens its page. */
export function FlightsPage() {
  const navigate = useNavigate()
  const [flights, setFlights] = useState<Flight[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [creating, setCreating] = useState<string | null>(null)
  // A booking this browser started and hasn't finished yet, if any.
  const [activeOrder, setActiveOrder] = useState<OrderView | null>(null)
  // The server's seat hold time (from its config file), once known.
  const [holdSeconds, setHoldSeconds] = useState<number | null>(null)

  useEffect(() => {
    api.listFlights().then(setFlights, (err) => setError(errorMessage(err)))
    api.health().then((h) => setHoldSeconds(h.holdDurationSeconds), () => {})

    const activeId = getActiveOrderId()
    if (activeId) {
      api.getOrder(activeId).then(
        (order) => (isTerminal(order.status) ? clearActiveOrderId(activeId) : setActiveOrder(order)),
        () => clearActiveOrderId(activeId), // unknown order: forget it
      )
    }
  }, [])

  const book = async (flightId: string) => {
    // Already booking this flight? Go back to that booking instead of
    // starting a second order (the first one would still hold your seats).
    if (activeOrder?.flightId === flightId) {
      navigate(`/orders/${activeOrder.orderId}`)
      return
    }
    setCreating(flightId)
    setError(null)
    try {
      const order = await api.createOrder(flightId)
      setActiveOrderId(order.orderId)
      navigate(`/orders/${order.orderId}`)
    } catch (err) {
      setError(errorMessage(err))
      setCreating(null)
    }
  }

  const activeFlight = flights?.find((f) => f.id === activeOrder?.flightId)

  return (
    <>
      <h1>Choose a flight</h1>
      <p className="muted">
        Pick a flight, choose your seats, and pay.
        {holdSeconds ? ` Seats are held for you for ${formatDuration(holdSeconds)}.` : ''}
      </p>

      {activeOrder && (
        <section className="banner banner-info" aria-label="Booking in progress">
          <div>
            <strong>You have a booking in progress</strong>
            <p className="muted">
              {activeFlight ? `${activeFlight.from} → ${activeFlight.to}` : activeOrder.flightId}
              {activeOrder.seats.length > 0 ? ` · seats ${activeOrder.seats.join(', ')} held` : ' · no seats yet'}
            </p>
          </div>
          <Link className="button button-primary" to={`/orders/${activeOrder.orderId}`}>
            Continue booking
          </Link>
        </section>
      )}

      {error && (
        <p className="alert" role="alert">
          {error}
        </p>
      )}
      {!flights && !error && <p className="muted">Loading flights…</p>}

      <ul className="flight-list">
        {flights?.map((f) => (
          <li key={f.id} className="card flight">
            <div>
              <div className="flight-route">
                {f.from} <span aria-hidden="true">→</span>
                <span className="visually-hidden">to</span> {f.to}
              </div>
              <div className="muted">
                {formatDeparture(f.departureTime)} · {f.aircraft} · Flight {f.id}
              </div>
            </div>
            <button
              type="button"
              className="button button-primary"
              disabled={creating !== null}
              onClick={() => book(f.id)}
            >
              {creating === f.id ? 'Starting…' : activeOrder?.flightId === f.id ? 'Continue booking' : 'Select seats'}
            </button>
          </li>
        ))}
      </ul>

      <DebugReset
        onDone={() => {
          // The booking in progress (if any) was cancelled by the reset.
          if (activeOrder) clearActiveOrderId(activeOrder.orderId)
          setActiveOrder(null)
        }}
      />
    </>
  )
}
