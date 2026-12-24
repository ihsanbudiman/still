import { describe, expect, it } from 'vitest';
import { fileProblem } from './validation';

describe('attachment metadata validation', () => {
  it.each([
    'raster.PNG',
    'photo.jpeg',
    'photo.jpg',
    'notes.txt',
    'handout.pdf',
    'file',
    'txt',
    'report.csv',
    'archive.zip',
    'diagram.svg',
    'notes.md',
    'data.xlsx',
    '🪷'.repeat(236) + '.jpg'
  ])('accepts %s up to the 25 MiB limit', (name) => {
    expect(fileProblem({ name, size: 25 << 20 })).toBe('');
  });

  it.each([
    '.hidden.txt',
    'path/name.pdf',
    'path\\name.pdf',
    'a\u202eb.jpg',
    'a'.repeat(237) + '.jpg'
  ])('rejects unsafe filename %s', (name) => {
    expect(fileProblem({ name, size: 1 })).not.toBe('');
  });

  it.each([0, (25 << 20) + 1])('rejects %d bytes', (size) => {
    expect(fileProblem({ name: 'file.txt', size })).not.toBe('');
  });
});
