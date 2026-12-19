<script lang="ts">
  import { onMount } from 'svelte';

  let { src, onerror }: { src: string; onerror: () => void } = $props();
  let host: HTMLDivElement;
  let ready = $state(false);
  let viewer: import('./viewer').Viewer | undefined;
  export function reset() {
    viewer?.reset();
  }

  onMount(() => {
    const abort = new AbortController();
    async function start() {
      try {
        const { Viewer } = await import('./viewer');
        if (abort.signal.aborted) return;
        viewer = new Viewer(host, onerror);
        await viewer.load(src, abort.signal);
        ready = true;
      } catch {
        if (!abort.signal.aborted) onerror();
      }
    }
    void start();
    return () => {
      abort.abort();
      viewer?.dispose();
    };
  });
</script>

<div class="absolute inset-0" bind:this={host}></div>
{#if !ready}
  <p class="type-title absolute inset-0 grid place-items-center pointer-events-none" role="status">
    Loading model…
  </p>
{/if}
