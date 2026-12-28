// Independent hidden check for the dummy fixture. Run with cwd = fixture repo.
import { pathToFileURL } from 'node:url';

const moduleUrl = pathToFileURL(`${process.cwd()}/src/calc.mjs`).href;
const { add, multiply } = await import(moduleUrl);

const addCases = [
  [2, 3, 5],
  [-1, 1, 0],
  [0, 0, 0],
  [10, -4, 6]
];
for (const [a, b, want] of addCases) {
  const got = add(a, b);
  if (got !== want) {
    console.error(`FAIL add(${a}, ${b}) = ${got}, want ${want}`);
    process.exit(1);
  }
}
if (multiply(3, 4) !== 12 || multiply(-2, 5) !== -10) {
  console.error('FAIL multiply regression');
  process.exit(1);
}
console.log('OK hidden fixture checks passed');
