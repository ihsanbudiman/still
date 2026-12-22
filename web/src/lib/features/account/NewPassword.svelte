<script lang="ts">
  const hint = $props.id();
</script>

<div class="grid gap-1.5">
  <label class="field">
    New password
    <input
      required
      type="password"
      name="newPassword"
      autocomplete="new-password"
      aria-describedby={hint}
    />
  </label>
  <p id={hint} class="text-muted-foreground">Use at least 12 characters.</p>
</div>
<label class="field">
  Confirm new password
  <input required type="password" name="confirmation" autocomplete="new-password" />
</label>
