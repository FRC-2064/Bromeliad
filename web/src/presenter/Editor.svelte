<script lang="ts">
  import { ArrowUp, ArrowDown, Plus, Trash2, Upload, Save, ExternalLink } from 'lucide-svelte';
  import { Card, Banner, M3Input, M3Textarea, SegmentedList, SegmentedRow } from '@frc2064/ui';
  import { media, request, type Tour } from './tour';

  let { tour }: { tour: Tour } = $props();
  let position = $state(0);
  let page = $derived(tour.pages[position]);
  let busy = $state(false);
  let error = $state('');
  let saved = $state(false);
  let dirty = $state(false);
  const slots = [
    { kind: 'image', label: 'Render or photo', accept: '.png,.jpg,.jpeg,.webp' },
    { kind: 'model', label: '3D model', accept: '.glb' },
    { kind: 'video', label: 'Video', accept: '.mp4,.webm' },
  ] as const;

  function changed() {
    dirty = true;
    saved = false;
  }

  function move(to: number) {
    const [moved] = tour.pages.splice(position, 1);
    tour.pages.splice(to, 0, moved);
    position = to;
    changed();
  }

  function remove() {
    if (!confirm('Remove this page from the tour? Media files will stay in the folder.')) return;
    tour.pages.splice(position, 1);
    position = Math.min(position, tour.pages.length - 1);
    changed();
  }

  async function upload(input: HTMLInputElement, kind: (typeof slots)[number]['kind']) {
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    const target = page;
    try {
      busy = true;
      error = '';
      if (file.size > 64 * 1024 * 1024) throw new Error('Choose a file under 64 MiB.');
      const r = await request('/media?name=' + encodeURIComponent(file.name), {
        method: 'POST',
        body: file,
      });
      target[kind] = (await r.json()).name;
      changed();
    } catch (e) {
      error = String(e);
    } finally {
      busy = false;
    }
  }

  async function save() {
    busy = true;
    error = '';
    try {
      await request('', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(tour),
      });
      saved = true;
      dirty = false;
    } catch (e) {
      error = String(e);
    } finally {
      busy = false;
    }
  }
</script>

<svelte:window
  onbeforeunload={(e) => {
    if (dirty || busy) e.preventDefault();
  }}
/>
<main class="mx-auto max-w-6xl p-4 sm:p-8 space-y-4">
  <header class="flex flex-wrap items-center gap-3">
    <h1 class="type-headline mr-auto">Tour editor</h1>
    <a class="btn btn-tonal" href="/presenter" target="_blank" rel="noreferrer">
      <ExternalLink size={18} /> View saved tour
    </a>
    <button class="btn btn-filled" disabled={busy || !dirty} onclick={save}>
      <Save size={18} /> Save tour
    </button>
  </header>
  <div role="status">
    {#if error}<Banner tone="error">{error}</Banner>
    {:else if saved}<Banner tone="success">
        Saved to tour.json. Reload any open tour to see your changes.
      </Banner>
    {:else if busy}Working…
    {:else if dirty}Unsaved changes
    {/if}
  </div>
  <fieldset
    disabled={busy}
    class="grid gap-4 md:grid-cols-[minmax(15rem,1fr)_2fr] items-start"
    oninput={changed}
  >
    <section class="space-y-3">
      <Card class="space-y-3">
        <M3Input label="Team" bind:value={tour.team} />
        <M3Input label="Season" bind:value={tour.season} />
      </Card>
      <SegmentedList ariaLabel="Tour pages">
        {#each tour.pages as item, i}
          <SegmentedRow
            title={item.title || 'Untitled'}
            selected={i === position}
            onclick={() => (position = i)}
          >
            {#snippet leading()}<span class="type-num">{i + 1}</span>{/snippet}
          </SegmentedRow>
        {/each}
      </SegmentedList>
      <button
        class="btn btn-tonal w-full"
        disabled={tour.pages.length >= 32}
        onclick={() => {
          tour.pages.push({ title: '', headline: '', story: '', image: '' });
          position = tour.pages.length - 1;
          changed();
        }}
      >
        <Plus size={18} /> Add page
      </button>
    </section>
    <Card class="space-y-4 min-w-0">
      <div class="flex flex-wrap gap-1 items-center">
        <h2 class="type-title mr-auto">Page {position + 1}{position === 0 ? ' · Home' : ''}</h2>
        <button
          class="icon-btn"
          aria-label="Move earlier"
          title="Move earlier"
          disabled={position === 0}
          onclick={() => move(position - 1)}
        >
          <ArrowUp />
        </button>
        <button
          class="icon-btn"
          aria-label="Move later"
          title="Move later"
          disabled={position === tour.pages.length - 1}
          onclick={() => move(position + 1)}
        >
          <ArrowDown />
        </button>
        <button
          class="icon-btn"
          aria-label="Delete page"
          title="Delete page"
          disabled={tour.pages.length === 1}
          onclick={remove}
        >
          <Trash2 />
        </button>
      </div>
      {#key page}
        <M3Input label="Page title" bind:value={page.title} />
        <M3Input label="Headline" bind:value={page.headline} />
        <M3Textarea label="Visitor description" rows={4} bind:value={page.story} />
        <M3Input
          label="Onshape link (optional)"
          type="url"
          placeholder="https://cad.onshape.com/…"
          helper="Use a view-only link you want visitors to scan. The home link is shared across pages unless overridden."
          value={page.onshape ?? ''}
          oninput={(e) => (page.onshape = e.currentTarget.value.trim())}
        />
        {#if page.image}<img
            class="w-full h-52 object-contain rounded-2xl bg-surface-container-high"
            alt={page.title}
            src={media(page.image)}
          />{/if}
        <p class="type-body-sm">
          Every page needs a photo or render. Add an optional self-contained GLB or silent clip. Maximum
          64 MiB each.
        </p>
        {#each slots as slot}
          <div class="flex items-center flex-wrap gap-2">
            <button class="btn btn-secondary" onclick={() => document.getElementById(slot.kind)?.click()}>
              <Upload size={17} />{slot.label}
            </button>
            <input
              type="file"
              hidden
              id={slot.kind}
              accept={slot.accept}
              onchange={(e) => upload(e.currentTarget, slot.kind)}
            />
            <span class="type-body-sm flex-1 min-w-28 break-all">{page[slot.kind] || slot.accept}</span>
            {#if slot.kind !== 'image' && page[slot.kind]}
              <button
                class="btn btn-text"
                onclick={() => {
                  page[slot.kind] = '';
                  changed();
                }}
              >
                Remove
              </button>
            {/if}
          </div>
        {/each}
      {/key}
    </Card>
  </fieldset>
</main>
