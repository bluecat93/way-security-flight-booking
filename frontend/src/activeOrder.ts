// Remembers the booking this browser is working on, so leaving the order page
// (Back button, clicking the logo) and coming back resumes it instead of
// starting a second order. Only the order ID is stored; the order itself
// always comes from the server.
const KEY = 'flightBooking.activeOrderId'

export function getActiveOrderId(): string | null {
  try {
    return localStorage.getItem(KEY)
  } catch {
    return null // storage blocked (e.g. strict privacy mode): just don't remember
  }
}

export function setActiveOrderId(orderId: string) {
  try {
    localStorage.setItem(KEY, orderId)
  } catch {
    /* ignore */
  }
}

export function clearActiveOrderId(orderId?: string) {
  try {
    if (!orderId || localStorage.getItem(KEY) === orderId) localStorage.removeItem(KEY)
  } catch {
    /* ignore */
  }
}
