import { createSubscriber } from 'svelte/reactivity';

const elapsed = new Intl.RelativeTimeFormat('en');
const calendar = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' });

// Keep relative labels current with one timer for all visible timestamps.
const subscribe = createSubscriber((update) => {
  const timer = setInterval(update, 60_000);
  return () => clearInterval(timer);
});

export function relativeTime(date: string) {
  const timestamp = Date.parse(date);
  if (!Number.isFinite(timestamp)) return date;
  const minutes = Math.floor((Date.now() - timestamp) / 60_000);
  if (minutes >= 7 * 1440 || minutes < -1) return calendar.format(timestamp);
  subscribe();
  if (minutes < 1) return 'just now';
  if (minutes < 60) return elapsed.format(-minutes, 'minute');
  if (minutes < 1440) return elapsed.format(-Math.floor(minutes / 60), 'hour');
  if (minutes < 2880) return 'yesterday';
  return elapsed.format(-Math.floor(minutes / 1440), 'day');
}
