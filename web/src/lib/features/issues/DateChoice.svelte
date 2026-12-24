<script lang="ts">
  import { DatePicker } from '$lib/design-system';

  let {
    value,
    update,
    label = 'Due date',
    chip = true
  }: {
    value: string;
    update: (date: string) => void;
    label?: string;
    chip?: boolean;
  } = $props();
</script>

<DatePicker {label} variant={chip ? 'chip' : 'cell'} bind:value={() => value, update} />
