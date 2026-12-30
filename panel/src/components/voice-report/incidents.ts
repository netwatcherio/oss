// panel/src/components/voice-report/incidents.ts
//
// Helpers for the "what happened in this window" part of the voice
// report. The controller reports each incident as an issue with a list of
// episodes (start, end, severity); these turn that into timeline segments
// and short labels.

import type { VoiceEpisode, VoiceQualityIssue } from './types'

export interface TimelineSegment {
  leftPct: number
  widthPct: number
  kind: string
  severity: 'info' | 'warning' | 'critical'
  ongoing: boolean
  title: string
}

const KIND_LABEL: Record<string, string> = {
  outage: 'No results',
  loss_episode: 'Packet loss',
  jitter_episode: 'Jitter',
  latency_episode: 'Slow',
}

/** Short name for an incident category, e.g. "Packet loss". */
export function kindLabel(kind: string): string {
  return KIND_LABEL[kind] ?? kind.replace(/_/g, ' ')
}

/** Incidents are the issues backed by episodes; the rest are findings about the window as a whole. */
export function splitIssues(issues: VoiceQualityIssue[] | undefined): {
  incidents: VoiceQualityIssue[]
  findings: VoiceQualityIssue[]
} {
  const incidents: VoiceQualityIssue[] = []
  const findings: VoiceQualityIssue[] = []
  for (const i of issues ?? []) {
    if (i.episodes && i.episodes.length > 0) incidents.push(i)
    else findings.push(i)
  }
  // What is happening now leads, then the most severe, then the most recent.
  const rank: Record<string, number> = { critical: 3, warning: 2, info: 1 }
  incidents.sort(
    (a, b) =>
      Number(!!b.ongoing) - Number(!!a.ongoing) ||
      (rank[b.severity] ?? 0) - (rank[a.severity] ?? 0) ||
      (b.last_detected ?? '').localeCompare(a.last_detected ?? ''),
  )
  return { incidents, findings }
}

/** Minimum drawn width, so a five-minute episode in a week is still visible. */
const MIN_WIDTH_PCT = 0.8

/**
 * Places an incident's episodes on a 0-100% track covering [from, to].
 * Episodes outside the window are dropped; ones that overlap an edge are
 * clipped to it.
 */
export function timelineSegments(issue: VoiceQualityIssue, from: string | undefined, to: string | undefined): TimelineSegment[] {
  const start = from ? Date.parse(from) : NaN
  const end = to ? Date.parse(to) : NaN
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return []
  const span = end - start
  const out: TimelineSegment[] = []
  for (const e of issue.episodes ?? []) {
    const s = Math.max(Date.parse(e.start), start)
    const f = Math.min(Date.parse(e.end), end)
    if (!Number.isFinite(s) || !Number.isFinite(f) || f <= s) continue
    let leftPct = ((s - start) / span) * 100
    let widthPct = Math.max(((f - s) / span) * 100, MIN_WIDTH_PCT)
    if (leftPct + widthPct > 100) leftPct = Math.max(0, 100 - widthPct)
    widthPct = Math.min(widthPct, 100)
    out.push({
      leftPct,
      widthPct,
      kind: e.kind,
      severity: e.severity,
      ongoing: !!e.ongoing,
      title: episodeTitle(e),
    })
  }
  return out
}

/** "45 min", "5h 10m", "2d 3h". */
export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms < 60_000) return 'under a minute'
  const mins = Math.round(ms / 60_000)
  if (mins < 60) return `${mins} min`
  if (mins < 24 * 60) return mins % 60 === 0 ? `${mins / 60}h` : `${Math.floor(mins / 60)}h ${mins % 60}m`
  return `${Math.floor(mins / (24 * 60))}d ${Math.floor((mins % (24 * 60)) / 60)}h`
}

const stamp = new Intl.DateTimeFormat('en-US', {
  month: 'short',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  hour12: false,
  timeZone: 'UTC',
})

/** "Dec 30, 05:30" in UTC. */
export function formatStamp(iso: string | undefined): string {
  if (!iso) return ''
  const t = Date.parse(iso)
  return Number.isFinite(t) ? stamp.format(t) : ''
}

function episodeTitle(e: VoiceEpisode): string {
  const dur = formatDuration(Date.parse(e.end) - Date.parse(e.start))
  const when = e.ongoing ? `since ${formatStamp(e.start)} UTC, still going` : `${formatStamp(e.start)} to ${formatStamp(e.end)} UTC`
  return `${kindLabel(e.kind)}: ${when} (${dur})`
}

/** One line saying when an incident happened: a span, or "since ... still going". */
export function incidentWhen(issue: VoiceQualityIssue): string {
  const eps = issue.episodes ?? []
  const first = eps[0]
  const last = eps[eps.length - 1]
  if (!first || !last) return ''
  if (issue.ongoing) return `Since ${formatStamp(last.start)} UTC, still going`
  if (eps.length === 1) return `${formatStamp(first.start)} to ${formatStamp(first.end)} UTC`
  return `${eps.length} times between ${formatStamp(first.start)} and ${formatStamp(last.end)} UTC`
}

/** Evenly spaced axis labels across the window, first and last included. */
export function axisTicks(from: string | undefined, to: string | undefined, count = 5): { leftPct: number; label: string }[] {
  const start = from ? Date.parse(from) : NaN
  const end = to ? Date.parse(to) : NaN
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start || count < 2) return []
  const out = []
  for (let i = 0; i < count; i++) {
    const t = start + ((end - start) * i) / (count - 1)
    out.push({ leftPct: (i / (count - 1)) * 100, label: stamp.format(t) })
  }
  return out
}
