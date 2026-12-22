import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import type { OrderStatus, OrderView } from '../api/types'
import { StatusBanner } from '../components/StatusBanner'

const order = (status: OrderStatus, extra: Partial<OrderView> = {}): OrderView => ({
  orderId: 'abc',
  flightId: 'FB101',
  status,
  seats: ['1A', '1B'],
  holdExpiresAt: null,
  payment: { attempts: 0, maxAttempts: 3 },
  createdAt: '',
  updatedAt: '',
  ...extra,
})

function renderBanner(o: OrderView) {
  render(
    <MemoryRouter>
      <StatusBanner order={o} />
    </MemoryRouter>,
  )
}

describe('StatusBanner', () => {
  it('CONFIRMED shows the seats and the booking reference', () => {
    renderBanner(order('CONFIRMED', { confirmationCode: 'FB-ABC123' }))
    expect(screen.getByRole('status')).toHaveTextContent("You're booked!")
    expect(screen.getByText('1A, 1B')).toBeInTheDocument()
    expect(screen.getByText('FB-ABC123')).toBeInTheDocument()
  })

  it.each([
    ['EXPIRED', 'Your seat hold expired', 'Your seat hold expired after 15 minutes without payment.'],
    [
      'FAILED',
      'Payment failed',
      'Payment failed after 3 attempts (attempt 3: payment declined). Your seats have been released.',
    ],
    ['CANCELLED', 'This booking was cleared', 'This booking was cleared by a debug reset of all flights.'],
  ] as const)('%s shows the server reason and a way to start again', (status, title, reason) => {
    renderBanner(order(status, { failureReason: reason }))
    const banner = screen.getByRole('alert')
    expect(banner).toHaveTextContent(title)
    expect(banner).toHaveTextContent(reason)
    expect(screen.getByRole('link', { name: 'Start a new booking' })).toHaveAttribute('href', '/')
  })

  it('shows nothing while the order is still open', () => {
    renderBanner(order('SEATS_HELD'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })
})
