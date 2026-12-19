<script lang="ts">
  import {
    Banner,
    Card,
    Checkbox,
    DataGrid,
    EmptyState,
    FilterBar,
    M3Drawer,
    M3Input,
    M3Modal,
    M3Select,
    M3Textarea,
    MetricTile,
    PageHeader,
    ProgressTile,
    SectionHeader,
    SegmentedList,
    SegmentedRow,
    SegmentedToggle,
    StatusPill,
    type DataGridColumn,
    type FilterOption,
    type SegmentedOption,
    type SelectOption,
    type StatusTone,
  } from '@frc2064/ui';
  import {
    AlertTriangle,
    ArrowLeftRight,
    BatteryCharging,
    BatteryFull,
    CheckCircle2,
    ClipboardCheck,
    Edit3,
    Plus,
    RotateCcw,
    ScanBarcode,
    Trash2,
    Wrench,
  } from 'lucide-svelte';
  import { formatDateTime, formatElapsed } from '../lib/format';
  import { appStore } from '../lib/store.svelte';
  import type {
    Battery,
    BatteryStatus,
    ChecklistItem,
    IssuePriority,
    IssueStatus,
    PitIssue,
  } from '../lib/types';

  interface Props {
    onopenscanner?: () => void;
  }

  let { onopenscanner }: Props = $props();

  let activeTab = $state<'batteries' | 'checklist' | 'issues'>('batteries');

  // Battery modal
  let batModalOpen = $state(false);
  let batEditingId = $state('');
  let batLabel = $state('');
  let batStatus = $state<BatteryStatus>('ready');
  let batChargerSlot = $state('');
  let batRint = $state('');
  let batVoltage = $state('');
  let batNotes = $state('');

  // Checklist reset modal & template drawer
  let resetModalOpen = $state(false);
  let nextMatchInput = $state('');
  let templateDrawerOpen = $state(false);
  let draftTemplate = $state<ChecklistItem[]>([]);

  // Issues filter & modal
  let issueFilter = $state('open');
  let issueSearch = $state('');
  let issueModalOpen = $state(false);
  let issueEditingId = $state('');
  let issueTitle = $state('');
  let issueDetails = $state('');
  let issueCategory = $state('mechanical');
  let issuePriority = $state<IssuePriority>('normal');
  let issueStatus = $state<IssueStatus>('open');
  let issueMatchTag = $state('');

  const batteries = $derived(appStore.pitState?.batteries ?? []);
  const swapHistory = $derived(appStore.pitState?.swap_history ?? []);
  const checklist = $derived(appStore.pitState?.checklist ?? []);
  const checklistHistory = $derived(appStore.pitState?.checklist_history ?? []);
  const issues = $derived(appStore.pitState?.issues ?? []);

  const tabOptions = $derived<SegmentedOption[]>([
    { value: 'batteries', label: 'Batteries', icon: BatteryFull, badge: appStore.readyBatteryCount },
    {
      value: 'checklist',
      label: 'Turnaround checklist',
      icon: ClipboardCheck,
      badge: Math.max(0, appStore.checklistSummary.total - appStore.checklistSummary.done),
    },
    { value: 'issues', label: 'Pit issues', icon: Wrench, badge: appStore.openIssues.length },
  ]);

  const batteryColumns: DataGridColumn[] = [
    { key: 'label', label: 'Battery', sortable: true },
    { key: 'status', label: 'Status' },
    { key: 'timer', label: 'Time in state', hideBelowMd: true },
    { key: 'health', label: 'Rint / Voltage', hideBelowMd: true },
    { key: 'cycles', label: 'Cycles', align: 'right', hideBelowMd: true },
    { key: 'actions', label: 'Actions', align: 'right' },
  ];

  const batteryStatusOptions: SelectOption[] = [
    { value: 'ready', label: 'Ready (charged)' },
    { value: 'on_robot', label: 'On robot' },
    { value: 'charging', label: 'Charging' },
    { value: 'needs_charge', label: 'Needs charge / cooling' },
    { value: 'retired', label: 'Retired / damaged' },
  ];

  const issueCategoryOptions: SelectOption[] = [
    { value: 'mechanical', label: 'Mechanical' },
    { value: 'electrical', label: 'Electrical' },
    { value: 'software', label: 'Software' },
    { value: 'strategy', label: 'Drive / Strategy' },
  ];

  const issuePriorityOptions: SelectOption[] = [
    { value: 'high', label: 'High priority' },
    { value: 'normal', label: 'Normal' },
    { value: 'low', label: 'Low' },
  ];

  const issueStatusOptions: SelectOption[] = [
    { value: 'open', label: 'Open' },
    { value: 'in_progress', label: 'In progress' },
    { value: 'fixed', label: 'Fixed' },
  ];

  const groupedChecklist = $derived.by(() => {
    const groups = new Map<string, ChecklistItem[]>();
    for (const item of checklist) {
      const cat = item.category || 'General';
      if (!groups.has(cat)) groups.set(cat, []);
      groups.get(cat)!.push(item);
    }
    return Array.from(groups.entries());
  });

  const issueFilterOptions = $derived<FilterOption[]>([
    { value: 'open', label: 'Active', count: issues.filter((i) => i.status !== 'fixed').length },
    { value: 'high', label: 'High priority', count: appStore.highPriorityOpenIssues.length, tone: 'warning' },
    { value: 'fixed', label: 'Fixed', count: issues.filter((i) => i.status === 'fixed').length },
    { value: 'all', label: 'All', count: issues.length },
  ]);

  const filteredIssues = $derived.by(() => {
    const q = issueSearch.trim().toLowerCase();
    return issues.filter((i) => {
      if (issueFilter === 'open' && i.status === 'fixed') return false;
      if (issueFilter === 'high' && (i.status === 'fixed' || i.priority !== 'high')) return false;
      if (issueFilter === 'fixed' && i.status !== 'fixed') return false;
      if (q && !`${i.title} ${i.details ?? ''} ${i.category} ${i.match_tag ?? ''}`.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  });

  function batteryStatusMeta(st: BatteryStatus): { label: string; tone: StatusTone } {
    switch (st) {
      case 'ready':
        return { label: 'Ready', tone: 'success' };
      case 'on_robot':
        return { label: 'On robot', tone: 'primary' };
      case 'charging':
        return { label: 'Charging', tone: 'info' };
      case 'needs_charge':
        return { label: 'Needs charge', tone: 'warning' };
      case 'retired':
        return { label: 'Retired', tone: 'error' };
    }
  }

  function priorityTone(p: IssuePriority): StatusTone {
    if (p === 'high') return 'error';
    if (p === 'normal') return 'primary';
    return 'neutral';
  }

  function issueStatusMeta(st: IssueStatus): { label: string; tone: StatusTone } {
    if (st === 'fixed') return { label: 'Fixed', tone: 'success' };
    if (st === 'in_progress') return { label: 'In progress', tone: 'info' };
    return { label: 'Open', tone: 'warning' };
  }

  function openNewBattery() {
    batEditingId = '';
    batLabel = `B${String(batteries.length + 1).padStart(2, '0')}`;
    batStatus = 'ready';
    batChargerSlot = '';
    batRint = '';
    batVoltage = '';
    batNotes = '';
    batModalOpen = true;
  }

  function openEditBattery(b: Battery) {
    batEditingId = b.id;
    batLabel = b.label;
    batStatus = b.status;
    batChargerSlot = b.charger_slot ?? '';
    batRint = b.rint_mohm ? String(b.rint_mohm) : '';
    batVoltage = b.voltage ? String(b.voltage) : '';
    batNotes = b.notes ?? '';
    batModalOpen = true;
  }

  async function submitBattery(e: SubmitEvent) {
    e.preventDefault();
    const ok = await appStore.saveBattery({
      id: batEditingId || undefined,
      label: batLabel.trim(),
      status: batStatus,
      charger_slot: batStatus === 'charging' ? batChargerSlot.trim() : '',
      rint_mohm: batRint ? Number(batRint) : 0,
      voltage: batVoltage ? Number(batVoltage) : 0,
      notes: batNotes.trim(),
    });
    if (ok) batModalOpen = false;
  }

  async function quickToggleCharge(b: Battery) {
    const next: BatteryStatus = b.status === 'charging' ? 'ready' : 'charging';
    await appStore.saveBattery({
      ...b,
      status: next,
    });
  }

  function openResetChecklist() {
    nextMatchInput = appStore.eventData?.next_match?.label ?? '';
    resetModalOpen = true;
  }

  async function confirmResetChecklist(e: SubmitEvent) {
    e.preventDefault();
    await appStore.resetChecklist(nextMatchInput.trim());
    resetModalOpen = false;
  }

  function openTemplateEditor() {
    draftTemplate = checklist.map((c) => ({ ...c }));
    templateDrawerOpen = true;
  }

  function addDraftItem() {
    draftTemplate = [
      ...draftTemplate,
      { id: '', category: 'Mechanical', title: '', checked: false },
    ];
  }

  function removeDraftItem(idx: number) {
    draftTemplate = draftTemplate.filter((_, i) => i !== idx);
  }

  async function saveDraftTemplate() {
    const ok = await appStore.saveChecklistTemplate(draftTemplate);
    if (ok) templateDrawerOpen = false;
  }

  function openNewIssue() {
    issueEditingId = '';
    issueTitle = '';
    issueDetails = '';
    issueCategory = 'mechanical';
    issuePriority = 'normal';
    issueStatus = 'open';
    issueMatchTag = appStore.eventData?.next_match?.short_label ?? '';
    issueModalOpen = true;
  }

  function openEditIssue(i: PitIssue) {
    issueEditingId = i.id;
    issueTitle = i.title;
    issueDetails = i.details ?? '';
    issueCategory = i.category;
    issuePriority = i.priority;
    issueStatus = i.status;
    issueMatchTag = i.match_tag ?? '';
    issueModalOpen = true;
  }

  async function submitIssue(e: SubmitEvent) {
    e.preventDefault();
    const ok = await appStore.saveIssue({
      id: issueEditingId || undefined,
      title: issueTitle.trim(),
      details: issueDetails.trim(),
      category: issueCategory,
      priority: issuePriority,
      status: issueStatus,
      match_tag: issueMatchTag.trim(),
    });
    if (ok) issueModalOpen = false;
  }

  async function cycleIssueStatus(i: PitIssue) {
    const next: IssueStatus =
      i.status === 'open' ? 'in_progress' : i.status === 'in_progress' ? 'fixed' : 'open';
    await appStore.saveIssue({ ...i, status: next });
  }
</script>

<PageHeader
  title="Pit operations"
  stat={`${appStore.readyBatteryCount} batteries ready · ${appStore.checklistSummary.done}/${appStore.checklistSummary.total} turnaround checks · ${appStore.openIssues.length} open issues`}
>
  {#snippet actions()}
    {#if activeTab === 'batteries'}
      {#if appStore.nextRecommendedBattery}
        <button
          type="button"
          class="btn btn-tonal"
          onclick={() => appStore.swapBattery(appStore.nextRecommendedBattery!.id)}
        >
          <ArrowLeftRight size={16} />
          <span>Swap in {appStore.nextRecommendedBattery.label}</span>
        </button>
      {/if}
      <button type="button" class="btn btn-filled" onclick={openNewBattery}>
        <Plus size={18} />
        <span>Add battery</span>
      </button>
    {:else if activeTab === 'checklist'}
      <button type="button" class="btn btn-tonal" onclick={openTemplateEditor}>
        <Edit3 size={16} />
        <span>Edit template</span>
      </button>
      <button type="button" class="btn btn-filled" onclick={openResetChecklist}>
        <RotateCcw size={16} />
        <span>New match turnaround</span>
      </button>
    {:else}
      {#if onopenscanner}
        <button type="button" class="btn btn-tonal" onclick={onopenscanner}>
          <ScanBarcode size={16} />
          <span>Scan fix QR</span>
        </button>
      {/if}
      <button type="button" class="btn btn-filled" onclick={openNewIssue}>
        <Plus size={18} />
        <span>Log pit issue</span>
      </button>
    {/if}
  {/snippet}
</PageHeader>

<div class="space-y-6">
  <div class="overflow-x-auto pb-1">
    <SegmentedToggle options={tabOptions} bind:value={activeTab} ariaLabel="Pit operations sections" />
  </div>

  <!-- BATTERIES -->
  {#if activeTab === 'batteries'}
    <div class="grid gap-3 sm:grid-cols-3">
      <MetricTile
        label="Currently on robot"
        value={appStore.onRobotBattery?.label ?? 'None'}
        note={appStore.onRobotBattery
          ? `Installed ${formatElapsed(appStore.onRobotBattery.state_changed_at, appStore.nowMs)} ago${appStore.onRobotBattery.last_match ? ` · ${appStore.onRobotBattery.last_match}` : ''}`
          : 'Swap a Ready battery onto the robot'}
        status={appStore.onRobotBattery ? 'Active' : 'Empty'}
        statusTone={appStore.onRobotBattery ? 'primary' : 'warning'}
      />

      <MetricTile
        label="Recommended next"
        value={appStore.nextRecommendedBattery?.label ?? 'None'}
        note={appStore.nextRecommendedBattery
          ? `${appStore.nextRecommendedBattery.rint_mohm ? `${appStore.nextRecommendedBattery.rint_mohm} mΩ · ` : ''}Rested ${formatElapsed(appStore.nextRecommendedBattery.state_changed_at, appStore.nowMs)}`
          : 'No batteries currently marked Ready'}
        status={`${appStore.readyBatteryCount} ready`}
        statusTone={appStore.readyBatteryCount > 0 ? 'success' : 'error'}
        interactive={!!appStore.nextRecommendedBattery}
        onclick={() => {
          if (appStore.nextRecommendedBattery) void appStore.swapBattery(appStore.nextRecommendedBattery.id);
        }}
      />

      <MetricTile
        label="On chargers"
        value={batteries.filter((b) => b.status === 'charging').length}
        unit="charging"
        note={`${batteries.filter((b) => b.status === 'needs_charge').length} waiting for charger`}
        status={batteries.filter((b) => b.status === 'needs_charge').length > 0 ? 'Plug in' : 'Caught up'}
        statusTone={batteries.filter((b) => b.status === 'needs_charge').length > 0 ? 'warning' : 'success'}
      />
    </div>

    <DataGrid
      columns={batteryColumns}
      rows={batteries}
      rowKey={(b) => b.id}
      gridTemplate="minmax(0, 1.4fr) 136px 140px 140px 76px 210px"
      interactive
      onrowclick={openEditBattery}
      ariaLabel="Battery cart fleet"
    >
      {#snippet row(b)}
        {@const meta = batteryStatusMeta(b.status)}
        {@const isRec = appStore.nextRecommendedBattery?.id === b.id}
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <p class="type-title">{b.label}</p>
            {#if isRec}
              <StatusPill tone="teal" size="sm">Next up</StatusPill>
            {/if}
          </div>
          <p class="type-body-sm truncate" style="color: var(--color-on-surface-variant)">
            {b.charger_slot ? `${b.charger_slot} · ` : ''}{b.notes || b.last_match || 'No notes'}
          </p>
        </div>

        <div>
          <StatusPill tone={meta.tone} size="sm">{meta.label}</StatusPill>
        </div>

        <span class="hidden md:block type-body-sm type-num" style="color: var(--color-on-surface-variant)">
          {formatElapsed(b.state_changed_at, appStore.nowMs)}
        </span>

        <span class="hidden md:block type-body-sm type-num" style="color: var(--color-on-surface-variant)">
          {b.rint_mohm ? `${b.rint_mohm} mΩ` : '—'}{b.voltage ? ` · ${b.voltage.toFixed(2)}V` : ''}
        </span>

        <span class="hidden md:block type-title type-num md:text-right">{b.cycles}</span>

        <div role="presentation" class="flex items-center justify-end gap-1.5" onclick={(e) => e.stopPropagation()}>
          {#if b.status !== 'on_robot' && b.status !== 'retired'}
            <button
              type="button"
              class="btn btn-tonal"
              onclick={() => appStore.swapBattery(b.id)}
              title={`Install ${b.label} onto the robot`}
            >
              <ArrowLeftRight size={14} />
              <span>Swap in</span>
            </button>
          {/if}
          {#if b.status !== 'on_robot' && b.status !== 'retired'}
            <button
              type="button"
              class="btn btn-secondary"
              onclick={() => quickToggleCharge(b)}
              title={b.status === 'charging' ? 'Mark Ready' : 'Mark Charging'}
            >
              <BatteryCharging size={14} />
              <span>{b.status === 'charging' ? 'Ready' : 'Charge'}</span>
            </button>
          {/if}
        </div>
      {/snippet}
    </DataGrid>

    {#if swapHistory.length > 0}
      <section class="space-y-3">
        <SectionHeader title="Recent battery swaps" subtitle="Automatically recorded whenever a battery is swapped in" />
        <SegmentedList ariaLabel="Battery swap history">
          {#each swapHistory.slice(0, 6) as sw (sw.id)}
            <SegmentedRow
              meta={formatDateTime(sw.at)}
              title={`Installed ${sw.battery_label}${sw.replaced_label ? ` (pulled ${sw.replaced_label})` : ''}`}
              subtitle={sw.match_label || 'Pit swap'}
            />
          {/each}
        </SegmentedList>
      </section>
    {/if}

  <!-- TURNAROUND CHECKLIST -->
  {:else if activeTab === 'checklist'}
    <ProgressTile
      label={appStore.pitState?.turnaround_match
        ? `Turnaround for ${appStore.pitState.turnaround_match}`
        : 'Current match turnaround'}
      value={`${appStore.checklistSummary.done} / ${appStore.checklistSummary.total}`}
      subtitle={`${appStore.checklistSummary.percent}% complete · started ${formatElapsed(appStore.pitState?.turnaround_started, appStore.nowMs)} ago`}
      percent={appStore.checklistSummary.percent}
      tone={appStore.checklistSummary.percent === 100 ? 'teal' : 'blue'}
      icon={ClipboardCheck}
    />

    {#each groupedChecklist as [category, items] (category)}
      <section class="space-y-2.5">
        <SectionHeader
          title={category}
          subtitle={`${items.filter((it) => appStore.isChecklistItemDone(it)).length} of ${items.length} done`}
        />
        <SegmentedList ariaLabel={`${category} checklist`}>
          {#each items as item (item.id)}
            {@const done = appStore.isChecklistItemDone(item)}
            {@const autoDone = !item.checked && done}
            <SegmentedRow
              title={item.title}
              subtitle={autoDone
                ? 'Automatically verified from Bromeliad sync state'
                : item.checked_at
                  ? `Checked ${formatDateTime(item.checked_at)}`
                  : ''}
              selected={done}
              interactive
              onclick={() => appStore.toggleChecklistItem(item.id, !item.checked)}
            >
              {#snippet leading()}
                <div role="presentation" onclick={(e) => e.stopPropagation()}>
                  <Checkbox
                    checked={done}
                    ariaLabel={item.title}
                    onchange={(checked) => appStore.toggleChecklistItem(item.id, checked)}
                  />
                </div>
              {/snippet}
              {#snippet trailing()}
                {#if item.auto_key}
                  <StatusPill tone={done ? 'success' : 'info'} size="sm">
                    {done ? 'Auto synced' : 'Auto check'}
                  </StatusPill>
                {:else if done}
                  <StatusPill tone="success" size="sm">Done</StatusPill>
                {/if}
              {/snippet}
            </SegmentedRow>
          {/each}
        </SegmentedList>
      </section>
    {/each}

    {#if checklistHistory.length > 0}
      <section class="space-y-2.5">
        <SectionHeader title="Previous turnarounds" />
        <SegmentedList ariaLabel="Checklist turnaround history">
          {#each checklistHistory.slice(0, 5) as rec (rec.id)}
            <SegmentedRow
              meta={formatDateTime(rec.completed_at)}
              title={rec.match_label}
            >
              {#snippet trailing()}
                <StatusPill tone={rec.checked_count === rec.total_count ? 'success' : 'neutral'} size="sm">
                  {rec.checked_count} / {rec.total_count}
                </StatusPill>
              {/snippet}
            </SegmentedRow>
          {/each}
        </SegmentedList>
      </section>
    {/if}

  <!-- PIT ISSUES -->
  {:else}
    <FilterBar
      options={issueFilterOptions}
      bind:value={issueFilter}
      bind:search={issueSearch}
      showSearch
      searchPlaceholder="Search mechanical, electrical, software, or match tag"
    />

    {#if filteredIssues.length === 0}
      <EmptyState
        title="No pit issues in this view"
        description="Log mechanical checks, sensor glitches, or match-day repairs so the whole pit crew stays aligned."
        icon={CheckCircle2}
      >
        {#snippet action()}
          <button type="button" class="btn btn-tonal" onclick={openNewIssue}>
            <Plus size={16} />
            <span>Log pit issue</span>
          </button>
        {/snippet}
      </EmptyState>
    {:else}
      <SegmentedList ariaLabel="Pit issues list">
        {#each filteredIssues as issue (issue.id)}
          {@const stMeta = issueStatusMeta(issue.status)}
          <SegmentedRow
            meta={`${issue.category}${issue.match_tag ? ` · ${issue.match_tag}` : ''} · ${formatDateTime(issue.created_at)}`}
            title={issue.title}
            subtitle={issue.details}
            interactive
            onclick={() => openEditIssue(issue)}
          >
            {#snippet trailing()}
              <div role="presentation" class="flex items-center gap-2" onclick={(e) => e.stopPropagation()}>
                <StatusPill tone={priorityTone(issue.priority)} size="sm">{issue.priority}</StatusPill>
                <StatusPill tone={stMeta.tone} size="sm">{stMeta.label}</StatusPill>
                <button
                  type="button"
                  class="btn btn-tonal"
                  onclick={() => cycleIssueStatus(issue)}
                >
                  {issue.status === 'open' ? 'Start' : issue.status === 'in_progress' ? 'Mark fixed' : 'Reopen'}
                </button>
                <button
                  type="button"
                  class="btn btn-secondary"
                  onclick={() => appStore.deleteIssue(issue.id)}
                  title="Delete issue"
                  aria-label="Delete issue"
                >
                  <Trash2 size={14} />
                </button>
              </div>
            {/snippet}
          </SegmentedRow>
        {/each}
      </SegmentedList>
    {/if}
  {/if}
</div>

<!-- Add / Edit Battery Modal -->
<M3Modal
  bind:open={batModalOpen}
  title={batEditingId ? `Edit battery ${batLabel}` : 'Add battery'}
  onclose={() => (batModalOpen = false)}
>
  <form class="space-y-4" onsubmit={submitBattery}>
    <div class="grid gap-3 sm:grid-cols-2">
      <M3Input label="Battery label" bind:value={batLabel} required placeholder="B07" />
      <M3Select label="Status" bind:value={batStatus} options={batteryStatusOptions} />
    </div>

    {#if batStatus === 'charging'}
      <M3Input label="Charger slot" bind:value={batChargerSlot} placeholder="Charger #2" />
    {/if}

    <div class="grid gap-3 sm:grid-cols-2">
      <M3Input label="Internal resistance (mΩ)" type="number" step="0.1" bind:value={batRint} placeholder="14.5" />
      <M3Input label="Resting voltage (V)" type="number" step="0.01" bind:value={batVoltage} placeholder="12.85" />
    </div>

    <M3Input label="Notes" bind:value={batNotes} placeholder="2026 competition pack, new Andersons" />

    <div class="flex items-center justify-between pt-2">
      {#if batEditingId}
        <button
          type="button"
          class="btn btn-danger"
          onclick={async () => {
            await appStore.deleteBattery(batEditingId);
            batModalOpen = false;
          }}
        >
          <Trash2 size={15} />
          <span>Delete</span>
        </button>
      {:else}
        <span></span>
      {/if}
      <div class="flex items-center gap-2">
        <button type="button" class="btn btn-text" onclick={() => (batModalOpen = false)}>Cancel</button>
        <button type="submit" class="btn btn-filled">Save battery</button>
      </div>
    </div>
  </form>
</M3Modal>

<!-- Reset Checklist Modal -->
<M3Modal
  bind:open={resetModalOpen}
  title="Start new match turnaround?"
  description="Archives the current checklist progress and resets all checkboxes for the upcoming match."
  onclose={() => (resetModalOpen = false)}
>
  <form class="space-y-4" onsubmit={confirmResetChecklist}>
    <M3Input
      label="Upcoming match label"
      bind:value={nextMatchInput}
      placeholder="Qualification 24"
      helper="Optional label shown on the checklist header and Pit TV"
    />
    <div class="flex items-center justify-end gap-2 pt-2">
      <button type="button" class="btn btn-text" onclick={() => (resetModalOpen = false)}>Cancel</button>
      <button type="submit" class="btn btn-filled">
        <RotateCcw size={16} />
        <span>Reset checklist</span>
      </button>
    </div>
  </form>
</M3Modal>

<!-- Checklist Template Editor Drawer -->
<M3Drawer
  bind:open={templateDrawerOpen}
  title="Edit turnaround checklist template"
  description="Customize items checked between matches. Changes sync across all pit devices."
  onclose={() => (templateDrawerOpen = false)}
>
  <div class="space-y-3">
    {#each draftTemplate as item, idx (idx)}
      <Card variant="recessed" padding="sm" class="space-y-2">
        <div class="grid gap-2 sm:grid-cols-12 items-center">
          <div class="sm:col-span-4">
            <M3Input compact label="Category" bind:value={item.category} placeholder="Mechanical" />
          </div>
          <div class="sm:col-span-7">
            <M3Input compact label="Checklist item" bind:value={item.title} placeholder="Inspect bumpers" />
          </div>
          <div class="sm:col-span-1 flex justify-end pt-4">
            <button
              type="button"
              class="btn btn-secondary"
              onclick={() => removeDraftItem(idx)}
              title="Remove item"
              aria-label="Remove item"
            >
              <Trash2 size={14} />
            </button>
          </div>
        </div>
      </Card>
    {/each}
    <button type="button" class="btn btn-surface w-full" onclick={addDraftItem}>
      <Plus size={16} />
      <span>Add checklist item</span>
    </button>
  </div>

  {#snippet footer()}
    <div class="flex items-center justify-end gap-2 w-full">
      <button type="button" class="btn btn-text" onclick={() => (templateDrawerOpen = false)}>Cancel</button>
      <button type="button" class="btn btn-filled" onclick={saveDraftTemplate}>Save template</button>
    </div>
  {/snippet}
</M3Drawer>

<!-- Add / Edit Pit Issue Modal -->
<M3Modal
  bind:open={issueModalOpen}
  title={issueEditingId ? 'Edit pit issue' : 'Log pit issue'}
  onclose={() => (issueModalOpen = false)}
>
  <form class="space-y-4" onsubmit={submitIssue}>
    <M3Input label="Summary" bind:value={issueTitle} required placeholder="Right front swerve module clicking" />
    <div class="grid gap-3 sm:grid-cols-3">
      <M3Select label="Category" bind:value={issueCategory} options={issueCategoryOptions} />
      <M3Select label="Priority" bind:value={issuePriority} options={issuePriorityOptions} />
      <M3Select label="Status" bind:value={issueStatus} options={issueStatusOptions} />
    </div>
    <M3Input label="Match tag" bind:value={issueMatchTag} placeholder="Q14" />
    <M3Textarea label="Details & repair notes" bind:value={issueDetails} rows={3} placeholder="Observed during teleop…" />

    <div class="flex items-center justify-end gap-2 pt-2">
      <button type="button" class="btn btn-text" onclick={() => (issueModalOpen = false)}>Cancel</button>
      <button type="submit" class="btn btn-filled">Save issue</button>
    </div>
  </form>
</M3Modal>
