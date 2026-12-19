import { toasts } from '@frc2064/ui';
import { api } from './api';
import { playQueueChime } from './audio';
import { isRoboRIOLogSynced, isSessionSynced, recommendedBattery } from './format';
import type {
  AppInfo,
  Battery,
  BromeliadLogFile,
  ChecklistItem,
  EventSnapshot,
  IngestBundle,
  IngestResult,
  PitConfig,
  PitIssue,
  PitState,
  RecordingMode,
  RemoteLog,
  ScoutingSchema,
  ServiceLogEntry,
  ServiceStatus,
  SessionSummary,
  SyncStateSnapshot,
  TransferJob,
} from './types';

class BromeliadStore {
  info = $state<AppInfo | null>(null);
  standalonePWA = $state(false);
  loading = $state(true);
  refreshing = $state(false);

  coprocessorReachable = $state(false);
  coprocessorError = $state('');
  service = $state<ServiceStatus | null>(null);

  sessions = $state<SessionSummary[]>([]);
  sessionsReachable = $state(true);
  sessionsError = $state('');

  bromeliadLogs = $state<BromeliadLogFile[]>([]);
  serviceLogs = $state<ServiceLogEntry[]>([]);

  roborioLogs = $state<RemoteLog[]>([]);
  roborioReachable = $state(false);
  roborioHost = $state('');
  roborioError = $state('');
  roborioLoading = $state(false);

  pitConfig = $state<PitConfig | null>(null);
  syncState = $state<SyncStateSnapshot | null>(null);
  jobs = $state<TransferJob[]>([]);
  pitState = $state<PitState | null>(null);
  eventData = $state<EventSnapshot | null>(null);
  eventRefreshing = $state(false);
  nowMs = $state(Date.now());

  private es: EventSource | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private clockTimer: ReturnType<typeof setInterval> | null = null;
  private lastAlertKey = '';

  get isPitMode(): boolean {
    return this.info?.mode === 'pit';
  }

  get activeJobs(): TransferJob[] {
    return this.jobs.filter((j) => j.state === 'running' || j.state === 'queued');
  }

  get unsyncedSessions(): SessionSummary[] {
    return this.sessions.filter((s) => !s.active && !isSessionSynced(s, this.syncState));
  }

  get syncedSessions(): SessionSummary[] {
    return this.sessions.filter((s) => !s.active && isSessionSynced(s, this.syncState));
  }

  get unsyncedSessionBytes(): number {
    return this.unsyncedSessions.reduce((acc, s) => acc + s.total_bytes + s.log_bytes, 0);
  }

  get unsyncedRoboRIOLogs(): RemoteLog[] {
    return this.roborioLogs.filter((l) => !isRoboRIOLogSynced(l, this.syncState));
  }

  get syncedRoboRIOLogs(): RemoteLog[] {
    return this.roborioLogs.filter((l) => isRoboRIOLogSynced(l, this.syncState));
  }

  get unsyncedRoboRIOBytes(): number {
    return this.unsyncedRoboRIOLogs.reduce((acc, l) => acc + l.bytes, 0);
  }

  get totalRoboRIOBytes(): number {
    return this.roborioLogs.reduce((acc, l) => acc + l.bytes, 0);
  }

  get onRobotBattery(): Battery | undefined {
    return this.pitState?.batteries.find((b) => b.status === 'on_robot');
  }

  get nextRecommendedBattery(): Battery | undefined {
    return recommendedBattery(this.pitState?.batteries ?? []);
  }

  get readyBatteryCount(): number {
    return (this.pitState?.batteries ?? []).filter((b) => b.status === 'ready').length;
  }

  get openIssues(): PitIssue[] {
    return (this.pitState?.issues ?? []).filter((i) => i.status !== 'fixed');
  }

  get highPriorityOpenIssues(): PitIssue[] {
    return this.openIssues.filter((i) => i.priority === 'high');
  }

  isChecklistItemDone(item: ChecklistItem): boolean {
    if (item.checked) return true;
    if (item.auto_key === 'footage_synced') {
      return this.sessions.length > 0 && this.unsyncedSessions.length === 0;
    }
    if (item.auto_key === 'roborio_logs_synced') {
      return this.roborioReachable && this.roborioLogs.length > 0 && this.unsyncedRoboRIOLogs.length === 0;
    }
    return false;
  }

  get checklistSummary(): { done: number; total: number; percent: number } {
    const items = this.pitState?.checklist ?? [];
    const total = items.length;
    if (total === 0) return { done: 0, total: 0, percent: 0 };
    const done = items.filter((it) => this.isChecklistItemDone(it)).length;
    return { done, total, percent: Math.round((done / total) * 100) };
  }

  get isOurMatchQueuing(): boolean {
    const st = (this.eventData?.next_match?.queue_status ?? '').toLowerCase();
    return st === 'now queuing' || st === 'on deck';
  }

  async init(): Promise<void> {
    this.loading = true;
    if (!this.clockTimer) {
      this.clockTimer = setInterval(() => {
        this.nowMs = Date.now();
      }, 1000);
    }
    try {
      this.info = await api.getInfo();
      this.standalonePWA = false;
      await this.refreshAll();
      this.connectSSE();
    } catch {
      // Static HTTPS PWA mode (e.g. https://pit.2064.team without a local Go server):
      // operate offline-first with local storage + QR code transfer.
      this.standalonePWA = true;
    } finally {
      this.loading = false;
    }
  }

  async refreshAll(): Promise<void> {
    this.refreshing = true;
    try {
      const tasks: Promise<unknown>[] = [
        this.refreshStatus(),
        this.refreshSessions(),
        this.refreshBromeliadLogs(),
        this.refreshServiceLogs(),
        this.refreshRoboRIOLogs(),
      ];
      if (this.info?.mode === 'pit') {
        tasks.push(this.refreshPitData());
      }
      await Promise.allSettled(tasks);
    } finally {
      this.refreshing = false;
    }
  }

  async refreshStatus(): Promise<void> {
    try {
      const st = await api.getStatus();
      this.coprocessorReachable = st.coprocessor_reachable;
      this.coprocessorError = st.coprocessor_error ?? '';
      if (st.service) this.service = st.service;
      if (st.roborio_host) this.roborioHost = st.roborio_host;
      if (st.pit_sync) this.syncState = st.pit_sync;
    } catch (err) {
      this.coprocessorReachable = false;
      this.coprocessorError = err instanceof Error ? err.message : 'Status unavailable';
    }
  }

  async refreshSessions(): Promise<void> {
    try {
      const res = await api.listSessions();
      this.sessionsReachable = res.reachable;
      this.sessionsError = res.error ?? '';
      this.sessions = res.sessions ?? [];
    } catch (err) {
      this.sessionsReachable = false;
      this.sessionsError = err instanceof Error ? err.message : 'Failed to load sessions';
    }
  }

  async refreshBromeliadLogs(): Promise<void> {
    try {
      const res = await api.listBromeliadLogs();
      this.bromeliadLogs = res.logs ?? [];
    } catch {
      // keep previous list if offline
    }
  }

  async refreshServiceLogs(): Promise<void> {
    try {
      const res = await api.listServiceLogs();
      this.serviceLogs = res.entries ?? [];
    } catch {
      // ignore
    }
  }

  async refreshRoboRIOLogs(): Promise<void> {
    this.roborioLoading = true;
    try {
      const res = await api.listRoboRIOLogs();
      this.roborioReachable = res.reachable;
      this.roborioHost = res.host ?? this.roborioHost;
      this.roborioError = res.error ?? '';
      this.roborioLogs = res.logs ?? [];
    } catch (err) {
      this.roborioReachable = false;
      this.roborioError = err instanceof Error ? err.message : 'Failed to reach roboRIO';
    } finally {
      this.roborioLoading = false;
    }
  }

  async refreshPitData(): Promise<void> {
    try {
      const [cfg, sync, transfers, pState, ev] = await Promise.all([
        api.getPitConfig(),
        api.getSyncState(),
        api.listTransfers(),
        api.getPitState(),
        api.getPitEvent(),
      ]);
      this.pitConfig = cfg;
      this.syncState = sync;
      this.jobs = transfers.jobs ?? [];
      this.pitState = pState;
      this.applyEventSnapshot(ev);
    } catch {
      // ignore if not pit mode
    }
  }

  async refreshEventFeed(): Promise<void> {
    if (!this.isPitMode) return;
    this.eventRefreshing = true;
    try {
      const snap = await api.refreshPitEvent();
      this.applyEventSnapshot(snap);
      toasts.show('Competition schedule & queue refreshed', 'success');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to refresh event feed', 'error');
    } finally {
      this.eventRefreshing = false;
    }
  }

  private applyEventSnapshot(ev: EventSnapshot): void {
    this.eventData = ev;
    const nm = ev.next_match;
    if (!nm) return;
    const st = (nm.queue_status ?? '').toLowerCase();
    if (st === 'now queuing' || st === 'on deck') {
      const alertKey = `${nm.key}:${st}`;
      if (alertKey !== this.lastAlertKey) {
        this.lastAlertKey = alertKey;
        const urgent = st === 'on deck';
        if (this.pitConfig?.queue_alert_sound ?? true) {
          playQueueChime(urgent);
        }
        toasts.show(
          `${nm.label} is ${nm.queue_status} (${nm.our_alliance ? nm.our_alliance.toUpperCase() + ' alliance' : 'Team ' + ev.team_number})`,
          'info',
        );
      }
    }
  }

  async swapBattery(id: string, matchLabel?: string): Promise<void> {
    try {
      this.pitState = await api.swapBattery(id, matchLabel ?? this.eventData?.next_match?.label);
      toasts.show('Battery swapped onto robot', 'success');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to swap battery', 'error');
    }
  }

  async saveBattery(b: Partial<Battery>): Promise<boolean> {
    try {
      this.pitState = await api.saveBattery(b);
      toasts.show(b.id ? `Updated ${b.label}` : `Added battery ${b.label}`, 'success');
      return true;
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to save battery', 'error');
      return false;
    }
  }

  async deleteBattery(id: string): Promise<void> {
    try {
      this.pitState = await api.deleteBattery(id);
      toasts.show('Removed battery from fleet', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to delete battery', 'error');
    }
  }

  async toggleChecklistItem(id: string, checked: boolean): Promise<void> {
    try {
      this.pitState = await api.toggleChecklist(id, checked);
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to update checklist', 'error');
    }
  }

  async resetChecklist(nextMatch: string): Promise<void> {
    try {
      this.pitState = await api.resetChecklist(nextMatch);
      toasts.show('Checklist archived and reset for next match', 'success');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to reset checklist', 'error');
    }
  }

  async saveChecklistTemplate(items: ChecklistItem[]): Promise<boolean> {
    try {
      this.pitState = await api.replaceChecklistTemplate(items);
      toasts.show('Checklist template saved', 'success');
      return true;
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to save checklist template', 'error');
      return false;
    }
  }

  async saveIssue(issue: Partial<PitIssue>): Promise<boolean> {
    try {
      this.pitState = await api.saveIssue(issue);
      toasts.show(issue.id ? 'Issue updated' : 'Issue logged', 'success');
      return true;
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to save issue', 'error');
      return false;
    }
  }

  async deleteIssue(id: string): Promise<void> {
    try {
      this.pitState = await api.deleteIssue(id);
      toasts.show('Issue deleted', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to delete issue', 'error');
    }
  }

  async ingestBundle(bundle: IngestBundle, source: 'qr' | 'lan' | 'manual' = 'qr'): Promise<IngestResult | null> {
    try {
      const res = await api.ingestBundle(bundle, source);
      this.pitState = res.state;
      const parts: string[] = [];
      if (res.matches_added > 0) parts.push(`${res.matches_added} match${res.matches_added === 1 ? '' : 'es'}`);
      if (res.issues_added > 0) parts.push(`${res.issues_added} pit fix${res.issues_added === 1 ? '' : 'es'}`);
      if (parts.length > 0) {
        toasts.show(`Imported ${parts.join(' and ')}`, 'success');
      } else {
        toasts.show('Already imported (all items deduplicated)', 'info');
      }
      return res;
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to import scanned data', 'error');
      return null;
    }
  }

  async saveScoutingSchema(schema: ScoutingSchema): Promise<boolean> {
    try {
      this.pitState = await api.saveScoutingSchema(schema);
      toasts.show('Scouting schema saved', 'success');
      return true;
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to save schema', 'error');
      return false;
    }
  }

  async deleteScoutingEntry(id: string): Promise<void> {
    try {
      this.pitState = await api.deleteScoutingEntry(id);
      toasts.show('Scouting record deleted', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to delete scouting record', 'error');
    }
  }

  async setRecordingMode(mode: RecordingMode): Promise<void> {
    try {
      const res = await api.setMode(mode);
      if (res.service) this.service = res.service;
      toasts.show(`Recorder mode set to ${mode}`, 'success');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to change mode', 'error');
    }
  }

  async syncAllNew(): Promise<void> {
    if (!this.isPitMode) return;
    try {
      await api.startTransfer({ kind: 'sync-all' });
      toasts.show('Started syncing all new footage and robot logs', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to start sync', 'error');
    }
  }

  async syncSessions(sessionIds: string[]): Promise<void> {
    if (!this.isPitMode || sessionIds.length === 0) return;
    try {
      await api.startTransfer({ kind: 'session', session_ids: sessionIds });
      toasts.show(
        sessionIds.length === 1
          ? `Queued footage transfer`
          : `Queued ${sessionIds.length} sessions for Pit PC transfer`,
        'info',
      );
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to queue session transfer', 'error');
    }
  }

  async syncRoboRIOLogs(paths?: string[]): Promise<void> {
    if (!this.isPitMode) return;
    try {
      await api.startTransfer({ kind: 'roborio-logs', roborio_paths: paths ?? [] });
      toasts.show(
        paths && paths.length > 0
          ? `Queued ${paths.length} roboRIO log${paths.length === 1 ? '' : 's'}`
          : 'Queued all unsynced roboRIO logs',
        'info',
      );
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to queue roboRIO log transfer', 'error');
    }
  }

  async transcodeSessionMP4(sessionId: string): Promise<void> {
    if (!this.isPitMode) return;
    try {
      await api.startTransfer({ kind: 'transcode-mp4', session_id: sessionId });
      toasts.show('Queued Pit PC MP4 conversion', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to start MP4 conversion', 'error');
    }
  }

  async cancelJob(jobId: string): Promise<void> {
    try {
      await api.cancelTransfer(jobId);
      toasts.show('Transfer cancelled', 'info');
    } catch (err) {
      toasts.show(err instanceof Error ? err.message : 'Failed to cancel transfer', 'error');
    }
  }

  connectSSE(): void {
    this.disconnectSSE();
    const es = new EventSource('/api/events');
    this.es = es;

    es.addEventListener('status', (ev: MessageEvent) => {
      try {
        const data = JSON.parse(ev.data);
        this.coprocessorReachable = !!data.coprocessor_reachable;
        this.coprocessorError = data.coprocessor_error ?? '';
        if (data.service) {
          const prevSession = this.service?.current_session_id;
          this.service = data.service;
          if (prevSession !== data.service.current_session_id) {
            void this.refreshSessions();
          }
        }
      } catch {
        // ignore parse errors
      }
    });

    es.addEventListener('jobs', (ev: MessageEvent) => {
      try {
        const nextJobs = JSON.parse(ev.data) as TransferJob[];
        const prevRunning = new Set(
          this.jobs.filter((j) => j.state === 'running' || j.state === 'queued').map((j) => j.id),
        );
        for (const j of nextJobs) {
          if (prevRunning.has(j.id)) {
            if (j.state === 'completed') {
              toasts.show(`Finished: ${j.title}`, 'success');
            } else if (j.state === 'failed') {
              toasts.show(`Failed: ${j.title}${j.error ? ` — ${j.error}` : ''}`, 'error');
            }
          }
        }
        this.jobs = nextJobs;
      } catch {
        // ignore
      }
    });

    es.addEventListener('sync', (ev: MessageEvent) => {
      try {
        this.syncState = JSON.parse(ev.data) as SyncStateSnapshot;
      } catch {
        // ignore
      }
    });

    es.addEventListener('pit_state', (ev: MessageEvent) => {
      try {
        this.pitState = JSON.parse(ev.data) as PitState;
      } catch {
        // ignore
      }
    });

    es.addEventListener('event_data', (ev: MessageEvent) => {
      try {
        this.applyEventSnapshot(JSON.parse(ev.data) as EventSnapshot);
      } catch {
        // ignore
      }
    });

    es.addEventListener('log', (ev: MessageEvent) => {
      try {
        const entry = JSON.parse(ev.data) as ServiceLogEntry;
        this.serviceLogs = [...this.serviceLogs.slice(-499), entry];
      } catch {
        // ignore
      }
    });

    es.onerror = () => {
      es.close();
      this.es = null;
      if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
      this.reconnectTimer = setTimeout(() => this.connectSSE(), 3000);
    };
  }

  disconnectSSE(): void {
    if (this.clockTimer) {
      clearInterval(this.clockTimer);
      this.clockTimer = null;
    }
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    if (this.es) {
      this.es.close();
      this.es = null;
    }
  }
}

export const appStore = new BromeliadStore();
