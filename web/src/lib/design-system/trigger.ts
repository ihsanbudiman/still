import { buttonVariants } from '$lib/components/ui/button/variants.js';
import type { SelectVariant } from './select';

/** Trigger styles that `Select` and `DatePicker` share. */
export const triggerVariants: Record<SelectVariant, string> = {
  field: 'ds-select ds-select-full',
  compact: 'ds-select',
  ghost: buttonVariants({ variant: 'ghost', class: 'max-w-full shrink' }),
  cell: 'ds-cell',
  chip: buttonVariants({
    variant: 'outline',
    size: 'sm',
    class: 'max-w-full aria-expanded:bg-muted'
  })
};
