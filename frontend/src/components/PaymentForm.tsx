import { useState, type FormEvent } from 'react'
import type { PaymentView } from '../api/types'

const CODE_PATTERN = /^\d{5}$/

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

interface PaymentFormProps {
  /** Whether payment is possible now (seats held, no change in progress). */
  canPay: boolean
  /** True while the server is processing the payment. */
  pending: boolean
  payment: PaymentView
  onSubmit: (code: string) => void
  submitting?: boolean
}

/** 5-digit payment code entry, plus live progress of the attempts. */
export function PaymentForm({ canPay, pending, payment, onSubmit, submitting = false }: PaymentFormProps) {
  const [code, setCode] = useState('')
  const valid = CODE_PATTERN.test(code)
  const showFormatError = code.length > 0 && !valid

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (valid && canPay && !submitting) onSubmit(code)
  }

  if (pending) {
    return (
      <section className="card payment" aria-label="Payment" aria-live="polite">
        <h3>Processing payment…</h3>
        <p>
          Attempt <strong>{Math.max(payment.attempts, 1)}</strong> of {payment.maxAttempts}
        </p>
        <div className="progress" aria-hidden="true">
          <div className="progress-bar" />
        </div>
        {payment.lastError && (
          <p className="error-text">
            {capitalize(payment.lastError)}.{payment.attempts < payment.maxAttempts && ' Trying again…'}
          </p>
        )}
      </section>
    )
  }

  // The last round of 3 attempts failed: the seats are still held and the
  // timer carries on, so the user can simply try again.
  const lastRoundFailed = canPay && payment.attempts >= payment.maxAttempts && !!payment.lastError

  return (
    <form className="card payment" aria-label="Payment" onSubmit={submit} noValidate>
      <h3>Pay</h3>
      {lastRoundFailed && (
        <p className="alert" role="alert">
          Payment failed after {payment.maxAttempts} attempts ({payment.lastError}). Your seats are still held, so you
          can try again before the timer runs out.
        </p>
      )}
      <label htmlFor="payment-code">5-digit payment code</label>
      <div className="payment-row">
        <input
          id="payment-code"
          className="input mono"
          inputMode="numeric"
          autoComplete="off"
          maxLength={5}
          placeholder="12345"
          value={code}
          disabled={!canPay || submitting}
          aria-invalid={showFormatError}
          aria-describedby="payment-help"
          onChange={(e) => setCode(e.target.value.trim())}
        />
        <button type="submit" className="button button-primary" disabled={!canPay || !valid || submitting}>
          {submitting ? 'Starting…' : 'Pay now'}
        </button>
      </div>
      <p id="payment-help" className={showFormatError ? 'error-text' : 'muted small'}>
        {showFormatError
          ? 'The code must be exactly 5 digits.'
          : canPay
            ? 'Test codes: 11111 always succeeds · 00000 always declines · 99999 times out'
            : 'Hold your seats first, then you can pay.'}
      </p>
    </form>
  )
}
