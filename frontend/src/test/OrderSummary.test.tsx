import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { OrderStatus, OrderView } from '../api/types'
import { OrderSummary } from '../components/OrderSummary'

const order = (status: OrderStatus): OrderView => ({
  orderId: 'abc', flightId: 'FB101', status, seats: ['10E'], holdExpiresAt: null,
  payment: { attempts: 0, maxAttempts: 3 }, createdAt: '', updatedAt: '',
})

describe('OrderSummary', () => {
  it.each(['EXPIRED', 'FAILED', 'CANCELLED'] as const)('%s shows the seats as released, not held', (status) => {
    render(<OrderSummary order={order(status)} flight={undefined} />)
    expect(screen.getByText('Seats (released)')).toBeInTheDocument()
    expect(screen.getByText('10E')).toHaveClass('seats-released')
  })

  it.each(['SEATS_HELD', 'CONFIRMED'] as const)('%s shows the seats normally', (status) => {
    render(<OrderSummary order={order(status)} flight={undefined} />)
    expect(screen.getByText('Seats')).toBeInTheDocument()
    expect(screen.queryByText('Seats (released)')).not.toBeInTheDocument()
    expect(screen.getByText('10E')).not.toHaveClass('seats-released')
  })
})
