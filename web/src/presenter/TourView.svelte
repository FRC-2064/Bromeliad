<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    ArrowLeft,
    ArrowRight,
    Maximize,
    Minimize,
    Pause,
    Play,
    QrCode,
    Sun,
    Moon,
    Home,
  } from 'lucide-svelte';
  import { M3Modal, type ThemeStore } from '@frc2064/ui';
  import crest from '@frc2064/ui/assets/favicon.svg';
  import { renderSVG } from 'uqr';
  import { media, type Tour } from './tour';
  import Stage from './Stage.svelte';

  let { tour, theme }: { tour: Tour; theme: ThemeStore } = $props();
  let index = $state(0);
  let playing = $state(false);
  let visit = $state(0);
  let fullscreen = $state(false);
  let share = $state(false);
  let expanded = $state(false);
  let watching = $state(false);
  let nav: HTMLElement;
  let page = $derived(tour.pages[index]);
  let link = $derived(page.onshape || tour.pages[0].onshape);
  let total = $derived(tour.pages.length);
  let timer: ReturnType<typeof setTimeout>;
  const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)');

  function go(next: number, automatic = false) {
    // Re-selecting a page also restores its initial photo, zoom and video state.
    visit++;
    index = (next + total) % total;
    share = expanded = watching = false;
    playing = automatic;
    schedule();
    void tick().then(() => {
      const selected = nav?.children[index];
      if (selected && nav.scrollWidth > nav.clientWidth) {
        nav.scrollTo({
          left: (selected as HTMLElement).offsetLeft - (nav.clientWidth - selected.clientWidth) / 2,
          behavior: reducedMotion.matches ? 'instant' : 'smooth',
        });
      }
    });
  }

  function schedule() {
    clearTimeout(timer);
    if (watching || total < 2) return;
    if (playing) timer = setTimeout(() => go(index + 1, true), 12000);
    else if (!reducedMotion.matches) timer = setTimeout(() => go(0, true), 90000);
  }

  function interact() {
    playing = false;
    schedule();
  }

  function key(e: KeyboardEvent) {
    if (share || e.altKey || e.metaKey || e.ctrlKey) return;
    if (e.key === 'Escape') expanded = false;
    if (e.key === 'ArrowRight') go(index + 1);
    if (e.key === 'ArrowLeft') go(index - 1);
    if (e.key === 'Home') go(0);
  }

  onMount(() => {
    schedule();
    return () => clearTimeout(timer);
  });
</script>

<svelte:window onkeydown={key} />
<svelte:document onfullscreenchange={() => (fullscreen = !!document.fullscreenElement)} />

<main class="tour" class:expanded>
  <header>
    <button class="identity" onclick={() => go(0)} title="Go to the first page">
      <img src={crest} alt="" width="54" height="54" />
      <span><strong>{tour.team}</strong><span>{tour.season}</span></span>
    </button>
    <div class="flex items-center gap-2">
      {#if total > 1}
        <button
          class="btn btn-tonal"
          aria-label={playing ? 'Pause tour' : 'Play tour'}
          onclick={() => {
            if (playing) interact();
            else go(index, true);
          }}
        >
          {#if playing}<Pause size={20} /><span>Pause tour</span>{:else}<Play size={20} /><span>
              Play tour
            </span>{/if}
        </button>
      {/if}
      <button
        class="icon-btn"
        aria-label="Change theme"
        title="Change theme"
        onclick={() => theme.toggle()}
      >
        {#if theme.resolved === 'dark'}<Sun />{:else}<Moon />{/if}
      </button>
      {#if document.fullscreenEnabled}
        <button
          class="icon-btn"
          aria-label="Toggle fullscreen"
          title="Toggle fullscreen"
          onclick={() =>
            fullscreen ? document.exitFullscreen() : document.documentElement.requestFullscreen()}
        >
          {#if fullscreen}<Minimize />{:else}<Maximize />{/if}
        </button>
      {/if}
    </div>
  </header>

  <section class="content">
    {#key visit}
      <Stage
        {page}
        bind:expanded
        {interact}
        onwatch={(active) => {
          watching = active;
          interact();
        }}
      />
    {/key}
    <article aria-live={playing ? 'off' : 'polite'}>
      <div class="copy" onpointerdown={interact} onwheel={interact} role="group" aria-label="Description">
        <div class="position type-num">
          <span>{String(index + 1).padStart(2, '0')} / {String(total).padStart(2, '0')}</span>
          <div class="track"><div style:width={((index + 1) / total) * 100 + '%'}></div></div>
        </div>
        <h1>{page.title}</h1>
        <h2>{page.headline}</h2>
        <p>{page.story}</p>
      </div>
      <div class="actions">
        {#if link}
          <button
            class="btn btn-tonal"
            onclick={() => {
              share = true;
              interact();
            }}
          >
            <QrCode size={21} /> Onshape
          </button>
        {/if}
        {#if total > 1}
          <button
            class="icon-btn prev"
            title="Previous page"
            aria-label="Previous page"
            onclick={() => go(index - 1)}
          >
            <ArrowLeft />
          </button>
          <button class="btn btn-filled" onclick={() => go(index + 1)}>
            {#if index === total - 1}<Home size={21} /> Home{:else}Next <ArrowRight size={21} />{/if}
          </button>
        {/if}
      </div>
    </article>
  </section>

  <nav bind:this={nav} aria-label="Robot tour pages" onpointerdown={interact}>
    {#each tour.pages as item, i}
      <button aria-current={index === i ? 'page' : undefined} onclick={() => go(i)}>
        <img src={media(item.image)} alt="" draggable="false" />
        <span>{item.title}</span>
      </button>
    {/each}
  </nav>
</main>

{#if link}
  <M3Modal
    open={share}
    title={`${page.onshape ? page.title : tour.pages[0].title} in Onshape`}
    description="Scan with a phone to explore the live CAD. Internet access is required."
    maxWidth="sm"
    onclose={() => {
      share = false;
      interact();
    }}
  >
    {#if share}
      <img
        class="w-full max-w-80 mx-auto rounded-xl"
        alt="QR code for the Onshape model"
        src={'data:image/svg+xml;charset=utf-8,' +
          encodeURIComponent(renderSVG(link, { border: 4, ecc: 'M' }))}
      />
      <a class="btn btn-tonal w-full mt-5" href={link} target="_blank" rel="noopener noreferrer">
        Open Onshape in a new tab
      </a>
    {/if}
  </M3Modal>
{/if}

<style>
  .tour {
    --gap: clamp(10px, 1vw, 20px);
    display: grid;
    grid-template-rows: max-content minmax(0, 1fr) max-content;
    gap: var(--gap);
    height: 100dvh;
    min-height: 590px;
    padding: var(--gap) clamp(14px, 2vw, 42px) clamp(14px, 1.6vw, 30px);
    background: var(--color-surface);
    color: var(--color-on-surface);
    user-select: none;
  }
  header,
  .identity,
  .actions,
  .position {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  header {
    justify-content: space-between;
  }
  .identity {
    text-align: left;
    cursor: pointer;
    min-width: 0;
  }
  .identity span span {
    display: block;
    color: var(--color-on-surface-variant);
    font-size: clamp(14px, 1vw, 20px);
  }
  .identity strong {
    font-size: clamp(19px, 1.5vw, 32px);
    letter-spacing: -0.03em;
  }
  .content {
    display: grid;
    grid-template-columns: minmax(0, 1.52fr) minmax(405px, 1fr);
    gap: var(--gap);
    min-height: 0;
  }
  article {
    display: flex;
    flex-direction: column;
    justify-content: center;
    min-height: 0;
    padding: clamp(20px, 2.2vw, 46px);
    border-radius: 32px;
    background: var(--color-surface-container);
    gap: clamp(18px, 3.8vh, 46px);
  }
  .copy {
    overflow: auto;
    overscroll-behavior: contain;
    overflow-wrap: anywhere;
  }
  .position {
    font-size: clamp(15px, 1.15vw, 24px);
    color: var(--color-primary);
    font-weight: 600;
  }
  .track {
    background: var(--color-surface-container-highest);
    height: 7px;
    flex: 1;
    border-radius: 9px;
  }
  .track div {
    background: var(--color-primary);
    height: 100%;
    border-radius: inherit;
  }
  h1 {
    font-size: clamp(40px, 4.55vw, 100px);
    font-weight: 640;
    line-height: 1.02;
    letter-spacing: -0.055em;
    margin: clamp(14px, 3.4vh, 48px) 0 16px;
  }
  h2 {
    font-size: clamp(21px, 1.72vw, 38px);
    font-weight: 560;
    line-height: 1.13;
    color: var(--color-teal);
    letter-spacing: -0.025em;
  }
  p {
    font-size: clamp(18px, 1.38vw, 34px);
    line-height: 1.42;
    color: var(--color-on-surface-variant);
    margin-top: 16px;
    white-space: pre-line;
  }
  .actions {
    flex-wrap: wrap;
    gap: 8px;
  }
  .tour :global(.btn),
  .tour :global(.icon-btn) {
    min-height: 50px;
    min-width: 50px;
    font-size: clamp(16px, 1.15vw, 24px);
  }
  .actions .btn {
    height: clamp(52px, 4vw, 80px);
    padding: 0 clamp(15px, 1.55vw, 35px);
  }
  .prev {
    margin-left: auto;
    background: var(--color-surface-container-high);
  }
  nav {
    position: relative;
    display: flex;
    gap: 6px;
    overflow-x: auto;
    scrollbar-width: thin;
    overscroll-behavior: contain;
  }
  nav button {
    flex: 1 0 clamp(106px, 8.8vw, 168px);
    padding: 8px 6px 12px;
    background: var(--color-surface-container);
    cursor: pointer;
    border-radius: 9px;
    min-width: 0;
    display: grid;
    justify-items: center;
    align-items: center;
    gap: 4px;
    font-size: clamp(15px, 1.14vw, 25px);
    font-weight: 550;
    transition:
      background-color 0.18s,
      border-radius 0.18s;
  }
  nav span {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  nav button:first-child {
    border-radius: 24px 9px 9px 24px;
  }
  nav button:last-child {
    border-radius: 9px 24px 24px 9px;
  }
  nav button[aria-current],
  nav button:active {
    background: var(--color-primary-container);
    color: var(--color-on-primary-container);
    border-radius: 24px;
  }
  nav img {
    height: clamp(44px, 8vh, 110px);
    width: 100%;
    min-width: 0;
    object-fit: contain;
    border-radius: 12px;
  }
  nav button:focus-visible {
    outline-offset: -4px;
  }
  .expanded :is(header, article, nav) {
    display: none;
  }
  .expanded,
  .expanded .content {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    min-height: 0;
  }
  @media (max-width: 900px) {
    .tour:not(.expanded) {
      height: auto;
      min-height: 100dvh;
      grid-template-rows: auto auto 1fr;
    }
    .content {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: clamp(270px, 41dvh, 570px) auto;
    }
    nav {
      grid-row: 2;
      align-self: start;
    }
    nav img {
      display: none;
    }
    nav button {
      padding: 14px 6px;
    }
    header .btn span {
      display: none;
    }
    header .btn {
      padding: 0;
    }
    .identity {
      gap: 7px;
    }
    .identity img {
      width: 38px;
    }
    .identity strong {
      font-size: 16px;
    }
    header,
    header div {
      gap: 2px;
    }
    article {
      padding: 18px;
    }
    .actions .btn {
      padding: 0 12px;
    }
    .copy {
      overflow: visible;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    nav button {
      transition: none;
    }
  }
</style>
