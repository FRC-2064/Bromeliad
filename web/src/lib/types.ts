export type ServerMode = 'coprocessor' | 'pit';
export type RecordingMode = 'auto' | 'force' | 'off';

export interface AppInfo {
  mode: ServerMode;
  version: string;
  hostname: string;
  ffmpeg_available: boolean;
  instance_name?: string;
  profile?: string;
  team_number?: number;
  coprocessor_url?: string;
  roborio_host?: string;
  dest_dir?: string;
  recording_root?: string;
  event_key?: string;
  allow_lan?: boolean;
  lan_urls?: string[];
  auto_sync_on_connect?: boolean;
  queue_alert_sound?: boolean;
}

export interface DiskStatus {
  root_path: string;
  filesystem_id?: string;
  mounted: boolean;
  writable: boolean;
  available_bytes: number;
  total_bytes: number;
  reserve_bytes: number;
  reserve_sufficient: boolean;
}

export interface CameraStatus {
  camera_id: string;
  display_name: string;
  state: string;
  health: string;
  selected_url: string;
  attempt_id: number;
  total_segments: number;
  total_bytes: number;
  last_progress_at: string;
  last_error?: string;
}

export interface MatchMetadata {
  event_name: string;
  match_number: number;
  replay_number: number;
  match_type: number;
  station_number: number;
  is_red_alliance: boolean;
  alliance_valid: boolean;
  raw_control_data: number;
  control_valid: boolean;
}

export interface ControlKnowledge {
  state: string;
  reason: string;
  epoch: number;
  received_at: string;
}

export interface ServiceStatus {
  schema_version: number;
  boot_id: string;
  sequence: number;
  instance_name: string;
  timestamp: string;
  mode: RecordingMode;
  control: ControlKnowledge;
  desired_recording: boolean;
  desired_reason: string;
  session_state: string;
  current_session_id?: string;
  active_cameras: number;
  recording: boolean;
  disk: DiskStatus;
  cameras: Record<string, CameraStatus>;
  metadata: MatchMetadata;
  dropped_events: number;
  error_count: number;
}

export interface CameraSummary {
  camera_id: string;
  display_name: string;
  safe_dir_name: string;
  total_attempts: number;
  total_segments: number;
  total_bytes: number;
  total_frames: number;
}

export interface SegmentFile {
  attempt_id: number;
  sequence: number;
  relative_path: string;
  file_name: string;
  bytes: number;
  duration_seconds: number;
  frames: number;
  partial: boolean;
  mod_time: string;
}

export interface SessionFile {
  relative_path: string;
  file_name: string;
  kind: 'ffmpeg-log' | 'event-log' | 'manifest' | 'sidecar' | 'other';
  camera_name?: string;
  bytes: number;
  mod_time: string;
}

export interface CameraDetail extends CameraSummary {
  segments: SegmentFile[];
  logs: SessionFile[];
}

export interface SessionSummary {
  session_id: string;
  match_label: string;
  event_name: string;
  match_number: number;
  replay_number: number;
  match_type: number;
  station_number: number;
  is_red_alliance: boolean;
  alliance_valid: boolean;
  started_at: string;
  ended_at?: string;
  duration_seconds: number;
  mode: RecordingMode;
  stop_reason?: string;
  finalized: boolean;
  interrupted: boolean;
  active: boolean;
  camera_count: number;
  total_segments: number;
  total_bytes: number;
  log_count: number;
  log_bytes: number;
  cameras: CameraSummary[];
}

export interface SessionDetail extends SessionSummary {
  camera_details: CameraDetail[];
  logs: SessionFile[];
}

export interface BromeliadLogFile {
  id: string;
  session_id: string;
  match_label: string;
  relative_path: string;
  file_name: string;
  kind: string;
  camera_name?: string;
  bytes: number;
  mod_time: string;
  active: boolean;
}

export interface ServiceLogEntry {
  seq: number;
  time: string;
  level: string;
  message: string;
  attrs?: Record<string, string>;
}

export interface RemoteLog {
  path: string;
  file_name: string;
  root_dir: string;
  category: 'wpilog' | 'hoot' | 'revlog' | 'console' | 'system' | 'other';
  bytes: number;
  mod_time: string;
  textable: boolean;
}

export interface SyncedFileRecord {
  local_path: string;
  bytes: number;
  mod_time?: string;
  sha256?: string;
  synced_at: string;
}

export interface SyncedSessionRecord {
  session_id: string;
  match_label: string;
  local_dir: string;
  total_bytes: number;
  files: Record<string, SyncedFileRecord>;
  mp4_files?: string[];
  synced_at: string;
  transcoded: boolean;
}

export interface SyncStateSnapshot {
  dest_dir: string;
  ffmpeg_available: boolean;
  disk_available_bytes: number;
  disk_total_bytes: number;
  sessions: Record<string, SyncedSessionRecord>;
  roborio_logs: Record<string, SyncedFileRecord>;
}

export type JobState = 'queued' | 'running' | 'completed' | 'failed' | 'cancelled';
export type JobKind = 'session' | 'roborio-logs' | 'sync-all' | 'transcode-mp4';

export interface TransferJob {
  id: string;
  kind: JobKind;
  title: string;
  session_id?: string;
  state: JobState;
  files_done: number;
  files_total: number;
  bytes_done: number;
  bytes_total: number;
  bytes_per_sec: number;
  current_file?: string;
  local_path?: string;
  error?: string;
  created_at: string;
  started_at?: string;
  ended_at?: string;
}

export interface PitConfig {
  team_number: number;
  coprocessor_url: string;
  roborio_host: string;
  roborio_port: number;
  roborio_user: string;
  roborio_password: string;
  roborio_log_paths: string[];
  dest_dir: string;
  folder_layout: 'event-match' | 'session-id';
  auto_transcode_mp4: boolean;
  verify_checksums: boolean;
  listen_addr: string;
  allow_lan: boolean;
  event_key: string;
  tba_api_key: string;
  nexus_api_key: string;
  enable_statbotics: boolean;
  auto_sync_on_connect: boolean;
  queue_alert_sound: boolean;
}

export type BatteryStatus = 'ready' | 'on_robot' | 'charging' | 'needs_charge' | 'retired';

export interface Battery {
  id: string;
  label: string;
  status: BatteryStatus;
  charger_slot?: string;
  rint_mohm?: number;
  voltage?: number;
  cycles: number;
  last_match?: string;
  notes?: string;
  state_changed_at: string;
  updated_at: string;
}

export interface BatterySwap {
  id: string;
  battery_id: string;
  battery_label: string;
  replaced_label?: string;
  match_label?: string;
  at: string;
}

export interface ChecklistItem {
  id: string;
  category: string;
  title: string;
  auto_key?: string;
  checked: boolean;
  checked_at?: string;
}

export interface ChecklistRunRecord {
  id: string;
  match_label: string;
  completed_at: string;
  checked_count: number;
  total_count: number;
}

export type IssuePriority = 'high' | 'normal' | 'low';
export type IssueStatus = 'open' | 'in_progress' | 'fixed';

export interface PitIssue {
  id: string;
  title: string;
  details?: string;
  category: string;
  priority: IssuePriority;
  status: IssueStatus;
  match_tag?: string;
  created_at: string;
  updated_at: string;
  resolved_at?: string;
}

export type ScoutingFieldType = 'counter' | 'toggle' | 'rating' | 'select' | 'text';

export interface ScoutingField {
  key: string;
  label: string;
  section: string;
  type: ScoutingFieldType;
  options?: string[];
  points?: number;
  min?: number;
  max?: number;
}

export interface ScoutingSchema {
  id: string;
  name: string;
  version: number;
  fields: ScoutingField[];
}

export interface ScoutingEntry {
  id: string;
  event_key?: string;
  match_label: string;
  comp_level?: string;
  match_number: number;
  team_number: number;
  alliance?: 'red' | 'blue' | '';
  station?: number;
  scout_name?: string;
  schema_id?: string;
  values: Record<string, string | number | boolean>;
  created_at: string;
  ingested_at?: string;
  source?: string;
}

export interface IngestBundle {
  v: 1;
  kind: 'bundle';
  event_key?: string;
  scout_name?: string;
  issues?: Partial<PitIssue>[];
  matches?: ScoutingEntry[];
}

export interface IngestResult {
  issues_added: number;
  issues_duplicate: number;
  matches_added: number;
  matches_duplicate: number;
  state: PitState;
}

export interface CompactScheduleMatch {
  m: number;
  c: string;
  l: string;
  r: string[];
  b: string[];
}

export interface SetupBundle {
  v: 1;
  kind: 'setup';
  event_key: string;
  event_name?: string;
  team_number: number;
  schema: ScoutingSchema;
  schedule: CompactScheduleMatch[];
}

export interface PitState {
  schema_version: number;
  updated_at: string;
  turnaround_match?: string;
  turnaround_started: string;
  batteries: Battery[];
  swap_history: BatterySwap[];
  checklist: ChecklistItem[];
  checklist_history: ChecklistRunRecord[];
  issues: PitIssue[];
  scouting_schema: ScoutingSchema;
  scouting_entries: ScoutingEntry[];
}

export interface SourceHealth {
  configured: boolean;
  ok: boolean;
  last_fetched?: string;
  error?: string;
}

export interface PitMatch {
  key: string;
  label: string;
  short_label: string;
  comp_level: string;
  match_number: number;
  set_number: number;
  red_teams: string[];
  blue_teams: string[];
  our_alliance: 'red' | 'blue' | '';
  red_score: number;
  blue_score: number;
  played: boolean;
  outcome?: 'win' | 'loss' | 'tie' | '';
  scheduled_time?: string;
  predicted_time?: string;
  actual_time?: string;
  queue_status?: string;
  est_queue_time?: string;
  red_win_prob?: number;
  pred_red_score?: number;
  pred_blue_score?: number;
}

export interface PitAnnouncement {
  id: string;
  text: string;
  posted_time: string;
}

export interface PartsRequest {
  id: string;
  parts: string;
  requested_by_team: string;
  posted_time: string;
}

export interface EventSnapshot {
  schema_version: number;
  event_key: string;
  event_name: string;
  team_number: number;
  rank: number;
  total_teams: number;
  wins: number;
  losses: number;
  ties: number;
  ranking_score: number;
  team_epa: number;
  now_queuing?: string;
  next_match?: PitMatch;
  matches: PitMatch[];
  announcements: PitAnnouncement[];
  parts_requests: PartsRequest[];
  sources: Record<string, SourceHealth>;
  updated_at?: string;
  from_cache: boolean;
}

export interface CleanupResult {
  deleted: string[];
  failed?: Array<{ path?: string; session_id?: string; id?: string; error: string }>;
  freed_bytes: number;
}

export interface ConnectionTestResult {
  coprocessor: { reachable: boolean; latency_ms?: number; error?: string };
  roborio: { reachable: boolean; host?: string; latency_ms?: number; error?: string };
}
