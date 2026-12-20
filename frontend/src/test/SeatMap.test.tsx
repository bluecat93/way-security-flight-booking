import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { Flight, SeatView } from '../api/types'
import { SeatMap } from '../components/SeatMap'
import { seatLook } from '../components/seatLook'

const flight: Flight = {
  id: 'FB101', from: 'TLV', to: 'LHR', departureTime: '2027-02-15T08:30:00Z', aircraft: 'A320',
  rows: 10, seatLetters: ['A', 'B', 'C', 'D', 'E', 'F'], aisleAfter: ['C'],
}

function allSeats(overrides: Record<string, SeatView['status']> = {}): SeatView[] {
  const seats: SeatView[] = []
  for (let row = 1; row <= 10; row++) {
    for (const letter of flight.seatLetters) {
      const seatId = `${row}${letter}`
      seats.push({ seatId, row, letter, status: overrides[seatId] ?? 'available' })
    }
  }
  return seats
}

describe('SeatMap', () => {
  it('renders 10 rows × 6 seats with an aisle after C', () => {
    const { container } = render(
      <SeatMap flight={flight} seats={allSeats()} mySeats={[]} draft={[]} onToggle={() => {}} />,
    )
    expect(screen.getAllByRole('button')).toHaveLength(60)
    // one aisle gap per row (+ the header row)
    expect(container.querySelectorAll('.seatmap-aisle-after')).toHaveLength(11)
  })

  it('shows each status with a distinct class and readable label', () => {
    render(
      <SeatMap
        flight={flight}
        seats={allSeats({ '1A': 'held', '1B': 'booked', '2A': 'held' })}
        mySeats={['2A']}
        draft={['2A', '3C']}
        onToggle={() => {}}
      />,
    )
    expect(screen.getByRole('button', { name: 'Seat 1A, held by another traveller' })).toHaveClass('seat-taken')
    expect(screen.getByRole('button', { name: 'Seat 1B, booked' })).toHaveClass('seat-booked')
    expect(screen.getByRole('button', { name: 'Seat 2A, held for you' })).toHaveClass('seat-mine')
    expect(screen.getByRole('button', { name: 'Seat 3C, selected (not held yet)' })).toHaveClass('seat-selected')
    expect(screen.getByRole('button', { name: 'Seat 4D, available' })).toHaveClass('seat-available')
  })

  it('calls onToggle for free seats and my own seats, but not for others', () => {
    const onToggle = vi.fn()
    render(
      <SeatMap
        flight={flight}
        seats={allSeats({ '1A': 'held', '1B': 'booked', '2A': 'held' })}
        mySeats={['2A']}
        draft={['2A']}
        onToggle={onToggle}
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: /Seat 5E/ }))
    fireEvent.click(screen.getByRole('button', { name: /Seat 2A/ }))
    fireEvent.click(screen.getByRole('button', { name: /Seat 1A/ })) // someone else's hold
    fireEvent.click(screen.getByRole('button', { name: /Seat 1B/ })) // booked

    expect(onToggle.mock.calls).toEqual([['5E'], ['2A']])
    expect(screen.getByRole('button', { name: /Seat 1A/ })).toBeDisabled()
    expect(screen.getByRole('button', { name: /Seat 1B/ })).toBeDisabled()
  })

  it('disables every seat when disabled (paying or finished)', () => {
    render(<SeatMap flight={flight} seats={allSeats()} mySeats={[]} draft={[]} onToggle={() => {}} disabled />)
    for (const button of screen.getAllByRole('button')) expect(button).toBeDisabled()
  })
})

describe('seatLook', () => {
  const seat = (status: SeatView['status']): SeatView => ({ seatId: '1A', row: 1, letter: 'A', status })

  it('treats my confirmed (booked) seats as mine', () => {
    expect(seatLook(seat('booked'), ['1A'], ['1A'])).toBe('mine')
  })

  it('shows my held seat as available once I remove it from my draft', () => {
    expect(seatLook(seat('held'), ['1A'], [])).toBe('available')
  })
})
