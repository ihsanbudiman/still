import type { CsvColumn, CsvImportInput, CsvSelection } from '$lib/api/client';

export async function readCsv(file: Blob): Promise<CsvImportInput> {
  if (file.size > 5 * 1024 * 1024) throw new Error('Choose a CSV file of 5 MiB or less.');
  const bytes = await file.arrayBuffer();
  let csv: string;
  try {
    csv = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
  } catch {
    throw new Error('Save the CSV as UTF-8 and choose it again.');
  }
  if (!csv.trim()) throw new Error('This file is empty. Include a header and at least one issue.');
  if (csv.includes('\0')) throw new Error('Choose UTF-8 CSV without NUL characters.');
  // Leave quoting, field limits and line numbers to the same parser used at commit.
  return { csv, fields: [], statuses: [] };
}

export function mapField(
  file: CsvImportInput,
  columns: CsvColumn[],
  index: number,
  field: string
): CsvImportInput {
  // The first manual edit materializes every inferred field, including ignored columns.
  const fields = file.fields.length ? [...file.fields] : columns.map((c) => c.field);
  const previous = fields[index];
  fields[index] = field;
  return {
    ...file,
    fields,
    statuses: previous === 'status' || field === 'status' ? [] : file.statuses
  };
}

export function mapStatus(file: CsvImportInput, status: string, columnId: string): CsvImportInput {
  const statuses = file.statuses.filter((s) => s.status !== status);
  if (columnId) statuses.push({ status, columnId });
  return { ...file, statuses };
}

// Snapshot the user's selection on open, not when a download finishes. Omit
// unrelated fields entirely: each scope has a distinct wire representation.
export function exportOptions(ids: string[] = [], filters = '') {
  const options: { label: string; selection: CsvSelection }[] = [];
  if (ids.length)
    options.push({
      label: `Selected (${ids.length})`,
      selection: { scope: 'selected', ids: [...ids] }
    });
  if (filters)
    options.push({ label: 'Current filters', selection: { scope: 'filtered', filters } });
  options.push({ label: 'Whole project', selection: { scope: 'all' } });
  return options;
}

export function issueCount(count: number) {
  return count + (count === 1 ? ' issue' : ' issues');
}
