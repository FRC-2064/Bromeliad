<script lang="ts">
  import {
    Banner,
    Checkbox,
    CodeBlock,
    DataGrid,
    EmptyState,
    FilterBar,
    M3Drawer,
    M3Modal,
    PageHeader,
    SectionHeader,
    SegmentedList,
    SegmentedRow,
    StatusPill,
    toasts,
    type DataGridColumn,
    type FilterOption,
  } from '@frc2064/ui';
  import {
    ArrowDownToLine,
    Download,
    Film,
    FileVideo,
    RefreshCw,
    Trash2,
  } from 'lucide-svelte';
  import { api } from '../lib/api';
  import {
    formatBytes,
    formatDateTime,
    formatDuration,
    friendlyMatchTitle,
    isSessionSynced,
    pitMatchForSession,
  } from '../lib/format';
  import { appStore } from '../lib/store.svelte';
  import type { SessionDetail, SessionSummary } from '../lib/types';

  let filterValue = $state('all');
  let searchQuery = $state('');
  let sortBy = $state('started_at');
  let sortDir = $state<'asc' | 'desc'>('desc');

  let selectedIds = $state<string[]>([]);

  // Inspector drawer state
  let drawerOpen = $state(false);
  let activeDetail = $state<SessionDetail | null>(null);
  let detailLoading = $state(false);
  let logPreviews = $state<Record<string, string>>({});

  // Cleanup confirmation modal state
  let cleanupOpen = $state(false);
  let cleanupTargets = $state<SessionSummary[]>([]);
  let cleaning = $state(false);

  const columns: DataGridColumn[] = [
    { key: 'select', label: '' },
    { key: 'match', label: 'Session & match', sortable: true },
    { key: 'started_at', label: 'Recorded', sortable: true, hideBelowMd: true },
    { key: 'cameras', label: 'Media', hideBelowMd: true },
    { key: 'total_bytes', label: 'Size', align: 'right', sortable: true },
    { key: 'status', label: 'Status' },
    { key: 'actions', label: 'Actions', align: 'right' },
  ];

  const filterOptions = $derived<FilterOption[]>([
    { value: 'all', label: 'All', count: appStore.sessions.length },
    ...(appStore.isPitMode
      ? [
          { value: 'unsynced', label: 'Unsynced', count: appStore.unsyncedSessions.length },
          { value: 'synced', label: 'Synced', count: appStore.syncedSessions.length },
        ]
      : []),
    {
      value: 'matches',
      label: 'Matches',
      count: appStore.sessions.filter((s) => s.match_number > 0).length,
    },
    {
      value: 'interrupted',
      label: 'Interrupted',
      count: appStore.sessions.filter((s) => s.interrupted).length,
      tone: 'warning' as const,
    },
  ]);

  const filteredSessions = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    let list = appStore.sessions.filter((s) => {
      if (filterValue === 'unsynced' && (s.active || isSessionSynced(s, appStore.syncState))) return false;
      if (filterValue === 'synced' && !isSessionSynced(s, appStore.syncState)) return false;
      if (filterValue === 'matches' && s.match_number <= 0) return false;
      if (filterValue === 'interrupted' && !s.interrupted) return false;
      if (q) {
        const hay = `${s.session_id} ${s.match_label} ${s.event_name} ${s.cameras.map((c) => c.display_name).join(' ')}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    list = [...list].sort((a, b) => {
      let cmp = 0;
      if (sortBy === 'match') {
        cmp = friendlyMatchTitle(a).localeCompare(friendlyMatchTitle(b));
      } else if (sortBy === 'total_bytes') {
        cmp = a.total_bytes - b.total_bytes;
      } else {
        cmp = a.session_id.localeCompare(b.session_id);
      }
      return sortDir === 'asc' ? cmp : -cmp;
    });

    return list;
  });

  const totalFootageBytes = $derived(
    appStore.sessions.reduce((acc, s) => acc + s.total_bytes + s.log_bytes, 0),
  );

  const selectedSessions = $derived(
    appStore.sessions.filter((s) => selectedIds.includes(s.session_id) && !s.active),
  );

  const cleanupTotalBytes = $derived(
    cleanupTargets.reduce((acc, s) => acc + s.total_bytes + s.log_bytes, 0),
  );

  const cleanupUnsyncedCount = $derived(
    cleanupTargets.filter((s) => !isSessionSynced(s, appStore.syncState)).length,
  );

  function toggleSelect(id: string) {
    if (selectedIds.includes(id)) {
      selectedIds = selectedIds.filter((x) => x !== id);
    } else {
      selectedIds = [...selectedIds, id];
    }
  }

  function selectAllVisible() {
    selectedIds = filteredSessions.filter((s) => !s.active).map((s) => s.session_id);
  }

  function selectAllSynced() {
    selectedIds = appStore.syncedSessions.map((s) => s.session_id);
  }

  function clearSelection() {
    selectedIds = [];
  }

  async function openInspector(sess: SessionSummary) {
    drawerOpen = true;
    detailLoading = true;
    activeDetail = null;
    logPreviews = {};
    try {
      activeDetail = await api.getSession(sess.session_id);
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to load session details', 'error');
      drawerOpen = false;
    } finally {
      detailLoading = false;
    }
  }

  async function loadLogPreview(sessionId: string, relPath: string) {
    if (logPreviews[relPath]) return;
    try {
      const txt = await api.previewSessionFile(sessionId, relPath);
      logPreviews = { ...logPreviews, [relPath]: txt || '(empty file)' };
    } catch (err) {
      logPreviews = {
        ...logPreviews,
        [relPath]: `Error loading preview: ${err instanceof Error ? err.message : 'unknown error'}`,
      };
    }
  }

  function openCleanupModal(targets: SessionSummary[]) {
    const deletable = targets.filter((s) => !s.active);
    if (deletable.length === 0) {
      toasts.show('No finalized sessions available to clean up', 'info');
      return;
    }
    cleanupTargets = deletable;
    cleanupOpen = true;
  }

  async function confirmCleanup() {
    cleaning = true;
    try {
      const ids = cleanupTargets.map((s) => s.session_id);
      const res = await api.cleanupSessions(ids);
      const deletedCount = res.deleted?.length ?? 0;
      if (deletedCount > 0) {
        toasts.show(
          `Cleaned up ${deletedCount} session${deletedCount === 1 ? '' : 's'} (${formatBytes(res.freed_bytes)} freed)`,
          'success',
        );
      }
      if (res.failed && res.failed.length > 0) {
        toasts.show(`${res.failed.length} session(s) could not be deleted`, 'error');
      }
      selectedIds = selectedIds.filter((id) => !ids.includes(id));
      if (activeDetail && ids.includes(activeDetail.session_id)) {
        drawerOpen = false;
        activeDetail = null;
      }
      cleanupOpen = false;
      await Promise.all([appStore.refreshSessions(), appStore.refreshStatus()]);
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Cleanup failed', 'error');
    } finally {
      cleaning = false;
    }
  }
</script>

<PageHeader
  title="Robot footage"
  stat={`${appStore.sessions.length} session${appStore.sessions.length === 1 ? '' : 's'} · ${formatBytes(totalFootageBytes)} on coprocessor`}
>
  {#snippet actions()}
    <button
      type="button"
      class="btn btn-tonal"
      onclick={() => appStore.refreshSessions()}
      disabled={appStore.refreshing}
    >
      <RefreshCw size={16} class={appStore.refreshing ? 'animate-spin' : ''} />
      <span>Refresh</span>
    </button>

    {#if selectedSessions.length > 0}
      <button
        type="button"
        class="btn btn-danger"
        onclick={() => openCleanupModal(selectedSessions)}
      >
        <Trash2 size={16} />
        <span>Clean up ({selectedSessions.length})</span>
      </button>
    {:else if appStore.isPitMode && appStore.syncedSessions.length > 0}
      <button
        type="button"
        class="btn btn-danger"
        onclick={() => openCleanupModal(appStore.syncedSessions)}
      >
        <Trash2 size={16} />
        <span>Clean up synced ({appStore.syncedSessions.length})</span>
      </button>
    {/if}

    {#if appStore.isPitMode}
      <button
        type="button"
        class="btn btn-filled"
        disabled={selectedSessions.length === 0 && appStore.unsyncedSessions.length === 0}
        onclick={() =>
          appStore.syncSessions(
            selectedSessions.length > 0
              ? selectedSessions.map((s) => s.session_id)
              : appStore.unsyncedSessions.map((s) => s.session_id),
          )}
      >
        <ArrowDownToLine size={18} />
        <span>
          {selectedSessions.length > 0
            ? `Transfer selected (${selectedSessions.length})`
            : `Transfer unsynced (${appStore.unsyncedSessions.length})`}
        </span>
      </button>
    {/if}
  {/snippet}
</PageHeader>

<div class="space-y-4">
  {#if !appStore.sessionsReachable && appStore.sessionsError}
    <Banner tone="warning" title="Unable to list sessions from coprocessor">
      {appStore.sessionsError}
    </Banner>
  {/if}

  <FilterBar
    options={filterOptions}
    bind:value={filterValue}
    bind:search={searchQuery}
    showSearch
    searchPlaceholder="Search match, event, camera, or session ID"
  >
    {#snippet trailing()}
      <div class="flex items-center gap-1.5">
        {#if selectedIds.length > 0}
          <button type="button" class="btn btn-text" onclick={clearSelection}>
            Clear ({selectedIds.length})
          </button>
        {:else if filteredSessions.length > 0}
          <button type="button" class="btn btn-text" onclick={selectAllVisible}>
            Select all
          </button>
          {#if appStore.isPitMode && appStore.syncedSessions.length > 0}
            <button type="button" class="btn btn-text" onclick={selectAllSynced}>
              Select synced
            </button>
          {/if}
        {/if}
      </div>
    {/snippet}
  </FilterBar>

  <DataGrid
    {columns}
    rows={filteredSessions}
    rowKey={(s) => s.session_id}
    gridTemplate="44px minmax(0, 2fr) 150px 150px 110px 124px 176px"
    bind:sortBy
    bind:sortDir
    interactive
    onrowclick={openInspector}
    ariaLabel="Recorded footage sessions"
  >
    {#snippet row(sess)}
      {@const synced = isSessionSynced(sess, appStore.syncState)}
      {@const mp4Ready = !!appStore.syncState?.sessions?.[sess.session_id]?.transcoded}
      {@const linkedMatch = pitMatchForSession(sess, appStore.eventData?.matches ?? [])}

      <div role="presentation" onclick={(e) => e.stopPropagation()}>
        <Checkbox
          checked={selectedIds.includes(sess.session_id)}
          disabled={sess.active}
          ariaLabel={`Select ${friendlyMatchTitle(sess)}`}
          onchange={() => toggleSelect(sess.session_id)}
        />
      </div>

      <div class="min-w-0">
        <div class="flex flex-wrap items-center gap-2">
          <p class="type-title truncate">{friendlyMatchTitle(sess)}</p>
          {#if linkedMatch?.played}
            <StatusPill
              tone={linkedMatch.outcome === 'win' ? 'success' : linkedMatch.outcome === 'loss' ? 'error' : 'neutral'}
              size="sm"
            >
              <span class="type-num">
                {linkedMatch.outcome ? linkedMatch.outcome.toUpperCase() + ' ' : ''}{linkedMatch.red_score}–{linkedMatch.blue_score}
              </span>
            </StatusPill>
          {/if}
        </div>
        <p class="type-body-sm type-mono truncate" style="color: var(--color-on-surface-variant)">
          {sess.event_name ? `${sess.event_name} · ` : ''}{sess.session_id}
        </p>
      </div>

      <span class="hidden md:block type-body-sm type-num" style="color: var(--color-on-surface-variant)">
        {formatDateTime(sess.started_at)}
      </span>

      <div class="hidden md:block min-w-0">
        <p class="type-body-sm type-num">
          {sess.camera_count} cam{sess.camera_count === 1 ? '' : 's'} · {sess.total_segments} seg{sess.total_segments === 1 ? '' : 's'}
        </p>
        <p class="type-body-sm type-num" style="color: var(--color-on-surface-subtle)">
          {formatDuration(sess.duration_seconds)}
        </p>
      </div>

      <span class="type-title type-num md:text-right">{formatBytes(sess.total_bytes)}</span>

      <div class="flex flex-wrap items-center gap-1">
        {#if sess.active}
          <StatusPill tone="info" size="sm">Recording</StatusPill>
        {:else if sess.interrupted}
          <StatusPill tone="warning" size="sm">Interrupted</StatusPill>
        {:else if appStore.isPitMode && synced}
          <StatusPill tone="success" size="sm">{mp4Ready ? 'Synced · MP4' : 'Synced'}</StatusPill>
        {:else if appStore.isPitMode}
          <StatusPill tone="primary" size="sm">Unsynced</StatusPill>
        {:else}
          <StatusPill tone="neutral" size="sm">Finalized</StatusPill>
        {/if}
      </div>

      <div role="presentation" class="flex items-center justify-end gap-1.5" onclick={(e) => e.stopPropagation()}>
        {#if appStore.isPitMode && !sess.active}
          <button
            type="button"
            class="btn btn-tonal"
            onclick={() => appStore.syncSessions([sess.session_id])}
            title="Transfer to Pit PC"
          >
            <ArrowDownToLine size={15} />
            <span>{synced ? 'Re-sync' : 'Sync'}</span>
          </button>
        {:else}
          <a
            class="btn btn-tonal"
            href={api.sessionArchiveUrl(sess.session_id)}
            title="Download uncompressed session .tar archive"
          >
            <Download size={15} />
            <span>Tar</span>
          </a>
        {/if}
        <button
          type="button"
          class="btn btn-secondary"
          disabled={sess.active}
          onclick={() => openCleanupModal([sess])}
          title={sess.active ? 'Cannot delete active recording' : 'Delete session from robot'}
          aria-label="Delete session from robot"
        >
          <Trash2 size={15} />
        </button>
      </div>
    {/snippet}

    {#snippet empty()}
      <EmptyState
        title="No matching footage sessions"
        description={appStore.sessions.length === 0
          ? 'Connect to the robot coprocessor or start a recording to see footage here.'
          : 'Try clearing your search or switching filter chips.'}
        icon={Film}
      />
    {/snippet}
  </DataGrid>
</div>

<!-- Session Detail Drawer -->
<M3Drawer
  bind:open={drawerOpen}
  title={activeDetail ? friendlyMatchTitle(activeDetail) : 'Loading session…'}
  description={activeDetail
    ? `${activeDetail.session_id} · ${formatDateTime(activeDetail.started_at)} · ${formatDuration(activeDetail.duration_seconds)}`
    : ''}
  onclose={() => {
    drawerOpen = false;
  }}
>
  {#if detailLoading}
    <p class="type-body" style="color: var(--color-on-surface-variant)">Loading camera segments and logs…</p>
  {:else if activeDetail}
    {@const syncedRec = appStore.syncState?.sessions?.[activeDetail.session_id]}
    <div class="space-y-6">
      {#if activeDetail.interrupted}
        <Banner tone="warning" title="Interrupted session">
          Power or the service stopped before finalization completed. Recorded segments are still downloadable and usually playable in VLC or FFmpeg.
        </Banner>
      {/if}

      {#if syncedRec}
        <Banner tone="success" title="Synced on Pit PC">
          Saved locally at <span class="type-mono">{syncedRec.local_dir}</span>
          {#if syncedRec.transcoded}
            · MP4 export ready ({syncedRec.mp4_files?.length ?? 0} file{(syncedRec.mp4_files?.length ?? 0) === 1 ? '' : 's'})
          {/if}
        </Banner>
      {/if}

      <!-- Cameras & Video Segments -->
      {#each activeDetail.camera_details as cam (cam.safe_dir_name)}
        <div class="space-y-2.5">
          <SectionHeader
            title={cam.display_name}
            subtitle={`${cam.total_segments} segment${cam.total_segments === 1 ? '' : 's'} · ${formatBytes(cam.total_bytes)}`}
          />
          <SegmentedList ariaLabel={`Segments for ${cam.display_name}`}>
            {#each cam.segments as seg (seg.relative_path)}
              <SegmentedRow
                meta={`Attempt ${seg.attempt_id} · ${formatDuration(seg.duration_seconds)}${seg.frames ? ` · ${seg.frames} frames` : ''}`}
                title={seg.file_name}
                subtitle={seg.partial ? 'Unfinalized partial segment' : formatDateTime(seg.mod_time)}
              >
                {#snippet trailing()}
                  <div class="flex items-center gap-2">
                    <span class="type-title type-num">{formatBytes(seg.bytes)}</span>
                    <a
                      class="btn btn-tonal"
                      href={api.sessionFileUrl(activeDetail!.session_id, seg.relative_path, { download: true })}
                      title={`Download ${seg.file_name}`}
                    >
                      <Download size={15} />
                      <span>MKV</span>
                    </a>
                  </div>
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </div>
      {/each}

      <!-- Session Logs & Manifests -->
      {#if activeDetail.logs.length > 0}
        <div class="space-y-2.5">
          <SectionHeader
            title="Session logs & metadata"
            subtitle="FFmpeg diagnostics, event journals, and session manifest"
          />
          <SegmentedList ariaLabel="Session diagnostic logs">
            {#each activeDetail.logs as lf (lf.relative_path)}
              <SegmentedRow
                meta={`${lf.kind} · ${formatBytes(lf.bytes)}`}
                title={lf.file_name}
                subtitle={lf.relative_path}
                expandable
                onclick={() => loadLogPreview(activeDetail!.session_id, lf.relative_path)}
              >
                {#snippet trailing()}
                  <a
                    class="btn btn-text"
                    href={api.sessionFileUrl(activeDetail!.session_id, lf.relative_path, { download: true })}
                    onclick={(e) => e.stopPropagation()}
                  >
                    Download
                  </a>
                {/snippet}
                {#snippet detail()}
                  <CodeBlock
                    label={lf.relative_path}
                    code={logPreviews[lf.relative_path] ?? 'Loading preview…'}
                    maxHeight="260px"
                  />
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </div>
      {/if}
    </div>
  {/if}

  {#snippet footer()}
    {#if activeDetail}
      {@const isSynced = isSessionSynced(activeDetail, appStore.syncState)}
      <div class="flex flex-wrap items-center justify-between gap-2 w-full">
        <button
          type="button"
          class="btn btn-danger"
          disabled={activeDetail.active}
          onclick={() => openCleanupModal([activeDetail!])}
        >
          <Trash2 size={16} />
          <span>Delete from robot</span>
        </button>

        <div class="flex flex-wrap items-center gap-2">
          <a
            class="btn btn-secondary"
            href={api.sessionArchiveUrl(activeDetail.session_id)}
          >
            <Download size={16} />
            <span>Download .tar</span>
          </a>

          {#if appStore.isPitMode && isSynced && appStore.syncState?.ffmpeg_available}
            <button
              type="button"
              class="btn btn-tonal"
              onclick={() => appStore.transcodeSessionMP4(activeDetail!.session_id)}
            >
              <FileVideo size={16} />
              <span>Convert to MP4</span>
            </button>
          {/if}

          {#if appStore.isPitMode && !activeDetail.active}
            <button
              type="button"
              class="btn btn-filled"
              onclick={() => appStore.syncSessions([activeDetail!.session_id])}
            >
              <ArrowDownToLine size={16} />
              <span>{isSynced ? 'Re-sync to Pit PC' : 'Transfer to Pit PC'}</span>
            </button>
          {/if}
        </div>
      </div>
    {/if}
  {/snippet}
</M3Drawer>

<!-- Cleanup Confirmation Modal -->
<M3Modal
  bind:open={cleanupOpen}
  title="Clean up robot footage?"
  description={`This permanently removes ${cleanupTargets.length} session${cleanupTargets.length === 1 ? '' : 's'} (${formatBytes(cleanupTotalBytes)}) from the coprocessor.`}
  onclose={() => {
    if (!cleaning) cleanupOpen = false;
  }}
>
  <div class="space-y-4">
    {#if appStore.isPitMode && cleanupUnsyncedCount > 0}
      <Banner tone="warning" title="Unsynced footage included">
        <span class="type-num">{cleanupUnsyncedCount}</span> of the selected session{cleanupUnsyncedCount === 1 ? '' : 's'}
        has not been transferred to this Pit PC yet. Deleting it will lose that video permanently.
      </Banner>
    {:else if appStore.isPitMode}
      <Banner tone="success" title="Safely backed up on Pit PC">
        All selected sessions are already verified on this Pit PC.
      </Banner>
    {/if}

    <SegmentedList ariaLabel="Sessions to delete">
      {#each cleanupTargets.slice(0, 6) as s (s.session_id)}
        <SegmentedRow
          title={friendlyMatchTitle(s)}
          meta={`${s.session_id} · ${formatBytes(s.total_bytes + s.log_bytes)}`}
        >
          {#snippet trailing()}
            {#if appStore.isPitMode}
              <StatusPill tone={isSessionSynced(s, appStore.syncState) ? 'success' : 'warning'} size="sm">
                {isSessionSynced(s, appStore.syncState) ? 'Synced' : 'Unsynced'}
              </StatusPill>
            {/if}
          {/snippet}
        </SegmentedRow>
      {/each}
    </SegmentedList>
    {#if cleanupTargets.length > 6}
      <p class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
        + {cleanupTargets.length - 6} more session{cleanupTargets.length - 6 === 1 ? '' : 's'}
      </p>
    {/if}

    <div class="flex items-center justify-end gap-2 pt-2">
      <button type="button" class="btn btn-text" disabled={cleaning} onclick={() => (cleanupOpen = false)}>
        Cancel
      </button>
      <button type="button" class="btn btn-danger" disabled={cleaning} onclick={confirmCleanup}>
        <Trash2 size={16} />
        <span>{cleaning ? 'Cleaning up…' : `Delete ${cleanupTargets.length} session${cleanupTargets.length === 1 ? '' : 's'}`}</span>
      </button>
    </div>
  </div>
</M3Modal>
