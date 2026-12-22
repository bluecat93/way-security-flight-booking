import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { DebugReset } from '../components/DebugReset'

function mockReset(status = 200) {
  const fetchMock = vi.fn(async () =>
    status === 200
      ? new Response(JSON.stringify({ flightsReset: ['FB101'] }), { status })
      : new Response(JSON.stringify({ error: { code: 'INTERNAL', message: 'Something went wrong on our side.' } }), { status }),
  )
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const resetCalls = (fetchMock: ReturnType<typeof mockReset>) =>
  fetchMock.mock.calls.filter((call) => (call as unknown[])[0] === '/api/debug/reset').length

afterEach(() => vi.unstubAllGlobals())

describe('DebugReset', () => {
  it('shows a warning popup first and does nothing on Cancel', () => {
    const fetchMock = mockReset()
    render(<DebugReset onDone={() => {}} />)

    fireEvent.click(screen.getByRole('button', { name: 'Reset all bookings' }))
    const dialog = screen.getByRole('alertdialog', { name: /Reset all bookings\?/ })
    expect(dialog).toHaveTextContent('This is a debugging tool')
    expect(dialog).toHaveTextContent("This can't be undone.")

    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    expect(resetCalls(fetchMock)).toBe(0)
  })

  it('resets after confirming', async () => {
    const fetchMock = mockReset()
    const onDone = vi.fn()
    render(<DebugReset onDone={onDone} />)

    fireEvent.click(screen.getByRole('button', { name: 'Reset all bookings' }))
    fireEvent.click(screen.getByRole('button', { name: 'Reset everything' }))

    expect(await screen.findByText('All flights were reset.')).toBeInTheDocument()
    expect(resetCalls(fetchMock)).toBe(1)
    expect(onDone).toHaveBeenCalledOnce()
    expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  })

  it('keeps the popup open and shows the error if the reset fails', async () => {
    mockReset(500)
    const onDone = vi.fn()
    render(<DebugReset onDone={onDone} />)

    fireEvent.click(screen.getByRole('button', { name: 'Reset all bookings' }))
    fireEvent.click(screen.getByRole('button', { name: 'Reset everything' }))

    expect(await screen.findByText('Something went wrong on our side.')).toBeInTheDocument()
    expect(screen.getByRole('alertdialog')).toBeInTheDocument()
    expect(onDone).not.toHaveBeenCalled()
  })
})
