import { useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import { errorMessage } from '../format'

/**
 * Debug tool: a button that resets every flight (all seats available, open
 * bookings cancelled), behind a warning popup. Meant for testing and demos.
 */
export function DebugReset({ onDone }: { onDone: () => void }) {
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const cancelRef = useRef<HTMLButtonElement>(null)

  // Focus "Cancel" when the popup opens, and close it with Escape.
  useEffect(() => {
    if (!open) return
    cancelRef.current?.focus()
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) setOpen(false)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [open, busy])

  const reset = async () => {
    setBusy(true)
    setError(null)
    try {
      await api.resetAllFlights()
      setOpen(false)
      setDone(true)
      onDone()
    } catch (err) {
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="debug-tools" aria-label="Debug tools">
      <span className="muted small">Debug tools</span>
      <button
        type="button"
        className="button button-danger-outline"
        onClick={() => {
          setDone(false)
          setError(null)
          setOpen(true)
        }}
      >
        Reset all bookings
      </button>
      {done && (
        <span className="muted small" role="status">
          All flights were reset.
        </span>
      )}

      {open && (
        <div className="modal-backdrop">
          <div className="modal" role="alertdialog" aria-modal="true" aria-labelledby="reset-title" aria-describedby="reset-text">
            <h2 id="reset-title">⚠️ Reset all bookings?</h2>
            <div id="reset-text">
              <p>
                <strong>This is a debugging tool</strong> for testing and demos. It is not part of the normal booking
                flow.
              </p>
              <ul>
                <li>Every seat on every flight becomes available again, including paid bookings.</li>
                <li>Any booking in progress, in any browser, is cancelled.</li>
                <li>This can't be undone.</li>
              </ul>
            </div>
            {error && (
              <p className="alert" role="alert">
                {error}
              </p>
            )}
            <div className="modal-actions">
              <button ref={cancelRef} type="button" className="button" disabled={busy} onClick={() => setOpen(false)}>
                Cancel
              </button>
              <button type="button" className="button button-danger" disabled={busy} onClick={reset}>
                {busy ? 'Resetting…' : 'Reset everything'}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
