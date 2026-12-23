import type { Sprint } from '$lib/api/client';

export function sprintClock(read: () => Sprint | undefined) {
  let now = $state(Date.now());
  const baseline = $derived.by(() => {
    const sprint = read();
    return sprint?.baselineAt ? Date.parse(sprint.baselineAt) : 0;
  });
  function update() {
    now = Date.now();
  }
  $effect(() => {
    if (baseline <= now) return;
    const timer = setTimeout(update, Math.min(Math.max(baseline - Date.now(), 0), 2_000_000_000));
    return () => clearTimeout(timer);
  });
  return {
    get scheduled() {
      return baseline > now;
    },
    update
  };
}
