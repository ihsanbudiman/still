const types = new Map([
  ['png', 'image/png'],
  ['jpg', 'image/jpeg'],
  ['jpeg', 'image/jpeg'],
  ['pdf', 'application/pdf'],
  ['txt', 'text/plain']
]);

// Give immediate feedback on metadata only. The server checks the bytes,
// including image dimensions and UTF-8, before publishing any attachment.
export function fileProblem({ name, size, type }: Pick<File, 'name' | 'size' | 'type'>) {
  if (!size) return 'Choose a file that is not empty.';
  if (size > 25 * 1024 * 1024) return 'Choose a file no larger than 25 MiB.';
  if (
    !name ||
    name.trim() !== name ||
    name.startsWith('.') ||
    Array.from(name).length > 240 ||
    /[<>:"/\\|?*]|[^\p{L}\p{M}\p{N}\p{P}\p{S} ]/u.test(name)
  ) {
    return 'Use a safe filename of up to 240 characters.';
  }
  const extension = name.match(/\.([a-z]+)$/i)?.[1].toLowerCase();
  const expected = extension && types.get(extension);
  const declared = type.split(';')[0].trim().toLowerCase();
  if (!expected || (declared && declared !== 'application/octet-stream' && declared !== expected)) {
    return 'Choose a PNG, JPEG, PDF or UTF-8 text (.txt) file with a matching type.';
  }
  return '';
}
