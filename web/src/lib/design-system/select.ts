export type SelectOption<T = unknown> = {
  value: string;
  label: string;
  disabled?: boolean;
  /** Text to match instead of the label. */
  searchText?: string;
  data?: T;
};
export type SelectVariant = 'field' | 'compact' | 'ghost' | 'cell' | 'chip';

/** Lists longer than this can be searched when `searchable` is `auto`. */
export const searchFrom = 10;
/** The number of options to render at once. */
export const optionLimit = 50;

const text = (option: SelectOption) => (option.searchText ?? option.label).toLowerCase();

export function matchOptions<T>(options: SelectOption<T>[], query: string) {
  const search = query.trim().toLowerCase();
  return search ? options.filter((option) => text(option).includes(search)) : options;
}

/** Limit a long list, but never hide which option is selected. */
export function visibleOptions<T>(matches: SelectOption<T>[], value: string, limit: number) {
  const shown = matches.slice(0, limit);
  const selected = matches.findIndex((option) => option.value === value);
  return selected < limit ? shown : [matches[selected], ...shown];
}

/** Find the next option that starts with the typed letters, as in a native select. */
export function typeaheadIndex(options: SelectOption[], typed: string, from: number) {
  const search = typed.toLowerCase();
  // Repeating one letter moves through the options that start with it.
  const repeated = search.length > 1 && [...search].every((letter) => letter === search[0]);
  const prefix = repeated ? search[0] : search;
  const start = prefix.length === 1 ? from + 1 : Math.max(0, from);
  for (let step = 0; step < options.length; step++) {
    const index = (start + step) % options.length;
    if (!options[index].disabled && options[index].label.toLowerCase().startsWith(prefix))
      return index;
  }
  return -1;
}
