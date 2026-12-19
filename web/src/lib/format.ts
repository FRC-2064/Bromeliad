import type { Battery, PitMatch, RemoteLog, SessionSummary, SyncStateSnapshot } from './types';

export function formatBytes(bytes: number | undefined | null): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  if (idx === 0) return `${Math.round(val)} B`;
  return `${val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)} ${units[idx]}`;
}

export function formatRate(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return '—';
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDuration(seconds: number | undefined | null): string {
  if (!seconds || seconds <= 0) return '0s';
  const total = Math.round(seconds);
  const hrs = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (hrs > 0) return `${hrs}h ${mins}m ${secs}s`;
  if (mins > 0) return `${mins}m ${secs}s`;
  return `${secs}s`;
}

export function formatDateTime(iso: string | undefined | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}

export function formatTimeOnly(iso: string | undefined | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '—';
  return d.toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

export function friendlyMatchTitle(s: SessionSummary): string {
  if (s.match_label && s.match_label !== 'Unidentified') {
    const clean = s.match_label.replaceAll('_', ' ');
    if (s.alliance_valid && s.station_number > 0) {
      return `${clean} · ${s.is_red_alliance ? 'Red' : 'Blue'} ${s.station_number}`;
    }
    return clean;
  }
  if (s.event_name) return `${s.event_name} session`;
  return `Practice session`;
}

export function isSessionSynced(s: SessionSummary, sync: SyncStateSnapshot | null): boolean {
  if (!sync) return false;
  const rec = sync.sessions?.[s.session_id];
  if (!rec) return false;
  const expectedTotal = s.total_bytes + s.log_bytes;
  if (expectedTotal === 0) return Object.keys(rec.files || {}).length > 0;
  return rec.total_bytes >= expectedTotal;
}

export function isRoboRIOLogSynced(log: RemoteLog, sync: SyncStateSnapshot | null): boolean {
  if (!sync) return false;
  const rec = sync.roborio_logs?.[log.path];
  return !!rec && rec.bytes === log.bytes;
}

export function cleanCameraName(raw: string): string {
  return raw.replace(/^\/CameraPublisher\//, '').replace(/\/streams$/, '') || raw;
}

export function deriveTeamIP(team: number): string {
  if (!team || team <= 0 || team > 25599) return '127.0.0.1';
  const te = Math.floor(team / 100);
  const am = team % 100;
  return `10.${te}.${am}.2`;
}

export function formatCountdown(iso: string | undefined | null, nowMs: number): string {
  if (!iso) return '—';
  const target = new Date(iso).getTime();
  if (Number.isNaN(target)) return '—';
  const diffSec = Math.round((target - nowMs) / 1000);
  if (diffSec <= -60) {
    const mins = Math.round(Math.abs(diffSec) / 60);
    return mins < 60 ? `${mins}m ago` : `${Math.floor(mins / 60)}h ${mins % 60}m ago`;
  }
  if (diffSec <= 30) return 'Now';
  const totalMins = Math.ceil(diffSec / 60);
  if (totalMins < 60) return `in ${totalMins}m`;
  const hrs = Math.floor(totalMins / 60);
  const rem = totalMins % 60;
  return rem > 0 ? `in ${hrs}h ${rem}m` : `in ${hrs}h`;
}

export function formatElapsed(iso: string | undefined | null, nowMs: number): string {
  if (!iso) return '—';
  const start = new Date(iso).getTime();
  if (Number.isNaN(start)) return '—';
  const diffSec = Math.max(0, Math.floor((nowMs - start) / 1000));
  if (diffSec < 60) return `${diffSec}s`;
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m`;
  const hrs = Math.floor(mins / 60);
  const rem = mins % 60;
  return rem > 0 ? `${hrs}h ${rem}m` : `${hrs}h`;
}

export function matchSessionForPitMatch(
  match: PitMatch,
  sessions: SessionSummary[],
): SessionSummary | undefined {
  return sessions.find((s) => {
    if (s.match_number <= 0) return false;
    if (match.comp_level === 'qm' && s.match_type === 2 && s.match_number === match.match_number) {
      return true;
    }
    if (match.comp_level === 'pm' && s.match_type === 1 && s.match_number === match.match_number) {
      return true;
    }
    if ((match.comp_level === 'sf' || match.comp_level === 'f') && s.match_type === 3) {
      return s.match_number === match.set_number || s.match_number === match.match_number;
    }
    return false;
  });
}

export function pitMatchForSession(
  sess: SessionSummary,
  matches: PitMatch[],
): PitMatch | undefined {
  if (sess.match_number <= 0) return undefined;
  return matches.find((m) => {
    if (sess.match_type === 2 && m.comp_level === 'qm' && m.match_number === sess.match_number) {
      return true;
    }
    if (sess.match_type === 1 && m.comp_level === 'pm' && m.match_number === sess.match_number) {
      return true;
    }
    if (sess.match_type === 3 && (m.comp_level === 'sf' || m.comp_level === 'f')) {
      return m.set_number === sess.match_number || m.match_number === sess.match_number;
    }
    return false;
  });
}

export function recommendedBattery(batteries: Battery[]): Battery | undefined {
  const ready = batteries.filter((b) => b.status === 'ready');
  if (ready.length === 0) return undefined;
  return [...ready].sort((a, b) => {
    // Prefer batteries with lower measured internal resistance when both have Rint
    if (a.rint_mohm && b.rint_mohm && a.rint_mohm !== b.rint_mohm) {
      return a.rint_mohm - b.rint_mohm;
    }
    // Otherwise prefer the battery resting longest
    return new Date(a.state_changed_at).getTime() - new Date(b.state_changed_at).getTime();
  })[0];
}
