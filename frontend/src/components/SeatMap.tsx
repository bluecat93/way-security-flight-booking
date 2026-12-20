import type { ReactNode } from 'react'
import type { Flight, SeatView } from '../api/types'
import { SEAT_LABELS as LABELS, seatLook } from './seatLook'

interface SeatMapProps {
  flight: Flight
  seats: SeatView[]
  /** Seats the server says belong to this order. */
  mySeats: readonly string[]
  /** The user's current (possibly unsaved) selection. */
  draft: readonly string[]
  onToggle: (seatId: string) => void
  /** True while paying or once the order is finished. */
  disabled?: boolean
}

/** A plain airplane seat grid: rows top to bottom, an aisle gap between letter groups. */
export function SeatMap({ flight, seats, mySeats, draft, onToggle, disabled = false }: SeatMapProps) {
  const byId = new Map(seats.map((s) => [s.seatId, s]))
  const rows = Array.from({ length: flight.rows }, (_, i) => i + 1)

  return (
    <div className="seatmap">
      <div className="seatmap-plane" role="grid" aria-label={`Seat map for flight ${flight.id}`}>
        <div className="seatmap-row seatmap-header" role="row">
          <span className="seatmap-rownum" />
          {flight.seatLetters.map((letter) => (
            <SeatCell key={letter} aisle={flight.aisleAfter.includes(letter)}>
              <span className="seatmap-letter">{letter}</span>
            </SeatCell>
          ))}
        </div>

        {rows.map((row) => (
          <div className="seatmap-row" role="row" key={row}>
            <span className="seatmap-rownum">{row}</span>
            {flight.seatLetters.map((letter) => {
              const id = `${row}${letter}`
              const seat = byId.get(id) ?? { seatId: id, row, letter, status: 'available' as const }
              const look = seatLook(seat, mySeats, draft)
              const mineHeld = mySeats.includes(id) && seat.status !== 'booked'
              // You can click free seats and seats held for you; never others' seats.
              const clickable = !disabled && (seat.status === 'available' || mineHeld)
              return (
                <SeatCell key={id} aisle={flight.aisleAfter.includes(letter)}>
                  <button
                    type="button"
                    className={`seat seat-${look}`}
                    disabled={!clickable}
                    aria-pressed={draft.includes(id)}
                    aria-label={`Seat ${id}, ${LABELS[look]}`}
                    title={`${id} · ${LABELS[look]}`}
                    onClick={() => onToggle(id)}
                  >
                    {id}
                  </button>
                </SeatCell>
              )
            })}
          </div>
        ))}
      </div>

      <ul className="seatmap-legend" aria-label="Legend">
        {(['available', 'selected', 'mine', 'taken', 'booked'] as const).map((look) => (
          <li key={look}>
            <span className={`seat seat-${look} seat-swatch`} aria-hidden="true" /> {LABELS[look]}
          </li>
        ))}
      </ul>
    </div>
  )
}

function SeatCell({ aisle, children }: { aisle: boolean; children: ReactNode }) {
  return <span className={aisle ? 'seatmap-cell seatmap-aisle-after' : 'seatmap-cell'}>{children}</span>
}
