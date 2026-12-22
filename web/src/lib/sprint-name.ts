// Escape the display prefix itself so a legal user name can never equal
// the label generated for a different sprint or a built-in destination.
export function sprintLabel(name: string) {
  const reserved = /^(?:backlog|current\s+sprint|all\s+work|unavailable(?:\s+sprint)?)$/i;
  return reserved.test(name) || /^sprint\s+“/i.test(name) ? 'Sprint “' + name + '”' : name;
}
