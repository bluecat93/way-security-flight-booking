import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api, resetServerClock, serverNow } from '../api/client'

function mockFetch(status: number, body: unknown, headers: Record<string, string> = {}) {
  const fetchMock = vi.fn().mockResolvedValue(
    new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json', ...headers } }),
  )
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

afterEach(() => {
  vi.unstubAllGlobals()
  resetServerClock()
})

describe('api client', () => {
  it('sends JSON and returns the parsed body', async () => {
    const fetchMock = mockFetch(200, { orderId: 'abc', status: 'SEATS_HELD' })
    const order = await api.setSeats('abc', ['1A', '1B'])

    expect(order.status).toBe('SEATS_HELD')
    expect(fetchMock).toHaveBeenCalledWith('/api/orders/abc/seats', expect.objectContaining({
      method: 'PUT',
      body: JSON.stringify({ seats: ['1A', '1B'] }),
    }))
  })

  it('turns an error body into a typed ApiError', async () => {
    mockFetch(409, { error: { code: 'SEAT_UNAVAILABLE', message: 'Seats 1A are no longer available', details: { seats: ['1A'] } } })

    const err = await api.setSeats('abc', ['1A']).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 409, code: 'SEAT_UNAVAILABLE', details: { seats: ['1A'] } })
    expect((err as ApiError).message).toBe('Seats 1A are no longer available')
  })

  it('reports network failures clearly', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))
    await expect(api.listFlights()).rejects.toMatchObject({ code: 'NETWORK', status: 0 })
  })

  it('handles a non-JSON error response', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('Bad Gateway', { status: 502 })))
    await expect(api.listFlights()).rejects.toMatchObject({ code: 'INTERNAL', status: 502 })
  })

  it('follows the server clock from X-Server-Time', async () => {
    const serverTime = new Date(Date.now() + 5 * 60_000) // server is 5 minutes ahead
    mockFetch(200, [], { 'X-Server-Time': serverTime.toISOString() })
    await api.listFlights()
    expect(Math.abs(serverNow() - serverTime.getTime())).toBeLessThan(1000)
  })
})
