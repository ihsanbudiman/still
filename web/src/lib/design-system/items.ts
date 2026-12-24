import type { Component } from 'svelte';
import type { Check as Icon } from '@lucide/svelte';
import type { Person } from '$lib/api/client';

export type Segment<T extends string = string> = {
  id: T;
  label: string;
  icon?: Component<{ class?: string }>;
  href?: string;
  /** Extra detail that is not part of the accessible name. */
  count?: number;
};

export type MenuItem = {
  name: string;
  run?: () => void;
  /** Opens a submenu instead of running. */
  items?: MenuItem[];
  icon?: typeof Icon;
  person?: Person;
  /** Set this to true or false to make the item a checkbox. */
  selected?: boolean;
  /** Marks where the user is in a menu that navigates. */
  current?: boolean;
  /** Draw a line above the item. */
  divider?: boolean;
  destructive?: boolean;
  disabled?: boolean;
  /** A shortcut to show at the end. */
  hint?: string;
};
