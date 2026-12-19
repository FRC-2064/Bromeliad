<script lang="ts">
  import {
    Banner,
    Card,
    Checkbox,
    CodeBlock,
    DataGrid,
    EmptyState,
    FilterBar,
    M3Drawer,
    M3Modal,
    PageHeader,
    SegmentedList,
    SegmentedRow,
    SegmentedToggle,
    StatusPill,
    toasts,
    type DataGridColumn,
    type FilterOption,
    type SegmentedOption,
    type StatusTone,
  } from '@frc2064/ui';
  import {
    ArrowDownToLine,
    Download,
    Eye,
    FileText,
    RefreshCw,
    Terminal,
    Trash2,
  } from 'lucide-svelte';
  import { api } from '../lib/api';
  import { formatBytes, formatDateTime, formatTimeOnly, isRoboRIOLogSynced } from '../lib/format';
  import { appStore } from '../lib/store.svelte';
  import type { BromeliadLogFile, RemoteLog } from '../lib/types';

  interface UnifiedLogRow {
    id: string;
    source: 'roborio' | 'bromeliad';
    fileName: string;
    pathLabel: string;
    category: string;
    categoryLabel: string;
    categoryTone: StatusTone;
    bytes: number;
    modTime: string;
    textable: boolean;
    deletable: boolean;
    synced: boolean;
    roborio?: RemoteLog;
    bromeliad?: BromeliadLogFile;
  }

  let sourceTab = $state('all');
  let statusFilter = $state('all');
  let searchQuery = $state('');
  let sortBy = $state('modTime');
  let sortDir = $state<'asc' | 'desc'>('desc');
  let selectedIds = $state<string[]>([]);

  // Log preview drawer
  let previewOpen = $state(false);
  let previewRow = $state<UnifiedLogRow | null>(null);
  let previewText = $state('');
  let previewLoading = $state(false);

  // Cleanup modal
  let cleanupOpen = $state(false);
  let cleanupScope = $state<'selected' | 'synced' | 'all-roborio' | 'all'>('all-roborio');
  let cleaning = $state(false);

  const columns: DataGridColumn[] = [
    { key: 'select', label: '' },
    { key: 'fileName', label: 'Log file & path', sortable: true },
    { key: 'category', label: 'Source', hideBelowMd: true },
    { key: 'modTime', label: 'Modified', sortable: true, hideBelowMd: true },
    { key: 'bytes', label: 'Size', align: 'right', sortable: true },
    { key: 'status', label: 'Sync' },
    { key: 'actions', label: 'Actions', align: 'right' },
  ];

  function rioCategoryMeta(cat: RemoteLog['category']): { label: string; tone: StatusTone } {
    switch (cat) {
      case 'wpilog':
        return { label: 'WPILog', tone: 'teal' };
      case 'hoot':
        return { label: 'Hoot', tone: 'violet' };
      case 'revlog':
        return { label: 'REVLog', tone: 'info' };
      case 'console':
        return { label: 'Console', tone: 'primary' };
      case 'system':
        return { label: 'NI System', tone: 'warning' };
      default:
        return { label: 'roboRIO', tone: 'neutral' };
    }
  }

  function bromeliadKindMeta(kind: string): { label: string; tone: StatusTone } {
    switch (kind) {
      case 'ffmpeg-log':
        return { label: 'FFmpeg', tone: 'info' };
      case 'event-log':
        return { label: 'Events', tone: 'primary' };
      case 'manifest':
        return { label: 'Manifest', tone: 'neutral' };
      default:
        return { label: 'Bromeliad', tone: 'neutral' };
    }
  }

  const allRows = $derived.by<UnifiedLogRow[]>(() => {
    const rioRows: UnifiedLogRow[] = appStore.roborioLogs.map((l) => {
      const meta = rioCategoryMeta(l.category);
      return {
        id: `rio:${l.path}`,
        source: 'roborio',
        fileName: l.file_name,
        pathLabel: l.path,
        category: l.category,
        categoryLabel: meta.label,
        categoryTone: meta.tone,
        bytes: l.bytes,
        modTime: l.mod_time,
        textable: l.textable,
        deletable: true,
        synced: isRoboRIOLogSynced(l, appStore.syncState),
        roborio: l,
      };
    });

    const bromRows: UnifiedLogRow[] = appStore.bromeliadLogs.map((l) => {
      const meta = bromeliadKindMeta(l.kind);
      const isSynced = !!appStore.syncState?.sessions?.[l.session_id]?.files?.[l.relative_path];
      return {
        id: `brom:${l.id}`,
        source: 'bromeliad',
        fileName: l.file_name,
        pathLabel: `${l.session_id}/${l.relative_path}`,
        category: l.kind,
        categoryLabel: meta.label,
        categoryTone: meta.tone,
        bytes: l.bytes,
        modTime: l.mod_time,
        textable: true,
        deletable: !l.active && l.kind !== 'manifest',
        synced: isSynced,
        bromeliad: l,
      };
    });

    return [...rioRows, ...bromRows];
  });

  const sourceTabs = $derived<SegmentedOption[]>([
    { value: 'all', label: 'All logs', badge: allRows.length },
    {
      value: 'telemetry',
      label: 'WPILog / Hoot',
      badge: appStore.roborioLogs.filter((l) => l.category === 'wpilog' || l.category === 'hoot' || l.category === 'revlog').length,
    },
    {
      value: 'console',
      label: 'Console & System',
      badge: appStore.roborioLogs.filter((l) => l.category === 'console' || l.category === 'system' || l.category === 'other').length,
    },
    { value: 'bromeliad', label: 'Bromeliad', badge: appStore.bromeliadLogs.length },
    { value: 'live', label: 'Live daemon', badge: appStore.serviceLogs.length },
  ]);

  const sourceFilteredRows = $derived.by(() => {
    return allRows.filter((r) => {
      if (sourceTab === 'telemetry') {
        return r.source === 'roborio' && (r.category === 'wpilog' || r.category === 'hoot' || r.category === 'revlog');
      }
      if (sourceTab === 'console') {
        return r.source === 'roborio' && (r.category === 'console' || r.category === 'system' || r.category === 'other');
      }
      if (sourceTab === 'bromeliad') {
        return r.source === 'bromeliad';
      }
      return true;
    });
  });

  const statusOptions = $derived<FilterOption[]>([
    { value: 'all', label: 'All', count: sourceFilteredRows.length },
    ...(appStore.isPitMode
      ? [
          {
            value: 'unsynced',
            label: 'Unsynced',
            count: sourceFilteredRows.filter((r) => !r.synced).length,
          },
          {
            value: 'synced',
            label: 'Synced',
            count: sourceFilteredRows.filter((r) => r.synced).length,
          },
        ]
      : []),
  ]);

  const visibleRows = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    let list = sourceFilteredRows.filter((r) => {
      if (statusFilter === 'unsynced' && r.synced) return false;
      if (statusFilter === 'synced' && !r.synced) return false;
      if (q && !`${r.fileName} ${r.pathLabel} ${r.categoryLabel}`.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });

    list = [...list].sort((a, b) => {
      let cmp = 0;
      if (sortBy === 'fileName') {
        cmp = a.fileName.localeCompare(b.fileName);
      } else if (sortBy === 'bytes') {
        cmp = a.bytes - b.bytes;
      } else {
        cmp = new Date(a.modTime).getTime() - new Date(b.modTime).getTime();
      }
      return sortDir === 'asc' ? cmp : -cmp;
    });
    return list;
  });

  const totalLogBytes = $derived(allRows.reduce((acc, r) => acc + r.bytes, 0));

  const selectedRows = $derived(allRows.filter((r) => selectedIds.includes(r.id)));
  const selectedRoboRIOPaths = $derived(
    selectedRows.filter((r) => r.source === 'roborio' && r.roborio).map((r) => r.roborio!.path),
  );

  const deletableRows = $derived(allRows.filter((r) => r.deletable));

  const cleanupCandidates = $derived.by(() => {
    switch (cleanupScope) {
      case 'selected':
        return selectedRows.filter((r) => r.deletable);
      case 'synced':
        return deletableRows.filter((r) => r.synced);
      case 'all-roborio':
        return deletableRows.filter((r) => r.source === 'roborio');
      case 'all':
        return deletableRows;
    }
  });

  const cleanupBytes = $derived(cleanupCandidates.reduce((a, r) => a + r.bytes, 0));
  const cleanupUnsyncedCount = $derived(cleanupCandidates.filter((r) => !r.synced).length);

  const liveLogText = $derived.by(() => {
    if (appStore.serviceLogs.length === 0) return 'No live daemon logs captured yet.';
    return appStore.serviceLogs
      .map((e) => {
        const attrs = e.attrs
          ? ' ' +
            Object.entries(e.attrs)
              .map(([k, v]) => `${k}=${v}`)
              .join(' ')
          : '';
        return `${formatTimeOnly(e.time)} [${e.level}] ${e.message}${attrs}`;
      })
      .join('\n');
  });

  function toggleSelect(id: string) {
    if (selectedIds.includes(id)) {
      selectedIds = selectedIds.filter((x) => x !== id);
    } else {
      selectedIds = [...selectedIds, id];
    }
  }

  function selectAllVisible() {
    selectedIds = visibleRows.map((r) => r.id);
  }

  function selectAllSynced() {
    selectedIds = visibleRows.filter((r) => r.synced && r.deletable).map((r) => r.id);
  }

  async function openPreview(row: UnifiedLogRow) {
    previewRow = row;
    previewOpen = true;
    previewLoading = true;
    previewText = '';
    try {
      if (row.source === 'roborio' && row.roborio) {
        if (!row.textable) {
          previewText = `${row.fileName} is a binary ${row.categoryLabel} file (${formatBytes(row.bytes)}).\nTransfer it to the Pit PC or download it to open in AdvantageScope / Phoenix Tuner X.`;
        } else {
          previewText = (await api.previewRoboRIOLog(row.roborio.path)) || '(empty log file)';
        }
      } else if (row.bromeliad) {
        previewText =
          (await api.previewSessionFile(row.bromeliad.session_id, row.bromeliad.relative_path)) ||
          '(empty log file)';
      }
    } catch (err) {
      previewText = `Failed to load preview: ${err instanceof Error ? err.message : 'unknown error'}`;
    } finally {
      previewLoading = false;
    }
  }

  function openCleanupModal(initialScope?: 'selected' | 'synced' | 'all-roborio' | 'all') {
    if (initialScope) {
      cleanupScope = initialScope;
    } else if (selectedRows.some((r) => r.deletable)) {
      cleanupScope = 'selected';
    } else if (appStore.isPitMode && deletableRows.some((r) => r.synced)) {
      cleanupScope = 'synced';
    } else if (deletableRows.some((r) => r.source === 'roborio')) {
      cleanupScope = 'all-roborio';
    } else {
      cleanupScope = 'all';
    }
    cleanupOpen = true;
  }

  async function confirmCleanup() {
    const targets = cleanupCandidates;
    if (targets.length === 0) return;
    cleaning = true;
    try {
      const rioPaths = targets.filter((t) => t.source === 'roborio' && t.roborio).map((t) => t.roborio!.path);
      const bromItems = targets
        .filter((t) => t.source === 'bromeliad' && t.bromeliad)
        .map((t) => ({
          session_id: t.bromeliad!.session_id,
          relative_path: t.bromeliad!.relative_path,
        }));

      let totalDeleted = 0;
      let totalFreed = 0;
      let totalFailed = 0;

      if (rioPaths.length > 0) {
        const res = await api.cleanupRoboRIOLogs(rioPaths);
        totalDeleted += res.deleted?.length ?? 0;
        totalFreed += res.freed_bytes ?? 0;
        totalFailed += res.failed?.length ?? 0;
      }

      if (bromItems.length > 0) {
        const res = await api.cleanupBromeliadLogs(bromItems);
        totalDeleted += res.deleted?.length ?? 0;
        totalFreed += res.freed_bytes ?? 0;
        totalFailed += res.failed?.length ?? 0;
      }

      if (totalDeleted > 0) {
        toasts.show(
          `Cleaned up ${totalDeleted} robot log${totalDeleted === 1 ? '' : 's'} (${formatBytes(totalFreed)} freed)`,
          'success',
        );
      }
      if (totalFailed > 0) {
        toasts.show(`${totalFailed} log file(s) could not be deleted`, 'error');
      }

      const deletedIds = new Set(targets.map((t) => t.id));
      selectedIds = selectedIds.filter((id) => !deletedIds.has(id));
      cleanupOpen = false;
      await Promise.all([appStore.refreshRoboRIOLogs(), appStore.refreshBromeliadLogs()]);
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Log cleanup failed', 'error');
    } finally {
      cleaning = false;
    }
  }

  async function clearLiveBuffer() {
    try {
      await api.clearServiceLogs();
      appStore.serviceLogs = [];
      toasts.show('Cleared live daemon log buffer', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to clear log buffer', 'error');
    }
  }
</script>

<PageHeader
  title="Robot logs"
  stat={`${appStore.roborioLogs.length} roboRIO · ${appStore.bromeliadLogs.length} Bromeliad · ${formatBytes(totalLogBytes)} total`}
>
  {#snippet actions()}
    <button
      type="button"
      class="btn btn-tonal"
      onclick={() =>
        Promise.all([
          appStore.refreshRoboRIOLogs(),
          appStore.refreshBromeliadLogs(),
          appStore.refreshServiceLogs(),
        ])}
      disabled={appStore.roborioLoading}
    >
      <RefreshCw size={16} class={appStore.roborioLoading ? 'animate-spin' : ''} />
      <span>Scan robot</span>
    </button>

    <button
      type="button"
      class="btn btn-danger"
      disabled={deletableRows.length === 0}
      onclick={() => openCleanupModal()}
    >
      <Trash2 size={16} />
      <span>
        {selectedRows.some((r) => r.deletable)
          ? `Clean up selected (${selectedRows.filter((r) => r.deletable).length})`
          : 'Clean up robot logs'}
      </span>
    </button>

    {#if appStore.isPitMode}
      <button
        type="button"
        class="btn btn-filled"
        disabled={!appStore.roborioReachable || (selectedRoboRIOPaths.length === 0 && appStore.unsyncedRoboRIOLogs.length === 0)}
        onclick={() =>
          appStore.syncRoboRIOLogs(
            selectedRoboRIOPaths.length > 0 ? selectedRoboRIOPaths : undefined,
          )}
      >
        <ArrowDownToLine size={18} />
        <span>
          {selectedRoboRIOPaths.length > 0
            ? `Transfer selected (${selectedRoboRIOPaths.length})`
            : `Transfer all new (${appStore.unsyncedRoboRIOLogs.length})`}
        </span>
      </button>
    {/if}
  {/snippet}
</PageHeader>

<div class="space-y-4">
  {#if !appStore.roborioReachable && !appStore.roborioLoading}
    <Banner tone="warning" title={`roboRIO SFTP unreachable (${appStore.roborioHost || 'not configured'})`}>
      {appStore.roborioError || 'Connect the Pit PC to the robot network and power on the roboRIO to collect .wpilog, .hoot, and console logs.'}
    </Banner>
  {/if}

  <div class="overflow-x-auto pb-1">
    <SegmentedToggle
      options={sourceTabs}
      bind:value={sourceTab}
      ariaLabel="Robot log sources"
    />
  </div>

  {#if sourceTab === 'live'}
    <Card class="space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 class="type-headline">Live Bromeliad daemon logs</h2>
          <p class="type-body-sm" style="color: var(--color-on-surface-variant)">
            Real-time diagnostic output streamed from the recording appliance
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button type="button" class="btn btn-tonal" onclick={() => appStore.refreshServiceLogs()}>
            <RefreshCw size={15} />
            <span>Reload</span>
          </button>
          <button type="button" class="btn btn-secondary" onclick={clearLiveBuffer}>
            <Trash2 size={15} />
            <span>Clear buffer</span>
          </button>
        </div>
      </div>
      <CodeBlock label="bromeliad.service" code={liveLogText} maxHeight="480px" />
    </Card>
  {:else}
    <FilterBar
      options={statusOptions}
      bind:value={statusFilter}
      bind:search={searchQuery}
      showSearch
      searchPlaceholder="Search filename, /u/logs, .wpilog, .hoot, or session ID"
    >
      {#snippet trailing()}
        <div class="flex items-center gap-1.5">
          {#if selectedIds.length > 0}
            <button type="button" class="btn btn-text" onclick={() => (selectedIds = [])}>
              Clear ({selectedIds.length})
            </button>
          {:else if visibleRows.length > 0}
            <button type="button" class="btn btn-text" onclick={selectAllVisible}>
              Select all
            </button>
            {#if appStore.isPitMode && visibleRows.some((r) => r.synced && r.deletable)}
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
      rows={visibleRows}
      rowKey={(r) => r.id}
      gridTemplate="44px minmax(0, 2fr) 118px 148px 104px 104px 206px"
      bind:sortBy
      bind:sortDir
      interactive
      onrowclick={openPreview}
      ariaLabel="Robot log files"
    >
      {#snippet row(item)}
        <div role="presentation" onclick={(e) => e.stopPropagation()}>
          <Checkbox
            checked={selectedIds.includes(item.id)}
            ariaLabel={`Select ${item.fileName}`}
            onchange={() => toggleSelect(item.id)}
          />
        </div>

        <div class="min-w-0">
          <p class="type-title type-mono truncate">{item.fileName}</p>
          <p class="type-body-sm type-mono truncate" style="color: var(--color-on-surface-variant)">
            {item.pathLabel}
          </p>
        </div>

        <div class="hidden md:block">
          <StatusPill tone={item.categoryTone} size="sm">{item.categoryLabel}</StatusPill>
        </div>

        <span class="hidden md:block type-body-sm type-num" style="color: var(--color-on-surface-variant)">
          {formatDateTime(item.modTime)}
        </span>

        <span class="type-title type-num md:text-right">{formatBytes(item.bytes)}</span>

        <div>
          {#if appStore.isPitMode}
            <StatusPill tone={item.synced ? 'success' : 'primary'} size="sm">
              {item.synced ? 'Synced' : 'New'}
            </StatusPill>
          {:else}
            <StatusPill tone="neutral" size="sm">On robot</StatusPill>
          {/if}
        </div>

        <div role="presentation" class="flex items-center justify-end gap-1.5" onclick={(e) => e.stopPropagation()}>
          {#if appStore.isPitMode && item.source === 'roborio' && item.roborio}
            <button
              type="button"
              class="btn btn-tonal"
              onclick={() => appStore.syncRoboRIOLogs([item.roborio!.path])}
              title="Transfer log to Pit PC"
            >
              <ArrowDownToLine size={14} />
              <span>{item.synced ? 'Re-sync' : 'Sync'}</span>
            </button>
          {:else if item.source === 'roborio' && item.roborio}
            <a
              class="btn btn-tonal"
              href={api.roborioLogUrl(item.roborio.path)}
              title={`Download ${item.fileName}`}
            >
              <Download size={14} />
              <span>Save</span>
            </a>
          {:else if item.bromeliad}
            <a
              class="btn btn-tonal"
              href={api.sessionFileUrl(item.bromeliad.session_id, item.bromeliad.relative_path, { download: true })}
              title={`Download ${item.fileName}`}
            >
              <Download size={14} />
              <span>Save</span>
            </a>
          {/if}

          {#if item.textable}
            <button
              type="button"
              class="btn btn-secondary"
              onclick={() => openPreview(item)}
              title="Preview log"
              aria-label="Preview log"
            >
              <Eye size={14} />
            </button>
          {/if}

          {#if item.deletable}
            <button
              type="button"
              class="btn btn-secondary"
              onclick={() => {
                selectedIds = [item.id];
                openCleanupModal('selected');
              }}
              title="Delete log from robot"
              aria-label="Delete log from robot"
            >
              <Trash2 size={14} />
            </button>
          {/if}
        </div>
      {/snippet}

      {#snippet empty()}
        <EmptyState
          title="No robot logs found"
          description="Logs from /u/logs, /home/lvuser/logs, /home/lvuser, /var/local/natinst/log, and Bromeliad sessions appear here automatically."
          icon={sourceTab === 'live' ? Terminal : FileText}
        />
      {/snippet}
    </DataGrid>
  {/if}
</div>

<!-- Log Preview Drawer -->
<M3Drawer
  bind:open={previewOpen}
  title={previewRow?.fileName ?? 'Log preview'}
  description={previewRow ? `${previewRow.pathLabel} · ${formatBytes(previewRow.bytes)}` : ''}
  onclose={() => {
    previewOpen = false;
  }}
>
  {#if previewLoading}
    <p class="type-body" style="color: var(--color-on-surface-variant)">Loading log content…</p>
  {:else if previewRow}
    <CodeBlock label={previewRow.pathLabel} code={previewText} maxHeight="65vh" />
  {/if}

  {#snippet footer()}
    {#if previewRow}
      <div class="flex items-center justify-between gap-2 w-full">
        {#if previewRow.deletable}
          <button
            type="button"
            class="btn btn-danger"
            onclick={() => {
              selectedIds = [previewRow!.id];
              previewOpen = false;
              openCleanupModal('selected');
            }}
          >
            <Trash2 size={16} />
            <span>Delete from robot</span>
          </button>
        {:else}
          <span></span>
        {/if}

        <div class="flex items-center gap-2">
          {#if previewRow.source === 'roborio' && previewRow.roborio}
            <a class="btn btn-secondary" href={api.roborioLogUrl(previewRow.roborio.path)}>
              <Download size={16} />
              <span>Download</span>
            </a>
            {#if appStore.isPitMode}
              <button
                type="button"
                class="btn btn-filled"
                onclick={() => appStore.syncRoboRIOLogs([previewRow!.roborio!.path])}
              >
                <ArrowDownToLine size={16} />
                <span>Transfer to Pit PC</span>
              </button>
            {/if}
          {:else if previewRow.bromeliad}
            <a
              class="btn btn-filled"
              href={api.sessionFileUrl(previewRow.bromeliad.session_id, previewRow.bromeliad.relative_path, { download: true })}
            >
              <Download size={16} />
              <span>Download</span>
            </a>
          {/if}
        </div>
      </div>
    {/if}
  {/snippet}
</M3Drawer>

<!-- Clean Up Robot Logs Modal -->
<M3Modal
  bind:open={cleanupOpen}
  title="Clean up robot logs"
  description="Remove old log files from the roboRIO and Bromeliad to free up USB stick and flash storage."
  onclose={() => {
    if (!cleaning) cleanupOpen = false;
  }}
>
  <div class="space-y-4">
    <SegmentedToggle
      ariaLabel="Cleanup scope"
      value={cleanupScope}
      onchange={(v) => (cleanupScope = v as typeof cleanupScope)}
      options={[
        ...(selectedRows.some((r) => r.deletable)
          ? [{ value: 'selected', label: 'Selected', badge: selectedRows.filter((r) => r.deletable).length }]
          : []),
        ...(appStore.isPitMode
          ? [{ value: 'synced', label: 'Synced only', badge: deletableRows.filter((r) => r.synced).length }]
          : []),
        {
          value: 'all-roborio',
          label: 'All roboRIO',
          badge: deletableRows.filter((r) => r.source === 'roborio').length,
        },
        { value: 'all', label: 'All robot logs', badge: deletableRows.length },
      ]}
    />

    {#if cleanupCandidates.length === 0}
      <Banner tone="info" title="Nothing to clean up in this scope">
        {cleanupScope === 'synced'
          ? 'No robot logs have been synced to this Pit PC yet. Transfer logs first or switch scope.'
          : 'No deletable robot log files match this selection.'}
      </Banner>
    {:else}
      {#if appStore.isPitMode && cleanupUnsyncedCount > 0}
        <Banner tone="warning" title="Unsynced logs will be deleted">
          <span class="type-num">{cleanupUnsyncedCount}</span> of
          <span class="type-num">{cleanupCandidates.length}</span> files have not been transferred to this Pit PC yet.
          Only recognized log files are removed; robot code and deploy files are never touched.
        </Banner>
      {:else}
        <Banner tone="success" title="Ready to clean up">
          <span class="type-num">{cleanupCandidates.length}</span> log file{cleanupCandidates.length === 1 ? '' : 's'}
          (<span class="type-num">{formatBytes(cleanupBytes)}</span>) will be permanently removed from the robot.
        </Banner>
      {/if}

      <SegmentedList ariaLabel="Logs queued for cleanup">
        {#each cleanupCandidates.slice(0, 5) as row (row.id)}
          <SegmentedRow title={row.fileName} meta={`${row.pathLabel} · ${formatBytes(row.bytes)}`}>
            {#snippet trailing()}
              <StatusPill tone={row.categoryTone} size="sm">{row.categoryLabel}</StatusPill>
            {/snippet}
          </SegmentedRow>
        {/each}
      </SegmentedList>
      {#if cleanupCandidates.length > 5}
        <p class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
          + {cleanupCandidates.length - 5} more file{cleanupCandidates.length - 5 === 1 ? '' : 's'}
        </p>
      {/if}
    {/if}

    <div class="flex items-center justify-end gap-2 pt-2">
      <button type="button" class="btn btn-text" disabled={cleaning} onclick={() => (cleanupOpen = false)}>
        Cancel
      </button>
      <button
        type="button"
        class="btn btn-danger"
        disabled={cleaning || cleanupCandidates.length === 0}
        onclick={confirmCleanup}
      >
        <Trash2 size={16} />
        <span>
          {cleaning
            ? 'Cleaning up…'
            : `Delete ${cleanupCandidates.length} log${cleanupCandidates.length === 1 ? '' : 's'} (${formatBytes(cleanupBytes)})`}
        </span>
      </button>
    </div>
  </div>
</M3Modal>
