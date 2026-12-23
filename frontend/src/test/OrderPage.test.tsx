import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { OrderStatus, OrderView } from '../api/types'
import { OrderPage } from '../pages/OrderPage'

const flight = {
  id: 'FB101', from: 'TLV', to: 'LHR', departureTime: '2027-02-15T08:30:00Z', aircraft: 'A320',
  rows: 2, seatLetters: ['A', 'B'], aisleAfter: [],
}
const seatMap = {
  flightId: 'FB101',
  seats: ['1A', '1B', '2A', '2B'].map((id) => ({ seatId: id, row: Number(id[0]), letter: id[1], status: 'available' })),
}
const order = (status: OrderStatus, extra: Partial<OrderView> = {}): OrderView => ({
  orderId: 'abc', flightId: 'FB101', status, seats: [], holdExpiresAt: null,
  payment: { attempts: 0, maxAttempts: 3 }, createdAt: '', updatedAt: '', ...extra,
})

/** Fake API. `putSeats` answers PUT /api/orders/abc/seats. */
function mockApi(current: OrderView, putSeats?: () => Response) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
    if (url === '/api/health') return json({ status: 'ok', temporal: 'up', holdDurationSeconds: 900, testPaymentCodes: false })
    if (url === '/api/flights') return json([flight])
    if (url === '/api/flights/FB101/seats') return json(seatMap)
    if (url === '/api/orders/abc' && init?.method === 'GET') return json(current)
    if (url === '/api/orders/abc/seats' && init?.method === 'PUT' && putSeats) return putSeats()
    throw new Error(`unexpected ${init?.method ?? 'GET'} ${url}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const orderCalls = (fetchMock: ReturnType<typeof mockApi>) =>
  fetchMock.mock.calls.filter(([url, init]) => url === '/api/orders/abc' && init?.method === 'GET').length

function renderPage() {
  render(
    <MemoryRouter initialEntries={['/orders/abc']}>
      <Routes>
        <Route path="/orders/:orderId" element={<OrderPage />} />
      </Routes>
    </MemoryRouter>,
  )
}

beforeEach(() => localStorage.clear())
afterEach(() => vi.unstubAllGlobals())

describe('OrderPage', () => {
  it('shows "Hold these seats" (not "Release all seats") on a new order with no seats', async () => {
    mockApi(order('CREATED'))
    renderPage()
    expect(await screen.findByRole('button', { name: 'Hold these seats' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: 'Release all seats' })).not.toBeInTheDocument()
  })

  it('explains which seats were taken when holding fails with SEAT_UNAVAILABLE', async () => {
    mockApi(order('CREATED'), () =>
      new Response(
        JSON.stringify({ error: { code: 'SEAT_UNAVAILABLE', message: 'taken', details: { seats: ['1B'] } } }),
        { status: 409 },
      ),
    )
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: /^Seat 1A/ }))
    fireEvent.click(screen.getByRole('button', { name: /^Seat 1B/ }))
    fireEvent.click(screen.getByRole('button', { name: 'Hold these seats' }))

    expect(await screen.findByText(/1B just got taken by someone else/)).toBeInTheDocument()
    // The taken seat is dropped from the selection; the other one stays.
    expect(screen.getByText(/Selected: 1A —/)).toBeInTheDocument()
  })

  it('lets the user release all held seats by unselecting them', async () => {
    const fetchMock = mockApi(order('SEATS_HELD', { seats: ['1A'] }), () =>
      new Response(JSON.stringify(order('CREATED')), { status: 200 }),
    )
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: /^Seat 1A/ }))
    expect(screen.getByText(/saving releases 1A/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Release all seats' }))

    await waitFor(() => {
      const put = fetchMock.mock.calls.find(([url, init]) => url === '/api/orders/abc/seats' && init?.method === 'PUT')
      expect(put && JSON.parse(String(put[1]?.body))).toEqual({ seats: [] })
    })
  })

  it('shows payment progress while paying', async () => {
    mockApi(order('PAYMENT_PENDING', { seats: ['1A'], payment: { attempts: 2, maxAttempts: 3, lastError: 'attempt 1: payment declined' } }))
    renderPage()

    expect(await screen.findByText('Processing payment…')).toBeInTheDocument()
    expect(screen.getByText(/of 3/)).toHaveTextContent('Attempt 2 of 3')
    expect(screen.getByRole('timer')).toHaveTextContent('Stopped')
    // Seats are still the order's while paying: no "released" label.
    const summary = within(screen.getByLabelText('Order summary'))
    expect(summary.getByText('Seats')).toBeInTheDocument()
    expect(summary.queryByText('Seats (released)')).not.toBeInTheDocument()
  })

  it('shows the failure reason for a FAILED order and stops polling', async () => {
    const reason = 'Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released. Please start a new booking.'
    const fetchMock = mockApi(order('FAILED', { seats: ['1A'], failureReason: reason }))
    renderPage()

    expect(await screen.findByRole('alert')).toHaveTextContent(reason)
    expect(screen.queryByLabelText('Payment')).not.toBeInTheDocument()

    // The summary shows the last selection as released, not as held.
    const summary = within(screen.getByLabelText('Order summary'))
    expect(summary.getByText('Seats (released)')).toBeInTheDocument()
    expect(summary.getByText('1A')).toHaveClass('seats-released')

    // The order is finished, so no more polling: wait longer than one poll interval.
    await new Promise((r) => setTimeout(r, 1500))
    await waitFor(() => expect(orderCalls(fetchMock)).toBe(1))
  })

  it('keeps the seat map live after the order is confirmed', async () => {
    const fetchMock = mockApi(order('CONFIRMED', { seats: ['1A'] }))
    renderPage()
    await screen.findByLabelText('Order summary')

    // The order is finished, but other travellers can still change the flight's
    // seats, so the seat map keeps refreshing (every 2 s).
    const seatCalls = () => fetchMock.mock.calls.filter(([url]) => url === '/api/flights/FB101/seats').length
    await waitFor(() => expect(seatCalls()).toBeGreaterThanOrEqual(2), { timeout: 3500 })
    expect(orderCalls(fetchMock)).toBe(1)
  })
})
