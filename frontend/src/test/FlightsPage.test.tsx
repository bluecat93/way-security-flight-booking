import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getActiveOrderId, setActiveOrderId } from '../activeOrder'
import { FlightsPage } from '../pages/FlightsPage'

const flights = [
  { id: 'FB101', from: 'TLV', to: 'LHR', departureTime: '2027-02-15T08:30:00Z', aircraft: 'A320', rows: 10, seatLetters: ['A'], aisleAfter: [] },
  { id: 'FB202', from: 'TLV', to: 'JFK', departureTime: '2027-02-18T22:15:00Z', aircraft: '737', rows: 10, seatLetters: ['A'], aisleAfter: [] },
]
const order = (status: string) => ({
  orderId: 'abc', flightId: 'FB101', status, seats: ['4A', '4B'], holdExpiresAt: null,
  payment: { attempts: 0, maxAttempts: 3 }, createdAt: '', updatedAt: '',
})

/** Fake API: GET /api/flights, GET /api/orders/abc, POST /api/orders. */
function mockApi(orderStatus: string | null, holdDurationSeconds = 900) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
    if (url === '/api/health') return json({ status: 'ok', temporal: 'up', holdDurationSeconds, testPaymentCodes: false })
    if (url === '/api/flights') return json(flights)
    if (url === '/api/orders/abc') return orderStatus ? json(order(orderStatus)) : json({ error: { code: 'ORDER_NOT_FOUND', message: 'x' } }, 404)
    if (url === '/api/orders' && init?.method === 'POST') return json({ ...order('CREATED'), orderId: 'new-order', seats: [] }, 201)
    throw new Error(`unexpected ${url}`)
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

function renderPage() {
  render(
    <MemoryRouter initialEntries={['/']}>
      <Routes>
        <Route path="/" element={<FlightsPage />} />
        <Route path="/orders/:orderId" element={<p>order page {window.location.pathname}</p>} />
      </Routes>
    </MemoryRouter>,
  )
}

beforeEach(() => localStorage.clear())
afterEach(() => vi.unstubAllGlobals())

describe('FlightsPage with a booking in progress', () => {
  it('offers to continue the unfinished booking instead of starting a new one', async () => {
    setActiveOrderId('abc')
    const fetchMock = mockApi('SEATS_HELD')
    renderPage()

    expect(await screen.findByText('You have a booking in progress')).toBeInTheDocument()
    expect(screen.getByText(/seats 4A, 4B held/)).toBeInTheDocument()

    // The same flight's button resumes the booking: no new order is created.
    fireEvent.click(await screen.findByRole('button', { name: 'Continue booking' }))
    expect(await screen.findByText(/order page/)).toBeInTheDocument()
    expect(fetchMock.mock.calls.some(([url, init]) => url === '/api/orders' && init?.method === 'POST')).toBe(false)
  })

  it('still lets you book a different flight', async () => {
    setActiveOrderId('abc')
    const fetchMock = mockApi('SEATS_HELD')
    renderPage()

    fireEvent.click(await screen.findByRole('button', { name: 'Select seats' })) // FB202
    expect(await screen.findByText(/order page/)).toBeInTheDocument()
    expect(fetchMock.mock.calls.some(([url, init]) => url === '/api/orders' && init?.method === 'POST')).toBe(true)
    expect(getActiveOrderId()).toBe('new-order')
  })

  it('forgets a finished booking', async () => {
    setActiveOrderId('abc')
    mockApi('CONFIRMED')
    renderPage()

    expect(await screen.findAllByRole('button', { name: 'Select seats' })).toHaveLength(2)
    expect(screen.queryByText('You have a booking in progress')).not.toBeInTheDocument()
    expect(getActiveOrderId()).toBeNull()
  })

  it('forgets an order the server does not know', async () => {
    setActiveOrderId('abc')
    mockApi(null)
    renderPage()

    expect(await screen.findAllByRole('button', { name: 'Select seats' })).toHaveLength(2)
    await vi.waitFor(() => expect(getActiveOrderId()).toBeNull())
  })

  it('shows the hold time from the server settings', async () => {
    mockApi(null, 120)
    renderPage()
    expect(await screen.findByText(/Seats are held for you for 2 minutes\./)).toBeInTheDocument()
  })
})
