<script lang="ts" module>
  import { type VariantProps, tv } from 'tailwind-variants';
  import { cn, type WithElementRef } from '$lib/utils.js';
  import type { HTMLAnchorAttributes, HTMLButtonAttributes } from 'svelte/elements';

  export const buttonVariants = tv({
    base: 'inline-flex shrink-0 items-center justify-center whitespace-nowrap font-medium select-none transition-[background,box-shadow] disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none',
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground shadow-button hover:bg-primary/90',
        outline: 'bg-card shadow-control hover:bg-muted',
        ghost:
          'text-secondary-foreground hover:bg-hover-strong hover:text-foreground aria-expanded:bg-hover-strong'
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
</script>

<script lang="ts">
  let {
    class: className,
    variant = 'default',
    size = 'default',
    ref = $bindable(null),
    href = undefined,
    type = 'button',
    disabled,
    children,
    ...restProps
  }: ButtonProps = $props();
</script>

{#if href}
  <a
    bind:this={ref}
    data-slot="button"
    class={cn(buttonVariants({ variant, size }), className)}
    href={disabled ? undefined : href}
    aria-disabled={disabled}
    role={disabled ? 'link' : undefined}
    tabindex={disabled ? -1 : undefined}
    {...restProps}
  >
    {@render children?.()}
  </a>
{:else}
  <button
    bind:this={ref}
    data-slot="button"
    class={cn(buttonVariants({ variant, size }), className)}
    {type}
    {disabled}
    {...restProps}
  >
    {@render children?.()}
  </button>
{/if}
