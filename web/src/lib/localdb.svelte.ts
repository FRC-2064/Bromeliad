import type {
  CompactScheduleMatch,
  IngestBundle,
  IssuePriority,
  PitIssue,
  ScoutingEntry,
  ScoutingSchema,
  SetupBundle,
} from './types';

const STORAGE_KEY = 'bromeliad_stand_pwa_v1';

export interface LocalFixTicket {
  id: string;
  title: string;
  details: string;
  category: 'mechanical' | 'electrical' | 'software' | 'strategy';
  priority: IssuePriority;
  match_tag: string;
  created_at: string;
  sent: boolean;
}

export interface LocalScoutingEntry extends ScoutingEntry {
  sent: boolean;
}

export interface StandProfile {
  scoutName: string;
  station: string; // "Red 1".."Blue 3" | ""
  eventKey: string;
  eventName: string;
  teamNumber: number;
}

interface PersistedStandData {
  profile: StandProfile;
  schema: ScoutingSchema;
  schedule: CompactScheduleMatch[];
  matches: LocalScoutingEntry[];
  tickets: LocalFixTicket[];
}

export function defaultGenericSchema(): ScoutingSchema {
  return {
    id: 'frc-generic-v1',
    name: 'FRC Generic Match Scouting',
    version: 1,
    fields: [
      { key: 'auto_leave', label: 'Left starting zone', section: 'Auto', type: 'toggle', points: 3 },
      { key: 'auto_scored', label: 'Auto scored', section: 'Auto', type: 'counter', points: 5, min: 0, max: 30 },
      { key: 'auto_missed', label: 'Auto missed', section: 'Auto', type: 'counter', min: 0, max: 30 },
      { key: 'teleop_scored', label: 'Teleop scored', section: 'Teleop', type: 'counter', points: 3, min: 0, max: 60 },
      { key: 'teleop_missed', label: 'Teleop missed', section: 'Teleop', type: 'counter', min: 0, max: 60 },
      { key: 'teleop_amp_coop', label: 'Bonus / assisted cycles', section: 'Teleop', type: 'counter', Points: 2, min: 0, max: 30 } as never,
      { key: 'endgame', label: 'Endgame result', section: 'Endgame', type: 'select', options: ['None', 'Parked', 'Shallow', 'Deep'] },
      { key: 'defense', label: 'Defense effectiveness', section: 'Qualities', type: 'rating' },
      { key: 'driver_skill', label: 'Driver skill', section: 'Qualities', type: 'rating' },
      { key: 'broke', label: 'Broke / disabled', section: 'Qualities', type: 'toggle' },
      { key: 'notes', label: 'Match notes', section: 'Qualities', type: 'text' },
    ].map((f) => {
      const clean = { ...f } as Record<string, unknown>;
      if ('Points' in clean) {
        clean.points = clean.Points;
        delete clean.Points;
      }
      return clean as unknown as ScoutingSchema['fields'][number];
    }),
  };
}

function makeUuid(prefix: string): string {
  if (typeof crypto !== 'undefined' && crypto.randomUUID) {
    return `${prefix}-${crypto.randomUUID().slice(0, 12)}`;
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

function loadPersisted(): PersistedStandData {
  const fallback: PersistedStandData = {
    profile: {
      scoutName: '',
      station: '',
      eventKey: '',
      eventName: '',
      teamNumber: 2064,
    },
    schema: defaultGenericSchema(),
    schedule: [],
    matches: [],
    tickets: [],
  };
  if (typeof localStorage === 'undefined') return fallback;
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return fallback;
    const parsed = JSON.parse(raw) as Partial<PersistedStandData>;
    return {
      profile: { ...fallback.profile, ...(parsed.profile ?? {}) },
      schema: parsed.schema?.fields?.length ? parsed.schema : fallback.schema,
      schedule: Array.isArray(parsed.schedule) ? parsed.schedule : [],
      matches: Array.isArray(parsed.matches) ? parsed.matches : [],
      tickets: Array.isArray(parsed.tickets) ? parsed.tickets : [],
    };
  } catch {
    return fallback;
  }
}

class LocalStandStore {
  profile = $state<StandProfile>(loadPersisted().profile);
  schema = $state<ScoutingSchema>(loadPersisted().schema);
  schedule = $state<CompactScheduleMatch[]>(loadPersisted().schedule);
  matches = $state<LocalScoutingEntry[]>(loadPersisted().matches);
  tickets = $state<LocalFixTicket[]>(loadPersisted().tickets);

  private persist(): void {
    if (typeof localStorage === 'undefined') return;
    const payload: PersistedStandData = {
      profile: this.profile,
      schema: this.schema,
      schedule: this.schedule,
      matches: this.matches,
      tickets: this.tickets,
    };
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(payload));
    } catch {
      // ignore quota issues
    }
  }

  get unsentMatches(): LocalScoutingEntry[] {
    return this.matches.filter((m) => !m.sent);
  }

  get unsentTickets(): LocalFixTicket[] {
    return this.tickets.filter((t) => !t.sent);
  }

  get unsentCount(): number {
    return this.unsentMatches.length + this.unsentTickets.length;
  }

  updateProfile(patch: Partial<StandProfile>): void {
    this.profile = { ...this.profile, ...patch };
    this.persist();
  }

  applySetupBundle(setup: SetupBundle): void {
    this.profile = {
      ...this.profile,
      eventKey: setup.event_key || this.profile.eventKey,
      eventName: setup.event_name || this.profile.eventName,
      teamNumber: setup.team_number || this.profile.teamNumber,
    };
    if (setup.schema?.fields?.length) {
      this.schema = setup.schema;
    }
    if (Array.isArray(setup.schedule) && setup.schedule.length > 0) {
      this.schedule = setup.schedule;
    }
    this.persist();
  }

  addFixTicket(input: {
    title: string;
    details: string;
    category: LocalFixTicket['category'];
    priority: IssuePriority;
    match_tag: string;
  }): LocalFixTicket {
    const ticket: LocalFixTicket = {
      id: makeUuid('iss'),
      title: input.title.trim(),
      details: input.details.trim(),
      category: input.category,
      priority: input.priority,
      match_tag: input.match_tag.trim(),
      created_at: new Date().toISOString(),
      sent: false,
    };
    this.tickets = [ticket, ...this.tickets];
    this.persist();
    return ticket;
  }

  deleteFixTicket(id: string): void {
    this.tickets = this.tickets.filter((t) => t.id !== id);
    this.persist();
  }

  addMatchEntry(input: Omit<LocalScoutingEntry, 'id' | 'created_at' | 'sent'>): LocalScoutingEntry {
    const entry: LocalScoutingEntry = {
      ...input,
      id: makeUuid('sc'),
      created_at: new Date().toISOString(),
      sent: false,
    };
    this.matches = [entry, ...this.matches];
    this.persist();
    return entry;
  }

  deleteMatchEntry(id: string): void {
    this.matches = this.matches.filter((m) => m.id !== id);
    this.persist();
  }

  buildTransferBundle(onlyUnsent = true): IngestBundle {
    const targetTickets = onlyUnsent ? this.unsentTickets : this.tickets;
    const targetMatches = onlyUnsent ? this.unsentMatches : this.matches;

    const issues: Partial<PitIssue>[] = targetTickets.map((t) => ({
      id: t.id,
      title: t.title,
      details: t.details || undefined,
      category: t.category,
      priority: t.priority,
      status: 'open',
      match_tag: t.match_tag || undefined,
      created_at: t.created_at,
    }));

    const matches: ScoutingEntry[] = targetMatches.map(({ sent: _sent, ...rest }) => rest);

    return {
      v: 1,
      kind: 'bundle',
      event_key: this.profile.eventKey || undefined,
      scout_name: this.profile.scoutName || undefined,
      issues: issues.length > 0 ? issues : undefined,
      matches: matches.length > 0 ? matches : undefined,
    };
  }

  markIdsSent(ticketIds: string[], matchIds: string[]): void {
    const tSet = new Set(ticketIds);
    const mSet = new Set(matchIds);
    this.tickets = this.tickets.map((t) => (tSet.has(t.id) ? { ...t, sent: true } : t));
    this.matches = this.matches.map((m) => (mSet.has(m.id) ? { ...m, sent: true } : m));
    this.persist();
  }

  markAllSent(): void {
    this.tickets = this.tickets.map((t) => ({ ...t, sent: true }));
    this.matches = this.matches.map((m) => ({ ...m, sent: true }));
    this.persist();
  }

  clearSent(): void {
    this.tickets = this.tickets.filter((t) => !t.sent);
    this.matches = this.matches.filter((m) => !m.sent);
    this.persist();
  }
}

export const standStore = new LocalStandStore();
