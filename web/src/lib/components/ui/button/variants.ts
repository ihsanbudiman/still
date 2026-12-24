import { type VariantProps, tv } from 'tailwind-variants';
import type { WithElementRef } from '$lib/utils.js';
import type { HTMLAnchorAttributes, HTMLButtonAttributes } from 'svelte/elements';

export const buttonVariants = tv({
  base: 'inline-flex shrink-0 items-center justify-center whitespace-nowrap font-medium select-none transition-[background,box-shadow,transform] duration-120 active:translate-y-[0.5px] disabled:pointer-events-none disabled:opacity-45 [&_svg]:pointer-events-none [&_kbd]:mr-[-4px] [&_kbd]:border-0 [&_kbd]:shadow-none [&_kbd]:bg-[light-dark(#ffffff24,#0000001a)] [&_kbd]:text-inherit [&_kbd]:opacity-75',
  variants: {
    variant: {
      default:
        'bg-primary text-primary-foreground shadow-button hover:bg-[color-mix(in_oklab,var(--primary)_88%,var(--background))]',
      outline:
        'bg-card shadow-control hover:bg-[color-mix(in_oklab,var(--card),var(--foreground)_4%)]',
      ghost:
        'text-secondary-foreground hover:bg-hover-strong hover:text-foreground aria-expanded:bg-hover-strong aria-expanded:text-foreground',
      active: 'bg-accent text-accent-foreground',
      destructive:
        'bg-destructive text-background hover:bg-[color-mix(in_oklab,var(--destructive)_88%,var(--background))]',
      'destructive-ghost': 'text-destructive hover:bg-hover-strong'
    },
    size: {
      default: 'h-[30px] gap-1.5 rounded-[7px] px-[11px]',
      sm: 'h-[26px] gap-1.5 rounded-md px-2 text-[12.5px]',
      icon: 'size-[30px] rounded-[7px]',
      'icon-sm': 'size-[26px] rounded-md'
    }
  },
  defaultVariants: {
    variant: 'default',
    size: 'default'
  }
});

export type ButtonVariant = VariantProps<typeof buttonVariants>['variant'];
export type ButtonSize = VariantProps<typeof buttonVariants>['size'];

export type ButtonProps = WithElementRef<HTMLButtonAttributes> &
  WithElementRef<HTMLAnchorAttributes> & {
    variant?: ButtonVariant;
    size?: ButtonSize;
  };
