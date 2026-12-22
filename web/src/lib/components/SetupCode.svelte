<script lang="ts">
  import { encode } from 'uqr';

  let { uri }: { uri: string } = $props();
  const qr = $derived.by(() => {
    const { data, size } = encode(uri, { ecc: 'M', border: 4 });
    let path = '';
    for (const [y, row] of data.entries()) {
      for (const [x, filled] of row.entries()) {
        if (filled) path += 'M' + x + ',' + y + 'h1v1h-1z';
      }
    }
    return { path, size };
  });
</script>

<svg
  role="img"
  aria-label="Scan with your authenticator app or enter the setup key"
  viewBox={'0 0 ' + qr.size + ' ' + qr.size}
  class="mx-auto block aspect-square w-full max-w-56"
  shape-rendering="crispEdges"
>
  <rect width="100%" height="100%" fill="white" />
  <path d={qr.path} fill="black" />
</svg>
