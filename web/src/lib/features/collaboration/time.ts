import type { Worklog } from '$lib/api/client';
import { localDay, validDate } from '../timeline/calendar';

const factors = [2400, 480, 60, 1];
const units = 'wdhm';

export function duration(minutes: number | null) {
  if (minutes === null) return '';
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return [hours && hours + 'h', (!hours || rest) && rest + 'm'].filter(Boolean).join(' ');
}

// As in the prototype, bare numbers mean hours, one day is eight hours and
// a week is five workdays. Consume the entire input. Never round partial minutes.
export function minutesOf(input: string, mode: 'log' | 'estimate'): number | null | undefined {
  let value = input.trim().toLowerCase();
  if (!value) return mode === 'estimate' ? null : undefined;
  if (value.length > 64) return;
  if (/^\d+(?:\.\d+)?$/.test(value)) value += 'h';
  const max = mode === 'log' ? 525600 : 5256000;
  let minutes = 0;
  let previous = -1;
  while (value) {
    const part = /^(\d+)(?:\.(\d+))?\s*([wdhm])/.exec(value);
    if (!part) return;
    const [, whole, fraction = '', unit] = part;
    const index = units.indexOf(unit);
    if (index <= previous) return;
    previous = index;
    const digits = fraction.replace(/0+$/, '');
    // The factors have at most five powers of two or five.
    if (digits.length > 5) return;
    const amount = Number(whole + digits) * factors[index];
    if (!Number.isSafeInteger(amount)) return;
    minutes += amount / 10 ** digits.length;
    if (!Number.isInteger(minutes) || minutes > max) return;
    value = value.slice(part[0].length).trimStart();
  }
  if (!minutes && mode === 'log') return;
  return minutes;
}

export function timeFields(entry?: Worklog, now = new Date()) {
  return {
    duration: entry ? duration(entry.minutes) : '',
    workedOn: entry?.workedOn ?? localDay(now),
    note: entry?.note ?? ''
  };
}
export function worklogInput(fields: ReturnType<typeof timeFields>) {
  const { workedOn, note } = fields;
  const minutes = minutesOf(fields.duration, 'log');
  if (!minutes || !validDate(workedOn) || note.includes('\0') || Array.from(note).length > 2000)
    return;
  return { minutes, workedOn, note };
}
