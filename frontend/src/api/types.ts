// Types for the REST API. They mirror the Go types in
// backend/internal/shared/types.go and the API table in PROJECT_PLAN.md,
// Section 4.4. If one side changes, the other must change too.
//
// All times are ISO 8601 / RFC 3339 strings in UTC, e.g. "2027-02-15T08:30:00Z".

export type SeatStatus = 'available' | 'held' | 'booked'

export type OrderStatus =
  | 'CREATED' // no seats yet, timer running
  | 'SEATS_HELD' // seats held, timer running
  | 'PAYMENT_PENDING' // paying, timer stopped (payment ends the order either way)
  | 'CONFIRMED' // terminal
  | 'EXPIRED' // terminal, seats released
  | 'FAILED' // terminal, payment failed 3 times, seats released
  | 'CANCELLED' // terminal, cleared by the debug reset tool

export const TERMINAL_STATUSES: readonly OrderStatus[] = ['CONFIRMED', 'EXPIRED', 'FAILED', 'CANCELLED']

export function isTerminal(status: OrderStatus): boolean {
  return TERMINAL_STATUSES.includes(status)
}

/** GET /api/flights → Flight[] */
export interface Flight {
  id: string // e.g. "FB101"
  from: string // e.g. "TLV"
  to: string // e.g. "LHR"
  departureTime: string
  aircraft: string
  rows: number // e.g. 10
  seatLetters: string[] // e.g. ["A","B","C","D","E","F"]
  aisleAfter: string[] // e.g. ["C"]: aisle between C and D
}

/** One seat. Seat IDs are "<row><letter>", e.g. "1A", "10F". */
export interface SeatView {
  seatId: string
  row: number
  letter: string
  status: SeatStatus
}

/** GET /api/flights/{flightId}/seats */
export interface FlightSeatsView {
  flightId: string
  seats: SeatView[] // sorted by row, then letter
}

export interface PaymentView {
  attempts: number // attempts started so far (0..3)
  maxAttempts: number // always 3
  lastError?: string
}

/** Returned by every /api/orders endpoint. */
export interface OrderView {
  orderId: string
  flightId: string
  status: OrderStatus
  seats: string[]
  holdExpiresAt: string | null // null while paying or when finished
  payment: PaymentView
  failureReason?: string
  confirmationCode?: string
  createdAt: string
  updatedAt: string
}

/** POST /api/orders body */
export interface CreateOrderRequest {
  flightId: string
}

/** PUT /api/orders/{orderId}/seats body */
export interface SetSeatsRequest {
  seats: string[]
}

/** POST /api/orders/{orderId}/payment body */
export interface SubmitPaymentRequest {
  code: string // exactly 5 digits
}

export type ApiErrorCode =
  | 'VALIDATION_ERROR'
  | 'FLIGHT_NOT_FOUND'
  | 'ORDER_NOT_FOUND'
  | 'INVALID_SEAT'
  | 'SEAT_UNAVAILABLE'
  | 'INVALID_STATE'
  | 'BUSY'
  | 'INVALID_PAYMENT_CODE'
  | 'INTERNAL'

/** Body of every error response. */
export interface ApiErrorBody {
  error: {
    code: ApiErrorCode
    message: string
    details?: {
      seats?: string[] // for SEAT_UNAVAILABLE
      [key: string]: unknown
    }
  }
}

/** Every response carries this header with the server's current time (RFC 3339). */
export const SERVER_TIME_HEADER = 'X-Server-Time'
