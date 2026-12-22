import { describe, expect, it } from 'vitest';
import { fileProblem } from './validation';

describe('attachment metadata validation', () => {
  it.each([
    ['raster.PNG', 'image/png'],
    ['photo.jpeg', 'image/jpeg'],
    ['photo.jpg', ''],
    ['notes.txt', 'text/plain;charset=utf-8'],
    ['handout.pdf', 'application/octet-stream'],
    ['🪷'.repeat(236) + '.jpg', 'image/jpeg']
  ])('accepts %s up to the 25 MiB limit', (name, type) => {
    expect(fileProblem({ name, type, size: 25 << 20 })).toBe('');
  });

  it.each([
    ['file', ''],
    ['txt', 'text/plain'],
    ['script.svg', 'image/svg+xml'],
    ['fake.jpg', 'image/png'],
    ['notes.txt', 'text/html'],
    ['.hidden.txt', ''],
    ['path/name.pdf', ''],
    ['path\\name.pdf', ''],
    ['a\u202eb.jpg', ''],
    ['a'.repeat(237) + '.jpg', '']
  ])('rejects unsafe or mismatched %s', (name, type) => {
    expect(fileProblem({ name, type, size: 1 })).not.toBe('');
  });

  it.each([0, (25 << 20) + 1])('rejects %d bytes', (size) => {
    expect(fileProblem({ name: 'file.txt', type: 'text/plain', size })).not.toBe('');
  });
});
