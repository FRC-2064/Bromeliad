<script lang="ts">
  import { onMount } from 'svelte';
  import {
    Banner,
    Card,
    MetricTile,
    ProportionBar,
    RingGauge,
    SectionHeader,
    SegmentedList,
    SegmentedRow,
    StatusPill,
    type ProportionSegment,
    type StatusTone,
  } from '@frc2064/ui';
  import {
    AlertTriangle,
    ArrowLeft,
    BatteryFull,
    Bell,
    Maximize2,
    Minimize2,
    Radio,
    Server,
  } from 'lucide-svelte';
  import {
    formatCountdown,
    formatElapsed,
    formatTimeOnly,
    matchSessionForPitMatch,
    isSessionSynced,
  } from '../lib/format';
  import { appStore } from '../lib/store.svelte';

  interface Props {
    onexit: () => void;
  }

  let { onexit }: Props = $props();

  let isFullscreen = $state(false);

  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !document.fullscreenElement) {
        onexit();
      }
    };
    const onFsChange = () => {
      isFullscreen = !!document.fullscreenElement;
    };
    window.addEventListener('keydown', onKey);
    document.addEventListener('fullscreenchange', onFsChange);
    return () => {
      window.removeEventListener('keydown', onKey);
      document.removeEventListener('fullscreenchange', onFsChange);
    };
  });

  function toggleFullscreen() {
    if (!document.fullscreenElement) {
      void document.documentElement.requestFullscreen?.();
    } else {
      void document.exitFullscreen?.();
    }
  }

  const ev = $derived(appStore.eventData);
  const nextMatch = $derived(ev?.next_match ?? null);
  const teamStr = $derived(String(ev?.team_number || appStore.pitConfig?.team_number || 2064));

  const upcomingMatches = $derived(
    (ev?.matches ?? []).filter((m) => !m.played).slice(0, 5),
  );

  const recentPlayed = $derived(
    (ev?.matches ?? []).filter((m) => m.played).slice(-3).reverse(),
  );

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

  function queueTone(status?: string): StatusTone {
    const lower = (status ?? '').toLowerCase();
    if (lower === 'on deck' || lower === 'on field') return 'error';
    if (lower === 'now queuing') return 'warning';
    if (lower === 'queuing soon') return 'info';
    return 'neutral';
  }
</script>

<div class="min-h-screen px-5 py-5 sm:px-8 sm:py-6 space-y-5" style="background: var(--color-surface)">
  <!-- Wallboard Top Bar -->
  <header class="flex flex-wrap items-center justify-between gap-4">
    <div class="flex items-center gap-3">
      <span class="brand-mark">{teamStr}</span>
      <div>
        <h1 class="type-headline" style="color: var(--color-on-surface)">
          {ev?.event_name || (ev?.event_key ? `Event ${ev.event_key}` : 'Team 2064 Pit Display')}
        </h1>
        <p class="type-body-sm" style="color: var(--color-on-surface-variant)">
          {#if ev?.now_queuing}
            Now queuing: <strong style="color: var(--color-on-surface)">{ev.now_queuing}</strong>
          {:else}
            Live pit wallboard
          {/if}
          {#if ev?.from_cache}
            · Offline cache
          {/if}
        </p>
      </div>
    </div>

    <div class="flex items-center gap-3">
      <span class="type-headline type-num" style="color: var(--color-on-surface)">
        {formatTimeOnly(new Date(appStore.nowMs).toISOString())}
      </span>
      <button
        type="button"
        class="btn btn-tonal"
        onclick={toggleFullscreen}
        title={isFullscreen ? 'Exit fullscreen' : 'Enter fullscreen'}
      >
        {#if isFullscreen}
          <Minimize2 size={16} />
        {:else}
          <Maximize2 size={16} />
        {/if}
        <span>{isFullscreen ? 'Windowed' : 'Fullscreen'}</span>
      </button>
      <button type="button" class="btn btn-secondary" onclick={onexit}>
        <ArrowLeft size={16} />
        <span>Exit Pit TV</span>
      </button>
    </div>
  </header>

  <!-- Urgent Queue Alert Banner -->
  {#if appStore.isOurMatchQueuing && nextMatch}
    <Banner
      tone={nextMatch.queue_status?.toLowerCase() === 'on deck' ? 'error' : 'warning'}
      title={`${nextMatch.label} — ${nextMatch.queue_status}!`}
    >
      Team <strong class="type-num">{teamStr}</strong> is on the
      <strong>{nextMatch.our_alliance ? nextMatch.our_alliance.toUpperCase() : ''}</strong> alliance.
      Battery on robot: <strong>{appStore.onRobotBattery?.label ?? 'None'}</strong> ·
      Checklist: <span class="type-num">{appStore.checklistSummary.done}/{appStore.checklistSummary.total}</span>.
    </Banner>
  {/if}

  <!-- Main 12-col Wallboard -->
  <div class="grid gap-4 lg:grid-cols-12">
    <!-- Left 7 Columns: Next Match Hero + Schedule -->
    <div class="lg:col-span-7 space-y-4">
      <Card padding="lg" class="space-y-5">
        {#if nextMatch}
          <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="space-y-1.5">
              <div class="flex flex-wrap items-center gap-2">
                <StatusPill tone={nextMatch.our_alliance === 'red' ? 'error' : 'info'} size="md">
                  {nextMatch.our_alliance === 'red' ? 'Red bumpers' : 'Blue bumpers'}
                </StatusPill>
                {#if nextMatch.queue_status}
                  <StatusPill tone={queueTone(nextMatch.queue_status)} size="md" icon={Bell}>
                    {nextMatch.queue_status}
                  </StatusPill>
                {/if}
              </div>
              <h2 class="type-metric-hero type-num" style="color: var(--color-on-surface)">
                {nextMatch.label}
              </h2>
            </div>

            <div class="text-right">
              <p class="type-metric-hero type-num" style="color: var(--color-primary)">
                {formatCountdown(nextMatch.predicted_time || nextMatch.scheduled_time, appStore.nowMs)}
              </p>
              <p class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
                {#if nextMatch.est_queue_time}
                  Queue {formatTimeOnly(nextMatch.est_queue_time)} ·
                {/if}
                Field {formatTimeOnly(nextMatch.predicted_time || nextMatch.scheduled_time)}
              </p>
            </div>
          </div>

          <!-- Alliance Lineups -->
          <div class="grid gap-3 sm:grid-cols-2">
            <Card variant="recessed" padding="md" class="space-y-2">
              <div class="flex items-center justify-between">
                <StatusPill tone="error" size="sm">Red alliance</StatusPill>
                {#if nextMatch.pred_red_score}
                  <span class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
                    Pred {Math.round(nextMatch.pred_red_score)}
                  </span>
                {/if}
              </div>
              <div class="flex flex-wrap gap-2">
                {#each nextMatch.red_teams as t (t)}
                  <StatusPill tone={t === teamStr ? 'error' : 'neutral-canvas'} size="md">
                    <span class="type-num">{t}</span>
                  </StatusPill>
                {/each}
              </div>
            </Card>

            <Card variant="recessed" padding="md" class="space-y-2">
              <div class="flex items-center justify-between">
                <StatusPill tone="info" size="sm">Blue alliance</StatusPill>
                {#if nextMatch.pred_blue_score}
                  <span class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
                    Pred {Math.round(nextMatch.pred_blue_score)}
                  </span>
                {/if}
              </div>
              <div class="flex flex-wrap gap-2">
                {#each nextMatch.blue_teams as t (t)}
                  <StatusPill tone={t === teamStr ? 'primary' : 'neutral-canvas'} size="md">
                    <span class="type-num">{t}</span>
                  </StatusPill>
                {/each}
              </div>
            </Card>
          </div>

          {#if winProbSegments.length > 0}
            <ProportionBar segments={winProbSegments} height={14} showLegend />
          {/if}
        {:else}
          <div class="space-y-2 py-4">
            <h2 class="type-display" style="color: var(--color-on-surface)">No upcoming matches</h2>
            <p class="type-body-lg" style="color: var(--color-on-surface-variant)">
              {ev?.event_key
                ? `Waiting for match schedule on ${ev.event_key} (configure TBA or Nexus key in Settings).`
                : 'Set your FRC event key and TBA / Nexus API keys in Settings to enable live match countdowns.'}
            </p>
          </div>
        {/if}
      </Card>

      <!-- Upcoming Schedule -->
      {#if upcomingMatches.length > 0}
        <section class="space-y-2.5">
          <SectionHeader title="Upcoming matches" />
          <SegmentedList ariaLabel="Upcoming match schedule">
            {#each upcomingMatches as m (m.key)}
              <SegmentedRow
                title={m.label}
                meta={`Red: ${m.red_teams.join(', ')} · Blue: ${m.blue_teams.join(', ')}`}
              >
                {#snippet trailing()}
                  <div class="flex items-center gap-2.5">
                    <StatusPill tone={m.our_alliance === 'red' ? 'error' : 'info'} size="sm">
                      {m.our_alliance === 'red' ? 'Red' : 'Blue'}
                    </StatusPill>
                    {#if m.queue_status}
                      <StatusPill tone={queueTone(m.queue_status)} size="sm">{m.queue_status}</StatusPill>
                    {/if}
                    <span class="type-title type-num">
                      {formatCountdown(m.predicted_time || m.scheduled_time, appStore.nowMs)}
                    </span>
                  </div>
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </section>
      {/if}

      <!-- Recent Results -->
      {#if recentPlayed.length > 0}
        <section class="space-y-2.5">
          <SectionHeader title="Recent results" />
          <SegmentedList ariaLabel="Recent played matches">
            {#each recentPlayed as m (m.key)}
              {@const sess = matchSessionForPitMatch(m, appStore.sessions)}
              {@const synced = sess ? isSessionSynced(sess, appStore.syncState) : false}
              <SegmentedRow
                title={m.label}
                meta={`Red ${m.red_score} – Blue ${m.blue_score}`}
              >
                {#snippet trailing()}
                  <div class="flex items-center gap-2">
                    {#if sess}
                      <StatusPill tone={synced ? 'success' : 'primary'} size="sm">
                        {synced ? 'Video synced' : 'Video ready'}
                      </StatusPill>
                    {/if}
                    <StatusPill
                      tone={m.outcome === 'win' ? 'success' : m.outcome === 'loss' ? 'error' : 'neutral'}
                      size="sm"
                    >
                      {m.outcome ? m.outcome.toUpperCase() : 'Played'}
                    </StatusPill>
                  </div>
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </section>
      {/if}
    </div>

    <!-- Right 5 Columns: Rank, Checklist Ring, Batteries, Issues, Announcements -->
    <div class="lg:col-span-5 space-y-4">
      <div class="grid grid-cols-2 gap-3">
        <MetricTile
          label="Event rank"
          value={ev?.rank ? `#${ev.rank}` : '—'}
          unit={ev?.total_teams ? `of ${ev.total_teams}` : ''}
          note={ev?.rank ? `${ev.wins}-${ev.losses}-${ev.ties}${ev.ranking_score ? ` · ${ev.ranking_score.toFixed(2)} RP` : ''}` : 'Awaiting quals'}
          status={ev?.team_epa ? `EPA ${ev.team_epa.toFixed(1)}` : undefined}
          statusTone="violet"
        />

        <MetricTile
          label="Robot data sync"
          value={appStore.unsyncedSessions.length + appStore.unsyncedRoboRIOLogs.length}
          unit="pending"
          note={appStore.coprocessorReachable
            ? appStore.service?.recording
              ? 'Actively recording'
              : 'Coprocessor online'
            : 'Robot not tethered'}
          status={appStore.unsyncedSessions.length === 0 && appStore.unsyncedRoboRIOLogs.length === 0
            ? 'All synced'
            : 'Sync pending'}
          statusTone={appStore.unsyncedSessions.length === 0 && appStore.unsyncedRoboRIOLogs.length === 0
            ? 'success'
            : 'info'}
        />
      </div>

      <!-- Turnaround Ring + Batteries -->
      <div class="grid gap-3 sm:grid-cols-2">
        <Card class="flex items-center justify-center">
          <RingGauge
            value={appStore.checklistSummary.done}
            max={appStore.checklistSummary.total || 1}
            label="Turnaround"
            displayValue={`${appStore.checklistSummary.done}/${appStore.checklistSummary.total}`}
            sublabel={appStore.checklistSummary.percent === 100 ? 'Ready' : 'In progress'}
            tone={appStore.checklistSummary.percent === 100 ? 'success' : 'teal'}
            size={156}
          />
        </Card>

        <Card class="flex flex-col justify-between gap-3">
          <div class="flex items-center justify-between">
            <span class="type-label" style="color: var(--color-on-surface-variant)">Battery cart</span>
            <BatteryFull size={18} style="color: var(--color-on-surface-variant)" />
          </div>
          <div class="space-y-2">
            <div>
              <p class="type-body-sm" style="color: var(--color-on-surface-subtle)">On robot</p>
              <p class="type-display type-num">{appStore.onRobotBattery?.label ?? '—'}</p>
            </div>
            <div class="flex flex-wrap gap-1.5">
              <StatusPill tone="success" size="sm">{appStore.readyBatteryCount} Ready</StatusPill>
              {#if appStore.nextRecommendedBattery}
                <StatusPill tone="teal" size="sm">Next: {appStore.nextRecommendedBattery.label}</StatusPill>
              {/if}
              <StatusPill tone="info" size="sm">
                {(appStore.pitState?.batteries ?? []).filter((b) => b.status === 'charging').length} Charging
              </StatusPill>
            </div>
          </div>
          {#if appStore.onRobotBattery}
            <p class="type-body-sm type-num" style="color: var(--color-on-surface-variant)">
              Installed {formatElapsed(appStore.onRobotBattery.state_changed_at, appStore.nowMs)} ago
            </p>
          {/if}
        </Card>
      </div>

      <!-- Open Pit Issues -->
      {#if appStore.openIssues.length > 0}
        <section class="space-y-2">
          <SectionHeader title="Open pit issues" subtitle={`${appStore.openIssues.length} active`} />
          <SegmentedList ariaLabel="Open pit issues">
            {#each appStore.openIssues.slice(0, 4) as iss (iss.id)}
              <SegmentedRow
                title={iss.title}
                meta={`${iss.category}${iss.match_tag ? ` · ${iss.match_tag}` : ''}`}
              >
                {#snippet trailing()}
                  <StatusPill tone={iss.priority === 'high' ? 'error' : 'warning'} size="sm">
                    {iss.priority === 'high' ? 'High' : iss.status === 'in_progress' ? 'Working' : 'Open'}
                  </StatusPill>
                {/snippet}
              </SegmentedRow>
            {/each}
          </SegmentedList>
        </section>
      {/if}

      <!-- Pit Admin Announcements -->
      {#if (ev?.announcements?.length ?? 0) > 0}
        <section class="space-y-2">
          <SectionHeader title="Pit announcements" />
          <SegmentedList ariaLabel="Pit admin announcements">
            {#each (ev?.announcements ?? []).slice(0, 3) as ann (ann.id)}
              <SegmentedRow title={ann.text} meta={formatTimeOnly(ann.posted_time)} />
            {/each}
          </SegmentedList>
        </section>
      {/if}

      <!-- Compact Robot Link Footer -->
      <Card variant="recessed" padding="sm" class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex items-center gap-2">
          <Server size={15} style="color: var(--color-on-surface-variant)" />
          <span class="type-body-sm">Coprocessor</span>
          <StatusPill tone={appStore.coprocessorReachable ? 'success' : 'neutral'} size="sm">
            {appStore.coprocessorReachable ? 'Online' : 'Offline'}
          </StatusPill>
        </div>
        <div class="flex items-center gap-2">
          <Radio size={15} style="color: var(--color-on-surface-variant)" />
          <span class="type-body-sm">roboRIO</span>
          <StatusPill tone={appStore.roborioReachable ? 'success' : 'neutral'} size="sm">
            {appStore.roborioReachable ? 'SFTP Ready' : 'Offline'}
          </StatusPill>
        </div>
      </Card>
    </div>
  </div>
</div>
