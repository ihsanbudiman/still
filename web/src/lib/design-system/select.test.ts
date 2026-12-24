import { describe, expect, it } from 'vitest';
import { matchOptions, typeaheadIndex, visibleOptions, type SelectOption } from './select';

const list = (...labels: string[]): SelectOption[] =>
  labels.map((label) => ({ value: label.toLowerCase(), label }));

describe('matchOptions', () => {
  it('ignores case and surrounding space', () => {
    expect(matchOptions(list('In review', 'Done'), ' REV ').map((x) => x.label)).toEqual([
      'In review'
    ]);
  });
  it('uses the search text when it differs from the label', () => {
    const options = [{ value: '1', label: 'Sprint 4', searchText: 'Sprint 4 checkout' }];
    expect(matchOptions(options, 'checkout')).toHaveLength(1);
  });
});

describe('visibleOptions', () => {
  const options = list('A', 'B', 'C', 'D');
  it('limits a long list', () => {
    expect(visibleOptions(options, 'a', 2).map((x) => x.value)).toEqual(['a', 'b']);
  });
  it('keeps the selected option in view', () => {
    expect(visibleOptions(options, 'd', 2).map((x) => x.value)).toEqual(['d', 'a', 'b']);
  });
  it('does not repeat an option when nothing is selected', () => {
    expect(visibleOptions(options, '', 9)).toEqual(options);
  });
});

describe('typeaheadIndex', () => {
  const options = list('Done', 'Doing', 'Review', 'Ready');
  it('moves through options that share a letter', () => {
    expect(typeaheadIndex(options, 'd', 0)).toBe(1);
    expect(typeaheadIndex(options, 'dd', 1)).toBe(0);
  });
  it('narrows as more letters are typed', () => {
    expect(typeaheadIndex(options, 'r', -1)).toBe(2);
    expect(typeaheadIndex(options, 'rea', 2)).toBe(3);
  });
  it('skips disabled options and reports no match', () => {
    expect(typeaheadIndex([{ value: 'x', label: 'X', disabled: true }], 'x', -1)).toBe(-1);
    expect(typeaheadIndex(options, 'z', -1)).toBe(-1);
    expect(typeaheadIndex([], 'z', -1)).toBe(-1);
  });
});
