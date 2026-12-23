import { describe, expect, it } from 'vitest'
import { formatDuration } from '../format'

describe('formatDuration', () => {
  it('uses minutes for whole minutes and seconds otherwise', () => {
    expect(formatDuration(900)).toBe('15 minutes')
    expect(formatDuration(60)).toBe('1 minute')
    expect(formatDuration(20)).toBe('20 seconds')
    expect(formatDuration(90)).toBe('90 seconds')
  })
})
