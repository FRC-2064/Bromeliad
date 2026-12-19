<script lang="ts">
  import { onMount } from 'svelte';
  import { Banner } from '@frc2064/ui';
  import { createTheme } from '@frc2064/ui/theme';
  import { request, type Tour } from './tour';
  import TourView from './TourView.svelte';
  import Editor from './Editor.svelte';

  const theme = createTheme({ key: 'bromeliad_theme_v1' });
  const edit = location.pathname === '/presenter/edit';
  let tour = $state<Tour>();
  let error = $state('');

  onMount(() => {
    void request()
      .then((r) => r.json())
      .then((data) => {
        if (edit && !data.editable) throw new Error('Restart with -edit to make changes.');
        tour = data.tour;
      })
      .catch((e) => (error = e.message));
  });
</script>

<svelte:head>
  <title>{tour?.team ?? 'Bromeliad'} · {edit ? 'Tour editor' : 'Robot explorer'}</title>
</svelte:head>

{#if error}
  <div class="m-6"><Banner tone="error">{error}</Banner></div>
{:else if tour}
  {#if edit}
    <Editor {tour} />
  {:else}
    <TourView {tour} {theme} />
  {/if}
{:else}
  <p class="type-body m-6" role="status">Loading robot tour…</p>
{/if}
