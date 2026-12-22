// Calendar dates are labels, not instants. UTC is only used to count days.
const day = 86_400_000;
const months = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

export function ordinal(date: string) {
  return Date.parse(date + 'T00:00:00Z') / day;
}

export function iso(n: number) {
  return new Date(n * day).toISOString().slice(0, 10);
}

export function validDate(date: string) {
  if (!/^\d{4}-\d\d-\d\d$/.test(date) || date.startsWith('0000')) return false;
  const value = ordinal(date);
  return Number.isFinite(value) && iso(value) === date;
}

export function dayLabel(date: string, year = true) {
  const [y, m, d] = date.split('-');
  return +d + ' ' + months[+m - 1] + (year ? ' ' + y : '');
}

export function rangeLabel(start: string, end: string) {
  if (start === end) return dayLabel(start);
  return dayLabel(start, start.slice(0, 4) !== end.slice(0, 4)) + ' – ' + dayLabel(end);
}

export function localDay(now: Date) {
  return [
    String(now.getFullYear()).padStart(4, '0'),
    String(now.getMonth() + 1).padStart(2, '0'),
    String(now.getDate()).padStart(2, '0')
  ].join('-');
}
