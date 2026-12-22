import { describe, expect, it } from 'vitest';
import { duration, minutesOf, timeFields, worklogInput } from './time';
import { commentPath, pageParams } from './discussion';

describe('time tracking', () => {
  it('consumes a full duration, in hours by default, without rounding', () => {
    expect(minutesOf('1w 2d 3H15m', 'log')).toBe(3555);
    expect(minutesOf('1.25', 'log')).toBe(75);
    expect(minutesOf('0.125d', 'log')).toBe(60);
    expect(minutesOf('90m', 'log')).toBe(90);
    for (const invalid of [
      '1h later',
      '1h 4',
      '1h 2h',
      '20m 1h',
      '1e2',
      '+1',
      '-3',
      '1.01h',
      '0.3m',
      'Infinity',
      '1'.repeat(60) + 'h',
      '1h.2m'
    ]) {
      expect(minutesOf(invalid, 'log')).toBeUndefined();
    }
  });
  it('separates blank, zero, limits and totals', () => {
    expect(minutesOf('', 'log')).toBeUndefined();
    expect(minutesOf('0m', 'log')).toBeUndefined();
    expect(minutesOf(' ', 'estimate')).toBeNull();
    expect(minutesOf('0', 'estimate')).toBe(0);
    expect(minutesOf('525601m', 'log')).toBeUndefined();
    expect(minutesOf('5256001m', 'estimate')).toBeUndefined();
    expect(minutesOf(duration(525600), 'log')).toBe(525600);
    for (const n of [0, 1, 60, 61, 1440, 5256000])
      expect(minutesOf(duration(n), 'estimate')).toBe(n);
    expect(duration(9000001)).toBe('150000h 1m');
  });
  it('keeps local calendar labels and counts note code points', () => {
    const fields = {
      ...timeFields(undefined, new Date(2028, 1, 29, 23, 59)),
      duration: '1h',
      note: '💡'.repeat(2000)
    };
    expect(worklogInput(fields)).toMatchObject({ minutes: 60, workedOn: '2028-02-29' });
    expect(worklogInput({ ...fields, note: fields.note + 'x' })).toBeUndefined();
    expect(worklogInput({ ...fields, workedOn: '2027-02-29' })).toBeUndefined();
  });
});

it('links replies to their parent and uses a ranked page only while targeting a comment', () => {
  expect(commentPath('/issue/WR-3', { id: 'a' })).toBe('/issue/WR-3?comment=a&root=a');
  expect(commentPath('/docs/d', { id: 'b', parentId: 'a' })).toBe('/docs/d?comment=b&root=a');
  expect(Object.fromEntries(pageParams(5, 'b'))).toEqual({ limit: '10', around: 'b' });
  expect(Object.fromEntries(pageParams(5))).toEqual({ limit: '10', page: '5' });
});
