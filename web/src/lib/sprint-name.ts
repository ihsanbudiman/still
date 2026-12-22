// Keep real sprint names distinct from the built-in filter and destination choices.
export function sprintLabel(name: string) {
  return /^(backlog|current sprint)$/i.test(name) ? name + ' (sprint)' : name;
}
