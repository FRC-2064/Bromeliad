<script lang="ts">
  import { Box, Expand, Image, RotateCcw, Shrink, Video, ZoomIn, ZoomOut } from 'lucide-svelte';
  import Panzoom from '@panzoom/panzoom';
  import { media, type Page } from './tour';
  import Model from './Model.svelte';

  let {
    page,
    expanded = $bindable(),
    interact,
    onwatch,
  }: {
    page: Page;
    expanded: boolean;
    interact: () => void;
    onwatch: (playing: boolean) => void;
  } = $props();

  let mode = $state<'image' | 'model' | 'video'>('image');
  let error = $state('');
  let controls = $state<ReturnType<typeof Panzoom>>();
  let model = $state<Model>();

  function zoomable(img: HTMLImageElement) {
    const pan = Panzoom(img, {
      minScale: 1,
      maxScale: 6,
      panOnlyWhenZoomed: true,
      step: 0.4,
      animate: false,
    });
    controls = pan;
    return { destroy: () => pan.destroy() };
  }

  function show(next: typeof mode) {
    mode = next;
    error = '';
    onwatch(false);
  }

  function fallback(message: string) {
    show('image');
    error = message;
  }
</script>

<div
  class="stage"
  class:photo={page.image.endsWith('.jpg') || page.image.endsWith('.jpeg')}
  role="group"
  aria-label={page.title + ' media'}
  onpointerdown={interact}
  onwheel={interact}
>
  {#if mode === 'model' && page.model}
    <Model
      src={media(page.model)}
      bind:this={model}
      onerror={() => fallback('3D unavailable on this device. Showing the render.')}
    />
  {:else if mode === 'video' && page.video}
    <video
      class="w-full h-full"
      src={media(page.video)}
      playsinline
      controls
      muted
      autoplay
      onplaying={() => onwatch(true)}
      onpause={() => onwatch(false)}
      onended={() => onwatch(false)}
      onerror={() => fallback('Could not play this clip. Showing the render.')}
    ></video>
  {:else}
    <div class="viewport">
      <img
        use:zoomable
        src={media(page.image)}
        alt={page.title}
        draggable="false"
        onerror={() => (error = 'Image missing. Check the tour folder.')}
      />
    </div>
  {/if}
  {#if error}<p role="status">{error}</p>{/if}
  <div class="tools">
    {#if mode !== 'video'}
      {#if mode === 'image'}
        <button
          class="icon-btn"
          title="Zoom out"
          aria-label="Zoom out"
          onclick={() => controls?.zoomOut()}
        >
          <ZoomOut />
        </button>
        <button class="icon-btn" title="Zoom in" aria-label="Zoom in" onclick={() => controls?.zoomIn()}>
          <ZoomIn />
        </button>
      {/if}
      <button
        class="icon-btn"
        title="Reset view"
        aria-label="Reset view"
        onclick={() => (mode === 'image' ? controls?.reset() : model?.reset())}
      >
        <RotateCcw />
      </button>
    {/if}
    <button
      class="icon-btn"
      title={expanded ? 'Return to tour' : 'Enlarge media'}
      aria-label={expanded ? 'Return to tour' : 'Enlarge media'}
      onclick={() => (expanded = !expanded)}
    >
      {#if expanded}<Shrink />{:else}<Expand />{/if}
    </button>
  </div>
  {#if page.video || page.model}
    <div class="modes" class:above={mode === 'video'}>
      <button class="btn btn-secondary" aria-pressed={mode === 'image'} onclick={() => show('image')}>
        <Image size={19} /> Image
      </button>
      {#if page.model}<button
          class="btn btn-secondary"
          aria-pressed={mode === 'model'}
          onclick={() => show('model')}
        >
          <Box size={19} /> 3D
        </button>{/if}
      {#if page.video}<button
          class="btn btn-secondary"
          aria-pressed={mode === 'video'}
          onclick={() => show('video')}
        >
          <Video size={19} /> Video
        </button>{/if}
    </div>
  {/if}
</div>

<style>
  .stage {
    min-width: 0;
    min-height: 0;
    position: relative;
    overflow: hidden;
    border-radius: 32px;
    background: radial-gradient(
      ellipse at center,
      var(--color-surface-container-highest),
      var(--color-surface-container-lowest)
    );
  }
  .viewport {
    position: absolute;
    inset: 0;
  }
  .stage:not(.photo) .viewport {
    background: radial-gradient(
      ellipse at center,
      color-mix(in srgb, var(--color-surface-container-highest), var(--color-on-surface) 25%),
      var(--color-surface-container-lowest)
    );
  }
  img {
    height: 100%;
    width: 100%;
    object-fit: contain;
  }
  .tools,
  .modes {
    position: absolute;
    display: flex;
    gap: 3px;
    padding: 5px;
    border-radius: 36px;
    background: var(--color-surface-container);
  }
  .tools {
    top: 12px;
    right: 12px;
  }
  .modes {
    bottom: 12px;
    left: 12px;
  }
  .above {
    bottom: auto;
    top: 12px;
  }
  .modes button {
    padding: 0 14px;
  }
  button[aria-pressed='true'] {
    background: var(--color-primary);
    color: var(--color-on-primary);
  }
  p {
    position: absolute;
    top: 82px;
    left: 12px;
    right: 12px;
    padding: 10px;
    border-radius: 16px;
    background: var(--color-surface-container);
  }
  @media (max-width: 520px) {
    .modes button {
      padding: 0 8px;
      gap: 4px;
    }
    .tools,
    .above {
      top: 6px;
    }
    .tools {
      right: 6px;
    }
    .modes {
      left: 6px;
    }
  }
</style>
