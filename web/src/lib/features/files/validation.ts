// Give immediate feedback on metadata only. The server stores arbitrary files
// as non-inline downloads and only marks verified PNG/JPEG bytes as inline images.
export function fileProblem({ name, size }: Pick<File, 'name' | 'size'>) {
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
  return '';
}
