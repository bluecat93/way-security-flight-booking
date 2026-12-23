import { useState, type FormEvent } from 'react'
import type { PaymentView } from '../api/types'

const CODE_PATTERN = /^\d{5}$/

const capitalize = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

/** The debug payment codes (only work when the server has PAYMENT_TEST_CODES on). */
const TEST_CODES = [
  { code: '11111', result: 'Always succeeds' },
  { code: '00000', result: 'Always declined → order fails' },
  { code: '99999', result: 'Times out (10 s per attempt)' },
] as const

interface PaymentFormProps {
  /** Whether payment is possible now (seats held, no change in progress). */
  canPay: boolean
  /** True while the server is processing the payment. */
  pending: boolean
  payment: PaymentView
  onSubmit: (code: string) => void
  submitting?: boolean
  /** Whether the server accepts the test codes 11111 / 00000 / 99999 (PAYMENT_TEST_CODES). */
  testCodes?: boolean
}

/** 5-digit payment code entry, plus live progress of the attempts. */
export function PaymentForm({ canPay, pending, payment, onSubmit, submitting = false, testCodes = false }: PaymentFormProps) {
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

  return (
    <form className="card payment" aria-label="Payment" onSubmit={submit} noValidate>
      <h3>Pay</h3>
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
          : !canPay
            ? 'Hold your seats first, then you can pay.'
            : `Any 5 digits. Up to ${payment.maxAttempts} attempts.`}
      </p>
      {testCodes && (
        <div className="test-codes" aria-label="Test payment codes">
          <p className="test-codes-title">
            Test codes <span className="muted">(debugging, click to fill in)</span>
          </p>
          <ul>
            {TEST_CODES.map((t) => (
              <li key={t.code}>
                <button
                  type="button"
                  className="test-code mono"
                  disabled={!canPay || submitting}
                  onClick={() => setCode(t.code)}
                >
                  {t.code}
                </button>
                <span>{t.result}</span>
              </li>
            ))}
          </ul>
          <p className="muted small">Any other code: normal 15% decline chance.</p>
        </div>
      )}
    </form>
  )
}
