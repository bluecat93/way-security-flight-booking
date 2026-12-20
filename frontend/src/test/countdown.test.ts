import { describe, expect, it } from 'vitest'
import { formatRemaining, remainingMs } from '../hooks/useCountdown'

describe('formatRemaining', () => {
  it('formats minutes and seconds as mm:ss', () => {
    expect(formatRemaining(15 * 60_000)).toBe('15:00')
    expect(formatRemaining(125_000)).toBe('02:05')
    expect(formatRemaining(0)).toBe('00:00')
  })

  it('rounds up, so 00:00 only shows when time is really up', () => {
    expect(formatRemaining(1)).toBe('00:01')
    expect(formatRemaining(59_001)).toBe('01:00')
  })
})

describe('remainingMs', () => {
  const expiresAt = '2027-01-01T12:15:00Z'

  it('counts down to the expiry time', () => {
    expect(remainingMs(expiresAt, Date.parse('2027-01-01T12:00:00Z'))).toBe(15 * 60_000)
    expect(remainingMs(expiresAt, Date.parse('2027-01-01T12:14:30Z'))).toBe(30_000)
  })

  it('never goes below zero', () => {
    expect(remainingMs(expiresAt, Date.parse('2027-01-01T13:00:00Z'))).toBe(0)
  })
})
