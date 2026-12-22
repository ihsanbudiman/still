import { describe, expect, it } from 'vitest';
import { exportOptions, mapField, mapStatus, readCsv } from './csv';

describe('offline CSV input', () => {
  it('preserves CSV quoting, Unicode and embedded newlines for server-side validation', async () => {
    const csv = 'Issue key,Summary\r\nPRO-1,"Café, ""one""\r\ntwo"\r\n';
    expect(await readCsv(new Blob(['\ufeff', csv]))).toEqual({ csv, fields: [], statuses: [] });
  });

  it('rejects empty, malformed and oversized files before preview', async () => {
    await expect(readCsv(new Blob(['\ufeff  ']))).rejects.toThrow(/empty/);
    await expect(readCsv(new Blob([new Uint8Array([0xc3, 0x28])]))).rejects.toThrow(/UTF-8/);
    await expect(readCsv(new Blob(['a\0b']))).rejects.toThrow(/NUL/);
    const limit = 5 * 1024 * 1024;
    await expect(readCsv(new Blob(['é'.repeat(limit / 2), 'a']))).rejects.toThrow(/5 MiB/);
  });

  it('retains inferred mappings by index and discards overrides when the status source changes', () => {
    const columns = ['key', '', 'status', 'labels', 'labels'].map((field) => ({
      field,
      header: field,
      example: ''
    }));
    const auto = { csv: 'example', fields: [], statuses: [] };
    const mapped = mapStatus(mapStatus(auto, 'QA', 'one'), 'QA', 'two');
    const edited = mapField(mapped, columns, 1, 'title');
    expect(edited.fields).toEqual(['key', 'title', 'status', 'labels', 'labels']);
    expect(edited.statuses).toEqual([{ status: 'QA', columnId: 'two' }]);
    expect(mapStatus(edited, 'QA', '').statuses).toEqual([]);
    const ignored = mapField(edited, columns, 2, '');
    expect(ignored.fields).toEqual(['key', 'title', '', 'labels', 'labels']);
    expect(ignored.statuses).toEqual([]);
    expect(edited.fields[2]).toBe('status');
    expect(auto.fields).toEqual([]);
  });
});

describe('CSV export selection', () => {
  it('prefers selected issue IDs and snapshots only the parameters for each scope', () => {
    const ids = ['1166c9df-364b-42d6-9a68-59040dc23485'];
    const filters = 'type=task&type=story&q=A%26B&page=2';
    const options = exportOptions(ids, filters);
    ids.push('new');
    expect(options.map((o) => o.selection)).toEqual([
      { scope: 'selected', ids: [ids[0]] },
      { scope: 'filtered', filters },
      { scope: 'all' }
    ]);
    expect(exportOptions([], filters)[0].selection).toEqual({ scope: 'filtered', filters });
    expect(exportOptions().map((o) => o.selection)).toEqual([{ scope: 'all' }]);
  });
});
