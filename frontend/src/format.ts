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

/** 900 → "15 minutes", 60 → "1 minute", 20 → "20 seconds". */
export function formatDuration(totalSeconds: number): string {
  const plural = (n: number, unit: string) => `${n} ${unit}${n === 1 ? '' : 's'}`
  return totalSeconds >= 60 && totalSeconds % 60 === 0
    ? plural(totalSeconds / 60, 'minute')
    : plural(totalSeconds, 'second')
}

/** Turns any thrown value into a message for the user. */
export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Something went wrong. Please try again.'
}
