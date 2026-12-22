import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { PaymentForm } from '../components/PaymentForm'

const payment = { attempts: 0, maxAttempts: 3 }

function typeCode(code: string) {
  fireEvent.change(screen.getByLabelText('5-digit payment code'), { target: { value: code } })
}

describe('PaymentForm', () => {
  it('only enables Pay for exactly 5 digits', () => {
    render(<PaymentForm canPay pending={false} payment={payment} onSubmit={() => {}} />)
    const pay = screen.getByRole('button', { name: 'Pay now' })

    for (const bad of ['1234', 'abcde', '12a45']) {
      typeCode(bad)
      expect(pay).toBeDisabled()
      expect(screen.getByText('The code must be exactly 5 digits.')).toBeInTheDocument()
    }
    typeCode('12345')
    expect(pay).toBeEnabled()
  })

  it('submits the code', () => {
    const onSubmit = vi.fn()
    render(<PaymentForm canPay pending={false} payment={payment} onSubmit={onSubmit} />)
    typeCode('54321')
    fireEvent.click(screen.getByRole('button', { name: 'Pay now' }))
    expect(onSubmit).toHaveBeenCalledWith('54321')
  })

  it('is disabled until seats are held', () => {
    render(<PaymentForm canPay={false} pending={false} payment={payment} onSubmit={() => {}} />)
    expect(screen.getByLabelText('5-digit payment code')).toBeDisabled()
    expect(screen.getByText('Hold your seats first, then you can pay.')).toBeInTheDocument()
  })

  it('after 3 failed attempts explains the failure and lets the user pay again', () => {
    const onSubmit = vi.fn()
    render(
      <PaymentForm
        canPay
        pending={false}
        payment={{ attempts: 3, maxAttempts: 3, lastError: 'attempt 3: payment declined' }}
        onSubmit={onSubmit}
      />,
    )
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Payment failed after 3 attempts (attempt 3: payment declined). Your seats are still held',
    )
    typeCode('11111')
    fireEvent.click(screen.getByRole('button', { name: 'Pay now' }))
    expect(onSubmit).toHaveBeenCalledWith('11111')
  })

  it('shows attempt progress and the last error while paying', () => {
    render(
      <PaymentForm
        canPay={false}
        pending
        payment={{ attempts: 2, maxAttempts: 3, lastError: 'attempt 1: payment declined' }}
        onSubmit={() => {}}
      />,
    )
    expect(screen.getByText('Processing payment…')).toBeInTheDocument()
    expect(screen.getByText(/of 3/)).toHaveTextContent('Attempt 2 of 3')
    expect(screen.getByText('Attempt 1: payment declined. Trying again…')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Pay now' })).not.toBeInTheDocument()
  })
})
