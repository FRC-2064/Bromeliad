import type {
  AppInfo,
  Battery,
  BromeliadLogFile,
  ChecklistItem,
  CleanupResult,
  ConnectionTestResult,
  EventSnapshot,
  IngestBundle,
  IngestResult,
  JobKind,
  PitConfig,
  PitIssue,
  PitState,
  RecordingMode,
  RemoteLog,
  ScoutingSchema,
  ServiceLogEntry,
  ServiceStatus,
  SessionDetail,
  SessionSummary,
  SetupBundle,
  SyncStateSnapshot,
  TransferJob,
} from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: {
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
      ...(init?.headers ?? {}),
    },
  });
  if (!res.ok) {
    let msg = `Request failed (HTTP ${res.status})`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore non-JSON errors
    }
    throw new Error(msg);
  }
  return res.json() as Promise<T>;
}

export const api = {
  getInfo: () => request<AppInfo>('/api/info'),

  getStatus: () =>
    request<{
      mode: string;
      coprocessor_reachable: boolean;
      coprocessor_error?: string;
      service?: ServiceStatus;
      roborio_host?: string;
      pit_sync?: SyncStateSnapshot;
    }>('/api/status'),

  setMode: (mode: RecordingMode) =>
    request<{ ok: boolean; mode: RecordingMode; service: ServiceStatus }>('/api/mode', {
      method: 'POST',
      body: JSON.stringify({ mode }),
    }),

  listSessions: () =>
    request<{ reachable: boolean; error?: string; sessions: SessionSummary[] }>('/api/sessions'),

  getSession: (id: string) =>
    request<SessionDetail>(`/api/sessions/${encodeURIComponent(id)}`),

  deleteSession: (id: string) =>
    request<{ deleted: string }>(`/api/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  cleanupSessions: (sessionIds: string[]) =>
    request<CleanupResult>('/api/sessions/cleanup', {
      method: 'POST',
      body: JSON.stringify({ session_ids: sessionIds }),
    }),

  sessionFileUrl: (sessionId: string, relPath: string, opts?: { download?: boolean; preview?: boolean }) => {
    const encodedRel = relPath
      .split('/')
      .map((s) => encodeURIComponent(s))
      .join('/');
    const params = new URLSearchParams();
    if (opts?.download) params.set('download', '1');
    if (opts?.preview) params.set('preview', '1');
    const qs = params.toString();
    return `/api/sessions/${encodeURIComponent(sessionId)}/files/${encodedRel}${qs ? `?${qs}` : ''}`;
  },

  sessionArchiveUrl: (sessionId: string) =>
    `/api/sessions/${encodeURIComponent(sessionId)}/archive.tar`,

  previewSessionFile: async (sessionId: string, relPath: string): Promise<string> => {
    const res = await fetch(api.sessionFileUrl(sessionId, relPath, { preview: true }));
    if (!res.ok) throw new Error(`Failed to load preview (HTTP ${res.status})`);
    return res.text();
  },

  listBromeliadLogs: () =>
    request<{ reachable: boolean; error?: string; logs: BromeliadLogFile[] }>('/api/logs/bromeliad'),

  cleanupBromeliadLogs: (items: Array<{ session_id: string; relative_path: string }>) =>
    request<CleanupResult>('/api/logs/bromeliad/cleanup', {
      method: 'POST',
      body: JSON.stringify({ items }),
    }),

  listServiceLogs: () =>
    request<{ reachable: boolean; entries: ServiceLogEntry[] }>('/api/logs/service'),

  clearServiceLogs: () =>
    request<{ ok: boolean }>('/api/logs/service', { method: 'DELETE' }),

  listRoboRIOLogs: () =>
    request<{ reachable: boolean; host: string; error?: string; logs: RemoteLog[] }>('/api/roborio/logs'),

  roborioLogUrl: (remotePath: string, preview = false) =>
    `/api/roborio/logs/file?path=${encodeURIComponent(remotePath)}${preview ? '&preview=1' : ''}`,

  previewRoboRIOLog: async (remotePath: string): Promise<string> => {
    const res = await fetch(api.roborioLogUrl(remotePath, true));
    if (!res.ok) throw new Error(`Failed to read log (HTTP ${res.status})`);
    return res.text();
  },

  cleanupRoboRIOLogs: (paths: string[]) =>
    request<CleanupResult>('/api/roborio/logs/cleanup', {
      method: 'POST',
      body: JSON.stringify({ paths }),
    }),

  getPitConfig: () => request<PitConfig>('/api/pit/config'),

  savePitConfig: (cfg: PitConfig) =>
    request<PitConfig>('/api/pit/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),

  getSyncState: () => request<SyncStateSnapshot>('/api/pit/sync-state'),

  listTransfers: () => request<{ jobs: TransferJob[] }>('/api/pit/transfers'),

  startTransfer: (payload: {
    kind: JobKind;
    session_id?: string;
    session_ids?: string[];
    roborio_paths?: string[];
  }) =>
    request<{ jobs: TransferJob[] }>('/api/pit/transfers', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  cancelTransfer: (id: string) =>
    request<{ cancelled: string }>(`/api/pit/transfers/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  testConnections: (payload?: Partial<PitConfig>) =>
    request<ConnectionTestResult>('/api/test-connections', {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    }),

  // Pit Dashboard: Event feed (TBA + Nexus + Statbotics)
  getPitEvent: () => request<EventSnapshot>('/api/pit/event'),
  refreshPitEvent: () => request<EventSnapshot>('/api/pit/event/refresh', { method: 'POST' }),

  // Pit Dashboard: Batteries, Checklist, Issues
  getPitState: () => request<PitState>('/api/pit/state'),

  saveBattery: (b: Partial<Battery>) =>
    request<PitState>(b.id ? `/api/pit/batteries/${encodeURIComponent(b.id)}` : '/api/pit/batteries', {
      method: b.id ? 'PUT' : 'POST',
      body: JSON.stringify(b),
    }),

  swapBattery: (id: string, matchLabel?: string) =>
    request<PitState>(`/api/pit/batteries/${encodeURIComponent(id)}/swap`, {
      method: 'POST',
      body: JSON.stringify({ match_label: matchLabel ?? '' }),
    }),

  deleteBattery: (id: string) =>
    request<PitState>(`/api/pit/batteries/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  toggleChecklist: (id: string, checked: boolean) =>
    request<PitState>('/api/pit/checklist/toggle', {
      method: 'POST',
      body: JSON.stringify({ id, checked }),
    }),

  resetChecklist: (matchLabel: string) =>
    request<PitState>('/api/pit/checklist/reset', {
      method: 'POST',
      body: JSON.stringify({ match_label: matchLabel }),
    }),

  replaceChecklistTemplate: (items: ChecklistItem[]) =>
    request<PitState>('/api/pit/checklist/template', {
      method: 'PUT',
      body: JSON.stringify({ items }),
    }),

  saveIssue: (issue: Partial<PitIssue>) =>
    request<PitState>(issue.id ? `/api/pit/issues/${encodeURIComponent(issue.id)}` : '/api/pit/issues', {
      method: issue.id ? 'PUT' : 'POST',
      body: JSON.stringify(issue),
    }),

  deleteIssue: (id: string) =>
    request<PitState>(`/api/pit/issues/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  // Stand-to-Pit QR / LAN Ingest & Scouting
  ingestBundle: (bundle: IngestBundle, source: 'qr' | 'lan' | 'manual' = 'qr') =>
    request<IngestResult>('/api/pit/ingest', {
      method: 'POST',
      body: JSON.stringify({ source, bundle }),
    }),

  getSetupBundle: () => request<SetupBundle>('/api/pit/setup-bundle'),

  saveScoutingSchema: (schema: ScoutingSchema) =>
    request<PitState>('/api/pit/scouting/schema', {
      method: 'PUT',
      body: JSON.stringify(schema),
    }),

  deleteScoutingEntry: (id: string) =>
    request<PitState>(`/api/pit/scouting/entries/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  scoutingCsvUrl: () => '/api/pit/scouting/export.csv',
  scoutingJsonUrl: () => '/api/pit/scouting/export.json',
};
