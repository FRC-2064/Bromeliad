<script lang="ts">
  import {
    Banner,
    Card,
    EmptyState,
    LandscapeBand,
    MetricTile,
    ProgressTile,
    ProportionBar,
    RingGauge,
    SectionHeader,
    SegmentedList,
    SegmentedRow,
    SegmentedToggle,
    StatusPill,
    StatusTile,
    type ProportionSegment,
    type SegmentedOption,
    type StatusTone,
  } from '@frc2064/ui';
  import {
    ArrowDownToLine,
    ArrowLeftRight,
    Bell,
    Camera,
    ClipboardCheck,
    Cpu,
    Download,
    FileText,
    Film,
    HardDrive,
    Radio,
    RefreshCw,
    Server,
    Tv,
    Wrench,
    X,
  } from 'lucide-svelte';
  import { api } from '../lib/api';
  import {
    cleanCameraName,
    formatBytes,
    formatCountdown,
    formatDateTime,
    formatDuration,
    formatElapsed,
    formatRate,
    formatTimeOnly,
    friendlyMatchTitle,
    isSessionSynced,
    matchSessionForPitMatch,
  } from '../lib/format';
  import { appStore } from '../lib/store.svelte';
  import type { RecordingMode, TransferJob } from '../lib/types';

  interface Props {
    onnavigate: (path: string) => void;
  }

  let { onnavigate }: Props = $props();

  const modeOptions: SegmentedOption[] = [
    { value: 'auto', label: 'Auto' },
    { value: 'force', label: 'Force' },
    { value: 'off', label: 'Off' },
  ];

  const ev = $derived(appStore.eventData);
  const nextMatch = $derived(ev?.next_match ?? null);
  const teamStr = $derived(String(ev?.team_number || appStore.pitConfig?.team_number || 2064));

  const diskUsedBytes = $derived.by(() => {
    const d = appStore.service?.disk;
    if (!d || d.total_bytes <= 0) return 0;
    return Math.max(0, d.total_bytes - d.available_bytes);
  });

  const diskTotalBytes = $derived(appStore.service?.disk?.total_bytes ?? 0);

  const diskPercent = $derived.by(() => {
    if (!diskTotalBytes) return 0;
    return Math.min(100, Math.round((diskUsedBytes / diskTotalBytes) * 100));
  });

  const diskTone = $derived.by(() => {
    const d = appStore.service?.disk;
    if (!d) return 'info' as const;
    if (!d.mounted || !d.reserve_sufficient) return 'error' as const;
    if (diskPercent >= 85) return 'warning' as const;
    return 'teal' as const;
  });

  const cameraList = $derived(
    Object.values(appStore.service?.cameras ?? {}).sort((a, b) =>
      a.display_name.localeCompare(b.display_name),
    ),
  );

  const recentSessions = $derived(appStore.sessions.slice(0, 4));
  const scheduleMatches = $derived((ev?.matches ?? []).slice(0, 8));

  const winProbSegments = $derived.by<ProportionSegment[]>(() => {
    if (!nextMatch || nextMatch.red_win_prob == null) return [];
    const redPct = Math.round(nextMatch.red_win_prob * 100);
    const bluePct = Math.max(0, 100 - redPct);
    return [
      {
        id: 'red',
        label: 'Red',
        value: redPct,
        color: 'var(--color-error)',
        note: nextMatch.pred_red_score ? `~${Math.round(nextMatch.pred_red_score)} pts` : undefined,
      },
      {
        id: 'blue',
        label: 'Blue',
        value: bluePct,
        color: 'var(--color-primary)',
        note: nextMatch.pred_blue_score ? `~${Math.round(nextMatch.pred_blue_score)} pts` : undefined,
      },
    ];
  });

  const headerStat = $derived.by(() => {
    const parts: string[] = [];
    if (ev?.event_name) {
      parts.push(ev.event_name);
    } else if (ev?.event_key) {
      parts.push(`Event ${ev.event_key}`);
    } else if (appStore.isPitMode && appStore.syncState?.dest_dir) {
      parts.push(`Pit storage: ${appStore.syncState.dest_dir}`);
    } else if (appStore.info?.instance_name) {
      parts.push(`Coprocessor: ${appStore.info.instance_name}`);
    }
    if (ev?.now_queuing) {
      parts.push(`Now queuing: ${ev.now_queuing}`);
    }
    if (appStore.service?.recording) {
      parts.push(`Recording ${appStore.service.active_cameras} camera${appStore.service.active_cameras === 1 ? '' : 's'}`);
    } else if (appStore.coprocessorReachable) {
      parts.push(`Robot ${appStore.service?.session_state ?? 'idle'}`);
    } else {
      parts.push('Robot untethered');
    }
    return parts.join(' · ');
  });

  const fmsStatusText = $derived.by(() => {
    const svc = appStore.service;
    if (!svc || !appStore.coprocessorReachable) return 'Offline';
    if (svc.control?.state === 'known-current') {
      const m = svc.metadata;
      if (m?.match_number > 0) return `Match ${m.match_number}`;
      return 'Connected';
    }
    return 'Waiting';
  });

  function cameraStateTone(state: string, health: string): StatusTone {
    if (state === 'recording' && health === 'progressing') return 'success';
    if (state === 'starting' || health === 'pending-first-packet') return 'info';
    if (state === 'backoff' || health === 'stalled') return 'warning';
    if (state === 'blocked' || health === 'failed') return 'error';
    return 'neutral';
  }

  function queueTone(status?: string): StatusTone {
    const lower = (status ?? '').toLowerCase();
    if (lower === 'on deck' || lower === 'on field') return 'error';
    if (lower === 'now queuing') return 'warning';
    if (lower === 'queuing soon') return 'info';
    return 'neutral';
  }

  function jobTone(state: TransferJob['state']): StatusTone {
    switch (state) {
      case 'running':
        return 'info';
      case 'queued':
        return 'neutral';
      case 'completed':
        return 'success';
      case 'failed':
        return 'error';
      case 'cancelled':
        return 'warning';
    }
  }

  function jobPercent(j: TransferJob): number {
    if (j.bytes_total > 0) return Math.min(100, Math.round((j.bytes_done / j.bytes_total) * 100));
    if (j.files_total > 0) return Math.min(100, Math.round((j.files_done / j.files_total) * 100));
    return j.state === 'completed' ? 100 : 0;
  }

  function handleModeChange(val: string) {
    if (val === 'auto' || val === 'force' || val === 'off') {
      void appStore.setRecordingMode(val as RecordingMode);
    }
  }
</script>

<div class="space-y-6">
  <LandscapeBand
    title={appStore.isPitMode ? 'Pit dashboard' : 'Robot recorder'}
    description={headerStat}
    variant="bromeliad"
  >
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        class="btn btn-tonal"
        onclick={() => appStore.refreshAll()}
        disabled={appStore.refreshing}
        title="Refresh status, competition schedule, footage, and logs"
      >
        <RefreshCw size={16} class={appStore.refreshing ? 'animate-spin' : ''} />
        <span>Refresh</span>
      </button>

      {#if appStore.isPitMode}
        <button
          type="button"
          class="btn btn-filled"
          onclick={() => appStore.syncAllNew()}
          disabled={appStore.activeJobs.length > 0 && appStore.activeJobs.some((j) => j.kind === 'sync-all')}
        >
          <ArrowDownToLine size={18} />
          <span>Sync all new</span>
        </button>
      {:else if appStore.sessions.length > 0}
        <a class="btn btn-filled" href={api.sessionArchiveUrl(appStore.sessions[0].session_id)}>
          <Download size={18} />
          <span>Download latest</span>
        </a>
      {/if}
    </div>
  </LandscapeBand>

  <!-- Urgent Queue Alert -->
  {#if appStore.isPitMode && appStore.isOurMatchQueuing && nextMatch}
    <Banner
      tone={nextMatch.queue_status?.toLowerCase() === 'on deck' ? 'error' : 'warning'}
      title={`${nextMatch.label} — ${nextMatch.queue_status}`}
    >
      Team <strong class="type-num">{teamStr}</strong> is on the
      <strong>{nextMatch.our_alliance ? nextMatch.our_alliance.toUpperCase() : ''}</strong> alliance.
      Battery on robot: <strong>{appStore.onRobotBattery?.label ?? 'None'}</strong> · Turnaround checklist:
      <span class="type-num">{appStore.checklistSummary.done}/{appStore.checklistSummary.total}</span>.
      {#snippet action()}
        <button type="button" class="btn btn-tonal" onclick={() => onnavigate('/pit')}>
          Check turnaround
        </button>
      {/snippet}
    </Banner>
  {/if}

  {#if appStore.service && !appStore.service.disk.reserve_sufficient}
    <Banner tone="error" title="Coprocessor storage reserve reached">
      Recording is paused because free space dropped below the safety reserve
      (<span class="type-num">{formatBytes(appStore.service.disk.reserve_bytes)}</span>).
      Sync and clean up old footage to resume recording.
      {#snippet action()}
        <button type="button" class="btn btn-filled" onclick={() => onnavigate('/footage')}>
          Manage footage
        </button>
      {/snippet}
    </Banner>
  {/if}

  <!-- PIT MODE: Next Match & Pit Readiness Bento -->
  {#if appStore.isPitMode}
    <div class="grid gap-3 lg:grid-cols-12">
      <!-- Next Match Card -->
      <Card padding="lg" class="lg:col-span-7 flex flex-col justify-between gap-4">
        {#if nextMatch}
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="space-y-1">
              <div class="flex flex-wrap items-center gap-2">
                <StatusPill tone={nextMatch.our_alliance === 'red' ? 'error' : 'info'} size="sm">
                  {nextMatch.our_alliance === 'red' ? 'Red alliance' : 'Blue alliance'}
                </StatusPill>
                {#if nextMatch.queue_status}
                  <StatusPill tone={queueTone(nextMatch.queue_status)} size="sm" icon={Bell}>
                    {nextMatch.queue_status}
                  </StatusPill>
                {/if}
                {#if ev?.from_cache}
                  <StatusPill tone="neutral" size="sm">Offline cache</StatusPill>
                {/if}
              </div>
              <h2 class="type-display type-num" style="color: var(--color-on-surface)">
                {nextMatch.label}
              </h2>
            </div>

            <div class="text-right">
              <p class="type-metric type-num" style="color: var(--color-primary)">
                {formatCountdown(nextMatch.predicted_time || nextMatch.scheduled_time, appStore.nowMs)}
              </p>
              <p class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
                {#if nextMatch.est_queue_time}
                  Queue {formatTimeOnly(nextMatch.est_queue_time)} ·
                {/if}
                Start {formatTimeOnly(nextMatch.predicted_time || nextMatch.scheduled_time)}
              </p>
            </div>
          </div>

          <div class="grid gap-2.5 sm:grid-cols-2">
            <Card variant="recessed" padding="sm" class="space-y-1.5">
              <span class="type-label-sm" style="color: var(--color-on-surface-variant)">Red alliance</span>
              <div class="flex flex-wrap gap-1.5">
                {#each nextMatch.red_teams as t (t)}
                  <StatusPill tone={t === teamStr ? 'error' : 'neutral-canvas'} size="sm">
                    <span class="type-num">{t}</span>
                  </StatusPill>
                {/each}
              </div>
            </Card>
            <Card variant="recessed" padding="sm" class="space-y-1.5">
              <span class="type-label-sm" style="color: var(--color-on-surface-variant)">Blue alliance</span>
              <div class="flex flex-wrap gap-1.5">
                {#each nextMatch.blue_teams as t (t)}
                  <StatusPill tone={t === teamStr ? 'primary' : 'neutral-canvas'} size="sm">
                    <span class="type-num">{t}</span>
                  </StatusPill>
                {/each}
              </div>
            </Card>
          </div>

          {#if winProbSegments.length > 0}
            <ProportionBar segments={winProbSegments} height={10} showLegend />
          {/if}
        {:else}
          <div class="space-y-2">
            <h2 class="type-headline">Competition schedule &amp; live queueing</h2>
            <p class="type-body" style="color: var(--color-on-surface-variant)">
              {ev?.event_key
                ? `No upcoming matches found yet for ${ev.event_key}. Add your TBA or FRC Nexus API key in Settings, or refresh once the schedule posts.`
                : 'Add your FRC event key and optional TBA / Nexus API keys in Settings to show live match countdowns, Nexus queueing alerts, rankings, and Statbotics EPA.'}
            </p>
            <div class="flex flex-wrap gap-2 pt-1">
              <button type="button" class="btn btn-tonal" onclick={() => onnavigate('/settings')}>
                Configure event &amp; API keys
              </button>
              {#if ev?.event_key}
                <button
                  type="button"
                  class="btn btn-secondary"
                  disabled={appStore.eventRefreshing}
                  onclick={() => appStore.refreshEventFeed()}
                >
                  Refresh schedule
                </button>
              {/if}
            </div>
          </div>
        {/if}
      </Card>

      <!-- Pit Operations Summary (Rank + Checklist + Battery) -->
      <div class="lg:col-span-5 grid gap-3 sm:grid-cols-2">
        <MetricTile
          label="Event standing"
          value={ev?.rank ? `#${ev.rank}` : '—'}
          unit={ev?.total_teams ? `/ ${ev.total_teams}` : ''}
          note={ev?.rank ? `${ev.wins}-${ev.losses}-${ev.ties}${ev.ranking_score ? ` · ${ev.ranking_score.toFixed(2)} RP` : ''}` : 'No qual rank yet'}
          status={ev?.team_epa ? `EPA ${ev.team_epa.toFixed(1)}` : undefined}
          statusTone="violet"
        />

        <MetricTile
          label="Battery on robot"
          value={appStore.onRobotBattery?.label ?? 'None'}
          note={appStore.nextRecommendedBattery
            ? `${appStore.readyBatteryCount} ready · Next: ${appStore.nextRecommendedBattery.label}`
            : `${appStore.readyBatteryCount} ready in cart`}
          status={appStore.onRobotBattery
            ? formatElapsed(appStore.onRobotBattery.state_changed_at, appStore.nowMs)
            : 'Swap in'}
          statusTone={appStore.onRobotBattery ? 'primary' : 'warning'}
          interactive
          onclick={() => onnavigate('/pit')}
        />

        <ProgressTile
          class="sm:col-span-2"
          label={appStore.pitState?.turnaround_match
            ? `Turnaround · ${appStore.pitState.turnaround_match}`
            : 'Match turnaround checklist'}
          value={`${appStore.checklistSummary.done} / ${appStore.checklistSummary.total}`}
          subtitle={appStore.checklistSummary.percent === 100
            ? 'All checks complete — ready to queue'
            : `${appStore.checklistSummary.total - appStore.checklistSummary.done} remaining · auto-tracks footage & logs`}
          percent={appStore.checklistSummary.percent}
          tone={appStore.checklistSummary.percent === 100 ? 'teal' : 'blue'}
          icon={ClipboardCheck}
          interactive
          onclick={() => onnavigate('/pit')}
        />
      </div>
    </div>
  {/if}

  <!-- High-Priority Pit Issues & Nexus Announcements -->
  {#if appStore.isPitMode && (appStore.highPriorityOpenIssues.length > 0 || (ev?.announcements?.length ?? 0) > 0)}
    <div class="grid gap-3 md:grid-cols-2">
      {#if appStore.highPriorityOpenIssues.length > 0}
        <section class="space-y-2.5">
          <SectionHeader
            title="High-priority pit issues"
            actionLabel="All issues"
            onaction={() => onnavigate('/pit')}
          />
          <SegmentedList ariaLabel="High-priority pit issues">
            {#each appStore.highPriorityOpenIssues.slice(0, 3) as iss (iss.id)}
              <SegmentedRow
                title={iss.title}
                meta={`${iss.category}${iss.match_tag ? ` · ${iss.match_tag}` : ''}`}
                interactive
                onclick={() => onnavigate('/pit')}
              >
                {#snippet trailing()}
                  <StatusPill tone="error" size="sm">High</StatusPill>
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </section>
      {/if}

      {#if (ev?.announcements?.length ?? 0) > 0}
        <section class="space-y-2.5">
          <SectionHeader title="Pit admin announcements" subtitle="Live from FRC Nexus" />
          <SegmentedList ariaLabel="Pit admin announcements">
            {#each (ev?.announcements ?? []).slice(0, 3) as ann (ann.id)}
              <SegmentedRow title={ann.text} meta={formatDateTime(ann.posted_time)} />
            {/each}
          </SegmentedList>
        </section>
      {/if}
    </div>
  {/if}

  <!-- Robot Footage, Logs & Hardware Health Bento -->
  <div class="grid gap-3 lg:grid-cols-12">
    <Card class="lg:col-span-4 flex flex-col items-center justify-center gap-3">
      <RingGauge
        value={diskUsedBytes}
        max={diskTotalBytes || 1}
        label="Coprocessor disk"
        displayValue={appStore.coprocessorReachable ? `${diskPercent}%` : '—'}
        sublabel={appStore.coprocessorReachable
          ? `${formatBytes(appStore.service?.disk.available_bytes)} free`
          : 'Tether robot'}
        tone={diskTone}
      />
      {#if appStore.coprocessorReachable && appStore.service}
        <SegmentedToggle
          options={modeOptions}
          value={appStore.service.mode}
          onchange={handleModeChange}
          ariaLabel="Recorder operating mode"
        />
      {/if}
    </Card>

    <div class="lg:col-span-8 grid gap-3 sm:grid-cols-2">
      <MetricTile
        label={appStore.isPitMode ? 'Unsynced footage' : 'Recorded sessions'}
        value={appStore.isPitMode ? appStore.unsyncedSessions.length : appStore.sessions.length}
        unit={appStore.isPitMode ? 'sessions' : 'total'}
        note={appStore.isPitMode
          ? `${formatBytes(appStore.unsyncedSessionBytes)} waiting to transfer`
          : `${formatBytes(appStore.sessions.reduce((a, s) => a + s.total_bytes, 0))} on robot`}
        status={appStore.isPitMode
          ? appStore.unsyncedSessions.length === 0
            ? 'All synced'
            : 'Ready to pull'
          : appStore.service?.recording
            ? 'Recording'
            : 'Standby'}
        statusTone={appStore.isPitMode
          ? appStore.unsyncedSessions.length === 0
            ? 'success'
            : 'info'
          : appStore.service?.recording
            ? 'success'
            : 'neutral'}
        interactive
        onclick={() => onnavigate('/footage')}
      />

      <MetricTile
        label="Robot logs"
        value={appStore.roborioLogs.length + appStore.bromeliadLogs.length}
        unit="files"
        note={appStore.roborioReachable
          ? `${appStore.roborioLogs.length} roboRIO (${formatBytes(appStore.totalRoboRIOBytes)}) · ${appStore.bromeliadLogs.length} Bromeliad`
          : `roboRIO offline · ${appStore.bromeliadLogs.length} Bromeliad logs`}
        status={appStore.isPitMode && appStore.roborioReachable
          ? appStore.unsyncedRoboRIOLogs.length === 0
            ? 'All synced'
            : `${appStore.unsyncedRoboRIOLogs.length} new`
          : appStore.roborioReachable
            ? 'SFTP ready'
            : 'roboRIO offline'}
        statusTone={appStore.roborioReachable
          ? appStore.isPitMode && appStore.unsyncedRoboRIOLogs.length > 0
            ? 'info'
            : 'success'
          : 'warning'}
        interactive
        onclick={() => onnavigate('/logs')}
      />

      <div class="sm:col-span-2 grid grid-cols-2 sm:grid-cols-4 gap-2.5">
        <StatusTile
          title="Coprocessor"
          status={appStore.coprocessorReachable ? 'Online' : 'Offline'}
          statusTone={appStore.coprocessorReachable ? 'success' : 'muted'}
          icon={Server}
          onclick={() => onnavigate('/settings')}
        />
        <StatusTile
          title="NetworkTables"
          status={fmsStatusText}
          statusTone={appStore.service?.control?.state === 'known-current' ? 'success' : 'warning'}
          icon={Radio}
        />
        <StatusTile
          title="roboRIO SFTP"
          status={appStore.roborioReachable ? 'Connected' : 'Offline'}
          statusTone={appStore.roborioReachable ? 'success' : 'warning'}
          icon={Cpu}
          onclick={() => onnavigate('/logs')}
        />
        <StatusTile
          title={appStore.isPitMode ? 'Pit PC disk' : 'FFmpeg'}
          status={appStore.isPitMode
            ? `${formatBytes(appStore.syncState?.disk_available_bytes)} free`
            : appStore.info?.ffmpeg_available
              ? 'Ready'
              : 'Missing'}
          statusTone={appStore.isPitMode ? 'primary' : appStore.info?.ffmpeg_available ? 'success' : 'error'}
          icon={HardDrive}
          onclick={() => onnavigate('/settings')}
        />
      </div>
    </div>
  </div>

  <!-- Active Transfer Queue -->
  {#if appStore.isPitMode && appStore.jobs.length > 0}
    <section class="space-y-3">
      <SectionHeader
        title="Transfer queue"
        subtitle={`${appStore.activeJobs.length} active · saving to ${appStore.syncState?.dest_dir ?? ''}`}
      />
      <div class="space-y-3">
        {#each appStore.activeJobs as job (job.id)}
          <div class="grid gap-3 md:grid-cols-12 items-stretch">
            <ProgressTile
              class="md:col-span-9"
              label={job.title}
              value={`${job.files_done} / ${job.files_total || '?'} files · ${formatBytes(job.bytes_done)}`}
              subtitle={job.current_file
                ? `${job.current_file} · ${formatRate(job.bytes_per_sec)}`
                : job.state === 'queued'
                  ? 'Waiting in queue'
                  : formatRate(job.bytes_per_sec)}
              percent={jobPercent(job)}
              tone={job.kind === 'transcode-mp4' ? 'violet' : 'teal'}
              icon={job.kind === 'roborio-logs' ? FileText : Film}
            />
            <Card class="md:col-span-3 flex items-center justify-between gap-2">
              <StatusPill tone={jobTone(job.state)} size="sm">{job.state}</StatusPill>
              <button
                type="button"
                class="btn btn-secondary"
                onclick={() => appStore.cancelJob(job.id)}
                title="Cancel transfer"
              >
                <X size={16} />
                <span>Cancel</span>
              </button>
            </Card>
          </div>
        {/each}
      </div>
    </section>
  {/if}

  <!-- Match Schedule with Linked Bromeliad Footage (Pit mode) -->
  {#if appStore.isPitMode && scheduleMatches.length > 0}
    <section class="space-y-3">
      <SectionHeader
        title="Match schedule"
        subtitle={ev?.from_cache ? 'Showing offline cached schedule' : 'Live schedule linked with Bromeliad footage'}
        actionLabel="Refresh"
        onaction={() => appStore.refreshEventFeed()}
      />
      <SegmentedList ariaLabel="Team match schedule">
        {#each scheduleMatches as m (m.key)}
          {@const linkedSess = matchSessionForPitMatch(m, appStore.sessions)}
          {@const synced = linkedSess ? isSessionSynced(linkedSess, appStore.syncState) : false}
          <SegmentedRow
            meta={`Red: ${m.red_teams.join(', ')} · Blue: ${m.blue_teams.join(', ')}`}
            title={m.label}
            subtitle={m.played
              ? `Final score: Red ${m.red_score} – Blue ${m.blue_score}`
              : `Est. ${formatTimeOnly(m.predicted_time || m.scheduled_time)}`}
          >
            {#snippet trailing()}
              <div class="flex flex-wrap items-center justify-end gap-2">
                <StatusPill tone={m.our_alliance === 'red' ? 'error' : 'info'} size="sm">
                  {m.our_alliance === 'red' ? 'Red' : 'Blue'}
                </StatusPill>
                {#if m.played}
                  <StatusPill
                    tone={m.outcome === 'win' ? 'success' : m.outcome === 'loss' ? 'error' : 'neutral'}
                    size="sm"
                  >
                    {m.outcome ? `${m.outcome.toUpperCase()} ${m.red_score}-${m.blue_score}` : `${m.red_score}-${m.blue_score}`}
                  </StatusPill>
                {:else if m.queue_status}
                  <StatusPill tone={queueTone(m.queue_status)} size="sm">{m.queue_status}</StatusPill>
                {:else}
                  <span class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
                    {formatCountdown(m.predicted_time || m.scheduled_time, appStore.nowMs)}
                  </span>
                {/if}
                {#if linkedSess}
                  <button
                    type="button"
                    class="btn btn-tonal"
                    onclick={() => (synced ? onnavigate('/footage') : appStore.syncSessions([linkedSess.session_id]))}
                  >
                    <Film size={14} />
                    <span>{synced ? 'Synced' : 'Sync video'}</span>
                  </button>
                {/if}
              </div>
            {/snippet}
          </SegmentedRow>
        {/each}
      </SegmentedList>
    </section>
  {/if}

  <!-- Live Cameras & Recent Footage -->
  <div class="grid gap-6 lg:grid-cols-2">
    <section class="space-y-3">
      <SectionHeader
        title="Discovered cameras"
        subtitle={appStore.service?.desired_reason || 'Waiting for CameraServer streams'}
      />
      {#if cameraList.length === 0}
        <EmptyState
          title="No cameras discovered"
          description="When the robot publishes streams under /CameraPublisher, live capture health appears here."
          icon={Camera}
        />
      {:else}
        <SegmentedList ariaLabel="Discovered cameras">
          {#each cameraList as cam (cam.camera_id)}
            <SegmentedRow
              meta={cam.selected_url || 'No stream URL selected'}
              title={cleanCameraName(cam.display_name)}
              subtitle={cam.last_error
                ? `Last error: ${cam.last_error}`
                : `Attempt #${cam.attempt_id} · ${cam.total_segments} seg${cam.total_segments === 1 ? '' : 's'}`}
            >
              {#snippet trailing()}
                <div class="flex items-center gap-2.5">
                  <span class="type-title type-num">{formatBytes(cam.total_bytes)}</span>
                  <StatusPill tone={cameraStateTone(cam.state, cam.health)} size="sm">
                    {cam.state === 'recording' ? cam.health : cam.state}
                  </StatusPill>
                </div>
              {/snippet}
            </SegmentedRow>
          {/each}
        </SegmentedList>
      {/if}
    </section>

    <section class="space-y-3">
      <SectionHeader
        title="Recent footage sessions"
        subtitle="Newest recordings on the coprocessor"
        actionLabel="All footage"
        onaction={() => onnavigate('/footage')}
      />
      {#if recentSessions.length === 0}
        <EmptyState
          title="No recorded sessions"
          description="Recorded matches and practice runs on the robot appear here for quick sync."
          icon={Film}
        />
      {:else}
        <SegmentedList ariaLabel="Recent footage sessions">
          {#each recentSessions as sess (sess.session_id)}
            {@const synced = isSessionSynced(sess, appStore.syncState)}
            <SegmentedRow
              meta={`${formatDateTime(sess.started_at)} · ${sess.camera_count} cam · ${formatDuration(sess.duration_seconds)}`}
              title={friendlyMatchTitle(sess)}
              subtitle={sess.session_id}
              interactive
              onclick={() => onnavigate('/footage')}
            >
              {#snippet trailing()}
                <div class="flex items-center gap-2">
                  <span class="type-title type-num">{formatBytes(sess.total_bytes)}</span>
                  {#if appStore.isPitMode && !sess.active}
                    <button
                      type="button"
                      class="btn btn-tonal"
                      onclick={(e) => {
                        e.stopPropagation();
                        void appStore.syncSessions([sess.session_id]);
                      }}
                    >
                      <ArrowDownToLine size={14} />
                      <span>{synced ? 'Synced' : 'Sync'}</span>
                    </button>
                  {/if}
                </div>
              {/snippet}
            </SegmentedRow>
          {/each}
        </SegmentedList>
      {/if}
    </section>
  </div>
</div>
