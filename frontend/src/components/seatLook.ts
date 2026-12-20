import type { SeatView } from '../api/types'

/** How one seat is shown on the map. */
export type SeatLook = 'available' | 'selected' | 'mine' | 'taken' | 'booked'

export const SEAT_LABELS: Record<SeatLook, string> = {
  available: 'available',
  selected: 'selected (not held yet)',
  mine: 'held for you',
  taken: 'held by another traveller',
  booked: 'booked',
}

/**
 * Decides how a seat looks:
 * - in the user's draft selection → "selected" (or "mine" if already held for them)
 * - held/booked for this order → "mine"
 * - held by someone else → "taken"; booked by someone else → "booked"
 */
export function seatLook(seat: SeatView, mySeats: readonly string[], draft: readonly string[]): SeatLook {
  const isMine = mySeats.includes(seat.seatId)
  const inDraft = draft.includes(seat.seatId)
  if (inDraft) return isMine ? 'mine' : 'selected'
  if (isMine) return seat.status === 'booked' ? 'mine' : 'available' // mine, but removed from the draft
  if (seat.status === 'held') return 'taken'
  if (seat.status === 'booked') return 'booked'
  return 'available'
}
