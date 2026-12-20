/** "2027-02-15T08:30:00Z" → "Mon, 15 Feb 2027, 10:30" (in the user's time zone). */
export function formatDeparture(iso: string): string {
  return new Date(iso).toLocaleString(undefined, {
    weekday: 'short',
    day: 'numeric',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  })
}

/** Turns any thrown value into a message for the user. */
export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Something went wrong. Please try again.'
}
