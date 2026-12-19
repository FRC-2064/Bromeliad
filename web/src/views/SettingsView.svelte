<script lang="ts">
  import {
    Banner,
    Card,
    M3Input,
    M3Select,
    M3Textarea,
    PageHeader,
    SectionHeader,
    StatusPill,
    Switch,
    ThemePicker,
    toasts,
    type SelectOption,
    type ThemeStore,
  } from '@frc2064/ui';
  import { PlugZap, Save, Volume2 } from 'lucide-svelte';
  import { api } from '../lib/api';
  import { playQueueChime } from '../lib/audio';
  import { deriveTeamIP, formatBytes } from '../lib/format';
  import { appStore } from '../lib/store.svelte';
  import type { ConnectionTestResult, PitConfig } from '../lib/types';

  interface Props {
    theme: ThemeStore;
  }

  let { theme }: Props = $props();

  let teamNumber = $state(2064);
  let coprocessorUrl = $state('http://bromeliad.local:5805');
  let roborioHost = $state('10.20.64.2');
  let roborioPort = $state(22);
  let roborioUser = $state('lvuser');
  let roborioPassword = $state('');
  let roborioLogPathsText = $state('/u/logs\n/u\n/home/lvuser/logs\n/home/lvuser\n/var/local/natinst/log');
  let destDir = $state('');
  let folderLayout = $state<'event-match' | 'session-id'>('event-match');
  let autoTranscodeMp4 = $state(false);
  let verifyChecksums = $state(false);
  let eventKey = $state('');
  let tbaApiKey = $state('');
  let nexusApiKey = $state('');
  let enableStatbotics = $state(true);
  let autoSyncOnConnect = $state(false);
  let queueAlertSound = $state(true);
  let allowLan = $state(false);

  let hydrated = $state(false);
  let saving = $state(false);
  let testing = $state(false);
  let testResult = $state<ConnectionTestResult | null>(null);

  const layoutOptions: SelectOption[] = [
    { value: 'event-match', label: 'Event / Match folder (recommended)' },
    { value: 'session-id', label: 'Flat session ID folders' },
  ];

  $effect(() => {
    const cfg = appStore.pitConfig;
    if (cfg && !hydrated) {
      teamNumber = cfg.team_number || 2064;
      coprocessorUrl = cfg.coprocessor_url;
      roborioHost = cfg.roborio_host;
      roborioPort = cfg.roborio_port;
      roborioUser = cfg.roborio_user;
      roborioPassword = cfg.roborio_password;
      roborioLogPathsText = (cfg.roborio_log_paths ?? []).join('\n');
      destDir = cfg.dest_dir;
      folderLayout = cfg.folder_layout;
      autoTranscodeMp4 = cfg.auto_transcode_mp4;
      verifyChecksums = cfg.verify_checksums;
      eventKey = cfg.event_key ?? '';
      tbaApiKey = cfg.tba_api_key ?? '';
      nexusApiKey = cfg.nexus_api_key ?? '';
      enableStatbotics = cfg.enable_statbotics ?? true;
      autoSyncOnConnect = cfg.auto_sync_on_connect ?? false;
      queueAlertSound = cfg.queue_alert_sound ?? true;
      allowLan = cfg.allow_lan ?? false;
      hydrated = true;
    }
  });

  function applyTeamNumber() {
    if (teamNumber > 0 && teamNumber <= 25599) {
      roborioHost = deriveTeamIP(teamNumber);
    }
  }

  function buildPayload(): PitConfig {
    const paths = roborioLogPathsText
      .split(/\r?\n|,/)
      .map((s) => s.trim())
      .filter(Boolean);
    return {
      team_number: Number(teamNumber) || 0,
      coprocessor_url: coprocessorUrl.trim(),
      roborio_host: roborioHost.trim(),
      roborio_port: Number(roborioPort) || 22,
      roborio_user: roborioUser.trim() || 'lvuser',
      roborio_password: roborioPassword,
      roborio_log_paths: paths,
      dest_dir: destDir.trim(),
      folder_layout: folderLayout,
      auto_transcode_mp4: autoTranscodeMp4,
      verify_checksums: verifyChecksums,
      listen_addr: allowLan ? '0.0.0.0:5806' : (appStore.pitConfig?.listen_addr ?? '127.0.0.1:5806'),
      allow_lan: allowLan,
      event_key: eventKey.trim().toLowerCase(),
      tba_api_key: tbaApiKey.trim(),
      nexus_api_key: nexusApiKey.trim(),
      enable_statbotics: enableStatbotics,
      auto_sync_on_connect: autoSyncOnConnect,
      queue_alert_sound: queueAlertSound,
    };
  }

  async function runConnectionTest() {
    testing = true;
    try {
      testResult = await api.testConnections(appStore.isPitMode ? buildPayload() : undefined);
      if (testResult.coprocessor.reachable && testResult.roborio.reachable) {
        toasts.show('Both coprocessor and roboRIO are reachable', 'success');
      } else {
        toasts.show('Connection check finished — see status below', 'info');
      }
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Connection test failed', 'error');
    } finally {
      testing = false;
    }
  }

  async function saveSettings(e: SubmitEvent) {
    e.preventDefault();
    if (!appStore.isPitMode) return;
    saving = true;
    try {
      const updated = await api.savePitConfig(buildPayload());
      appStore.pitConfig = updated;
      toasts.show('Pit PC settings saved', 'success');
      await appStore.refreshAll();
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to save settings', 'error');
    } finally {
      saving = false;
    }
  }
</script>

<PageHeader
  title="Settings & robot targets"
  stat={appStore.isPitMode
    ? `Pit PC collector · v${appStore.info?.version ?? ''}`
    : `Coprocessor appliance · ${appStore.info?.instance_name ?? 'bromeliad'}`}
>
  {#snippet actions()}
    <button type="button" class="btn btn-tonal" onclick={runConnectionTest} disabled={testing}>
      <PlugZap size={16} />
      <span>{testing ? 'Testing…' : 'Test connections'}</span>
    </button>

    {#if appStore.isPitMode}
      <button type="submit" form="pit-settings-form" class="btn btn-filled" disabled={saving}>
        <Save size={16} />
        <span>{saving ? 'Saving…' : 'Save settings'}</span>
      </button>
    {/if}
  {/snippet}
</PageHeader>

<div class="space-y-6">
  {#if testResult}
    <div class="grid gap-3 md:grid-cols-2">
      <Banner
        tone={testResult.coprocessor.reachable ? 'success' : 'error'}
        title={testResult.coprocessor.reachable ? 'Coprocessor reachable' : 'Coprocessor unreachable'}
      >
        {#if testResult.coprocessor.reachable}
          Responded in <span class="type-num">{testResult.coprocessor.latency_ms ?? 0} ms</span>.
        {:else}
          {testResult.coprocessor.error || 'Connection failed'}
        {/if}
      </Banner>

      <Banner
        tone={testResult.roborio.reachable ? 'success' : 'warning'}
        title={testResult.roborio.reachable ? 'roboRIO SFTP reachable' : 'roboRIO SFTP unreachable'}
      >
        {#if testResult.roborio.reachable}
          Authenticated to <span class="type-mono">{testResult.roborio.host}</span> in
          <span class="type-num">{testResult.roborio.latency_ms ?? 0} ms</span>.
        {:else}
          {testResult.roborio.error || 'Connection failed'}
        {/if}
      </Banner>
    </div>
  {/if}

  {#if appStore.isPitMode}
    <form id="pit-settings-form" class="space-y-6" onsubmit={saveSettings}>
      <Card class="space-y-4">
        <SectionHeader
          title="Robot network targets"
          subtitle="Where Bromeliad fetches recorded footage (HTTP) and robot logs (roboRIO SFTP)"
        />

        <div class="grid gap-4 md:grid-cols-2">
          <div class="space-y-2">
            <M3Input
              label="FRC team number"
              type="number"
              bind:value={teamNumber}
              min={1}
              max={25599}
              helper={`Standard roboRIO IP: ${deriveTeamIP(Number(teamNumber))}`}
              oninput={applyTeamNumber}
            />
          </div>

          <M3Input
            label="Coprocessor Bromeliad URL"
            type="url"
            bind:value={coprocessorUrl}
            placeholder="http://bromeliad.local:5805"
            helper="Orange Pi / RUBIK Pi address serving Bromeliad on port 5805"
          />

          <M3Input
            label="roboRIO SFTP host"
            type="text"
            bind:value={roborioHost}
            placeholder="10.20.64.2"
          />

          <div class="grid grid-cols-2 gap-3">
            <M3Input label="SFTP port" type="number" bind:value={roborioPort} min={1} max={65535} />
            <M3Input label="SSH user" type="text" bind:value={roborioUser} placeholder="lvuser" />
          </div>

          <M3Input
            label="SSH password"
            type="password"
            bind:value={roborioPassword}
            placeholder="Blank for default WPILib lvuser"
            helper="Default roboRIO lvuser has an empty password"
          />
        </div>

        <M3Textarea
          label="roboRIO log directories (one per line)"
          bind:value={roborioLogPathsText}
          rows={4}
          mono
          helper="All recognized robot logs (.wpilog, .hoot, .revlog, console, crash, and NI logs) under these directories will be discovered and eligible for sync or cleanup."
        />
      </Card>

      <Card class="space-y-4">
        <SectionHeader
          title="Pit PC storage & export"
          subtitle={appStore.syncState
            ? `${formatBytes(appStore.syncState.disk_available_bytes)} free on destination drive`
            : 'Choose where transferred footage and robot logs are stored'}
        />

        <div class="grid gap-4 md:grid-cols-2">
          <M3Input
            label="Pit PC destination folder"
            type="text"
            bind:value={destDir}
            placeholder="/home/pit/Bromeliad"
            helper="All footage, session metadata, and robot logs are organized here"
          />

          <M3Select
            label="Footage folder organization"
            bind:value={folderLayout}
            options={layoutOptions}
          />
        </div>

        <div class="space-y-3 pt-1">
          <Switch
            bind:checked={verifyChecksums}
            label="Compute SHA-256 checksums on transfer"
            description="Records cryptographic hashes in .bromeliad-pit-index.json during copy"
          />

          <Switch
            bind:checked={autoTranscodeMp4}
            disabled={!appStore.syncState?.ffmpeg_available}
            label="Auto-convert synced .mkv footage to .mp4 (H.264)"
            description={appStore.syncState?.ffmpeg_available
              ? 'Uses this Pit PC’s local FFmpeg after transfer; original .mkv files are preserved'
              : 'Install ffmpeg on this Pit PC to enable automatic MP4 conversion'}
          />

          <Switch
            bind:checked={autoSyncOnConnect}
            label="Auto-sync when the robot connects in the pit"
            description="Automatically transfers new footage and roboRIO logs when Bromeliad comes online and is idle"
          />
        </div>
      </Card>

      <Card class="space-y-4">
        <SectionHeader
          title="Competition feed & Pit TV"
          subtitle="Connect The Blue Alliance, FRC Nexus, and Statbotics with automatic offline caching"
        />

        <div class="grid gap-4 md:grid-cols-2">
          <M3Input
            label="FRC event key"
            type="text"
            bind:value={eventKey}
            placeholder="2026cthar"
            helper="Standard TBA / Nexus event code (year + event code)"
          />

          <M3Input
            label="The Blue Alliance v3 API key"
            type="password"
            bind:value={tbaApiKey}
            placeholder="X-TBA-Auth-Key from thebluealliance.com/account"
            helper="Provides official match schedule, scores, and event rankings"
          />

          <M3Input
            label="FRC Nexus API key"
            type="password"
            bind:value={nexusApiKey}
            placeholder="Nexus-Api-Key from frc.nexus/api"
            helper="Provides live Now Queuing status, estimated match times, and pit announcements"
          />
        </div>

        <div class="space-y-3 pt-1">
          <Switch
            bind:checked={enableStatbotics}
            label="Enable Statbotics v3 EPA & win probabilities"
            description="No API key required; enriches upcoming matches with predicted scores and alliance win odds"
          />

          <div class="flex flex-wrap items-center justify-between gap-3">
            <Switch
              bind:checked={queueAlertSound}
              label="Play audio chime when Team 2064 is queuing or on deck"
              description="Uses offline Web Audio synthesis — works with zero internet audio assets"
            />
            <button
              type="button"
              class="btn btn-tonal"
              onclick={() => playQueueChime(true)}
            >
              <Volume2 size={15} />
              <span>Test chime</span>
            </button>
          </div>

          <Switch
            bind:checked={allowLan}
            label="Share Pit Dashboard & Pit TV over pit LAN"
            description="Binds 0.0.0.0:5806 on next launch (or start with `bromeliad pit -lan`) so Pit TVs and tablets stay live-synced"
          />
        </div>

        {#if appStore.info?.allow_lan && (appStore.info.lan_urls?.length ?? 0) > 0}
          <Banner tone="info" title="Multi-device LAN URLs active">
            Open on a Pit TV or tablet:
            {#each appStore.info.lan_urls ?? [] as url (url)}
              <span class="type-mono ml-2">{url}</span>
              <span class="type-mono ml-2">({url}/display)</span>
            {/each}
          </Banner>
        {/if}
      </Card>
    </form>
  {:else}
    <Card class="space-y-3">
      <SectionHeader
        title="Coprocessor appliance mode"
        subtitle="Running directly on the robot coprocessor"
      />
      <p class="type-body" style="color: var(--color-on-surface-variant)">
        You are connected directly to the Bromeliad daemon on the robot. To sync footage and robot logs straight into an organized Pit PC folder with automatic deduplication and MP4 export, run
        <span class="type-mono">bromeliad pit</span> on your Pit PC.
      </p>
      <div class="flex flex-wrap gap-2 pt-1">
        <StatusPill tone="info" size="sm">Root: {appStore.info?.recording_root ?? '—'}</StatusPill>
        <StatusPill tone="neutral" size="sm">roboRIO: {appStore.info?.roborio_host ?? '—'}</StatusPill>
        <StatusPill tone={appStore.info?.ffmpeg_available ? 'success' : 'error'} size="sm">
          FFmpeg {appStore.info?.ffmpeg_available ? 'available' : 'missing'}
        </StatusPill>
      </div>
    </Card>
  {/if}

  <Card class="space-y-4">
    <SectionHeader title="Appearance" subtitle="Matches the FRC Team 2064 design system in dark and light themes" />
    <ThemePicker {theme} />
  </Card>
</div>
