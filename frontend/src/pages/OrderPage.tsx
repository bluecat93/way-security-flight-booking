import { useCallback, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { ApiError, api } from '../api/client'
import { isTerminal, type Flight, type OrderView } from '../api/types'
import { clearActiveOrderId, setActiveOrderId } from '../activeOrder'
import { CountdownTimer } from '../components/CountdownTimer'
import { OrderSummary } from '../components/OrderSummary'
import { PaymentForm } from '../components/PaymentForm'
import { SeatMap } from '../components/SeatMap'
import { StatusBanner } from '../components/StatusBanner'
import { errorMessage } from '../format'
import { usePolling } from '../hooks/usePolling'

const ORDER_POLL_MS = 1000
const SEATS_POLL_MS = 2000

const keepPollingOrder = (order: OrderView) => !isTerminal(order.status)

function sameSeats(a: readonly string[], b: readonly string[]) {
  return a.length === b.length && a.every((s) => b.includes(s))
}

/**
 * The booking page for one order. All state lives on the server (in the
 * order's Temporal workflow); this page polls it, so refreshing or opening
 * the link in another tab shows the same order.
 */
export function OrderPage() {
  const { orderId = '' } = useParams()
  const [flights, setFlights] = useState<Flight[]>([])
  const [draft, setDraft] = useState<string[] | null>(null) // null = same as the order's seats
  const [message, setMessage] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [paying, setPaying] = useState(false)
  const [testCodes, setTestCodes] = useState(false)

  useEffect(() => {
    api.listFlights().then(setFlights, () => {})
    // Only mention the test payment codes when the server has them turned on.
    api.health().then((h) => setTestCodes(h.testPaymentCodes === true), () => {})
  }, [])

  // Poll the order every second until it is finished (then it can't change).
  const orderPoll = usePolling(
    useCallback(() => api.getOrder(orderId), [orderId]),
    ORDER_POLL_MS,
    true,
    keepPollingOrder,
  )
  const order = orderPoll.data
  const finished = order ? isTerminal(order.status) : false

  // Remember this order as "the booking in progress" until it's finished,
  // so the flights page can offer to continue it instead of starting over.
  const loadedOrderId = order?.orderId
  useEffect(() => {
    if (!loadedOrderId) return
    if (finished) clearActiveOrderId(loadedOrderId)
    else setActiveOrderId(loadedOrderId)
  }, [loadedOrderId, finished])

  // Poll the seat map every 2 s (others' holds appear and disappear).
  const flightId = order?.flightId
  const seatsPoll = usePolling(
    useCallback(() => api.getFlightSeats(flightId ?? ''), [flightId]),
    SEATS_POLL_MS,
    Boolean(flightId) && !finished,
  )
  // One last seat refresh when the order finishes, so the map shows the final state.
  const refreshSeats = seatsPoll.refresh
  useEffect(() => {
    if (finished && flightId) refreshSeats()
  }, [finished, flightId, refreshSeats])

  if (orderPoll.error instanceof ApiError && orderPoll.error.code === 'ORDER_NOT_FOUND') {
    return (
      <section className="banner banner-error" role="alert">
        <h2>Order not found</h2>
        <p>This booking doesn't exist. It may have been mistyped.</p>
        <Link className="button button-primary" to="/">
          Back to flights
        </Link>
      </section>
    )
  }
  if (!order) {
    return orderPoll.error ? (
      <p className="alert" role="alert">
        {errorMessage(orderPoll.error)}
      </p>
    ) : (
      <p className="muted">Loading your booking…</p>
    )
  }

  const flight = flights.find((f) => f.id === order.flightId)
  // After an expired, failed or cancelled order the seats were released: they're no longer "mine".
  const released = order.status === 'EXPIRED' || order.status === 'FAILED' || order.status === 'CANCELLED'
  const mySeats = released ? [] : order.seats
  const selection = draft ?? mySeats
  const editable = order.status === 'CREATED' || order.status === 'SEATS_HELD'
  const selectionChanged = !sameSeats(selection, order.seats)

  const toggleSeat = (seatId: string) => {
    setMessage(null)
    setDraft(selection.includes(seatId) ? selection.filter((s) => s !== seatId) : [...selection, seatId])
  }

  const saveSeats = async () => {
    setSaving(true)
    setMessage(null)
    try {
      await api.setSeats(order.orderId, selection)
      setDraft(null)
    } catch (err) {
      if (err instanceof ApiError && err.code === 'SEAT_UNAVAILABLE') {
        const taken = err.details?.seats ?? []
        setDraft(selection.filter((s) => !taken.includes(s)))
        setMessage(`Sorry, ${taken.join(', ') || 'some seats'} just got taken by someone else. Please pick other seats.`)
      } else {
        setMessage(errorMessage(err))
      }
    } finally {
      setSaving(false)
      orderPoll.refresh()
      seatsPoll.refresh()
    }
  }

  const pay = async (code: string) => {
    setPaying(true)
    setMessage(null)
    try {
      await api.submitPayment(order.orderId, code)
    } catch (err) {
      setMessage(errorMessage(err))
    } finally {
      setPaying(false)
      orderPoll.refresh()
    }
  }

  return (
    <>
      <div className="order-top">
        <OrderSummary order={order} flight={flight} />
        <CountdownTimer holdExpiresAt={order.holdExpiresAt} status={order.status} />
      </div>

      <StatusBanner order={order} />

      {message && (
        <p className="alert" role="alert">
          {message}
        </p>
      )}

      <div className="order-main">
        <section className="card" aria-label="Seats">
          <div className="section-head">
            <h3>{editable ? 'Choose your seats' : 'Seats'}</h3>
            {editable && (
              <button
                type="button"
                className="button button-primary"
                disabled={!selectionChanged || saving}
                onClick={saveSeats}
              >
                {saving
                  ? 'Saving…'
                  : selection.length === 0
                    ? 'Release all seats'
                    : order.seats.length === 0
                      ? 'Hold these seats'
                      : 'Update seats'}
              </button>
            )}
          </div>
          {editable && selectionChanged && selection.length > 0 && (
            <p className="muted small">Selected: {selection.join(', ')} — not held until you save.</p>
          )}
          {editable && selectionChanged && selection.length === 0 && (
            <p className="muted small">No seats selected — saving releases {order.seats.join(', ')}.</p>
          )}
          {flight && seatsPoll.data ? (
            <SeatMap
              flight={flight}
              seats={seatsPoll.data.seats}
              mySeats={mySeats}
              draft={selection}
              onToggle={toggleSeat}
              disabled={!editable || saving}
            />
          ) : (
            <p className="muted">Loading seat map…</p>
          )}
        </section>

        {!isTerminal(order.status) && (
          <PaymentForm
            canPay={order.status === 'SEATS_HELD' && !selectionChanged && !saving}
            pending={order.status === 'PAYMENT_PENDING'}
            payment={order.payment}
            submitting={paying}
            testCodes={testCodes}
            onSubmit={pay}
          />
        )}
      </div>
    </>
  )
}
