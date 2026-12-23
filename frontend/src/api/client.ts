// Small wrapper around fetch for our REST API (PROJECT_PLAN.md, Section 4.4).
// Every function returns typed data or throws an ApiError.
import {
  SERVER_TIME_HEADER,
  type ApiErrorBody,
  type ApiErrorCode,
  type Flight,
  type FlightSeatsView,
  type OrderView,
} from './types'

const BASE = '/api' // Vite forwards /api to the Go server (see vite.config.ts)

/** An error from the API, or a network failure (code 'NETWORK'). */
export class ApiError extends Error {
  readonly status: number
  readonly code: ApiErrorCode | 'NETWORK'
  readonly details?: ApiErrorBody['error']['details']

  constructor(status: number, code: ApiErrorCode | 'NETWORK', message: string, details?: ApiErrorBody['error']['details']) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
  }
}

// ---- Server clock --------------------------------------------------------
// The countdown must match the server's clock, not the user's (which may be
// a few seconds or minutes off). Every response carries X-Server-Time; we
// remember the difference and use it when computing "time left".
let serverOffsetMs = 0

/** Current time according to the server (ms since epoch). */
export function serverNow(): number {
  return Date.now() + serverOffsetMs
}

function rememberServerTime(res: Response) {
  const header = res.headers.get(SERVER_TIME_HEADER)
  const serverMs = header ? Date.parse(header) : NaN
  if (!Number.isNaN(serverMs)) serverOffsetMs = serverMs - Date.now()
}

/** For tests. */
export function resetServerClock() {
  serverOffsetMs = 0
}

// ---- Requests ------------------------------------------------------------

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch(BASE + path, {
      method,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch {
    throw new ApiError(0, 'NETWORK', 'Cannot reach the server. Check that it is running and try again.')
  }
  rememberServerTime(res)

  const data: unknown = await res.json().catch(() => null)
  if (!res.ok) {
    const err = (data as ApiErrorBody | null)?.error
    throw new ApiError(
      res.status,
      err?.code ?? 'INTERNAL',
      err?.message ?? `Request failed (${res.status})`,
      err?.details,
    )
  }
  return data as T
}

export const api = {
  /**
   * Server status and the settings the UI shows. Fails (503) when Temporal is down.
   * testPaymentCodes: whether the test codes 11111 / 00000 / 99999 are on.
   * holdDurationSeconds: how long seats are held after each change.
   */
  health: () =>
    request<{ status: string; temporal: string; holdDurationSeconds: number; testPaymentCodes: boolean }>('GET', '/health'),
  listFlights: () => request<Flight[]>('GET', '/flights'),
  getFlightSeats: (flightId: string) => request<FlightSeatsView>('GET', `/flights/${encodeURIComponent(flightId)}/seats`),
  createOrder: (flightId: string) => request<OrderView>('POST', '/orders', { flightId }),
  getOrder: (orderId: string) => request<OrderView>('GET', `/orders/${encodeURIComponent(orderId)}`),
  setSeats: (orderId: string, seats: string[]) =>
    request<OrderView>('PUT', `/orders/${encodeURIComponent(orderId)}/seats`, { seats }),
  submitPayment: (orderId: string, code: string) =>
    request<OrderView>('POST', `/orders/${encodeURIComponent(orderId)}/payment`, { code }),
  /** Debug tool: free every seat on every flight and cancel open bookings. */
  resetAllFlights: () => request<{ flightsReset: string[] }>('POST', '/debug/reset'),
}
