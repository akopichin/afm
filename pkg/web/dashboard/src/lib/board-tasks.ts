// The one projection of the board into tasks. Typed tasks come from the server; a legacy task is a "task/<slug>"
// key with reports under "<key>/<alias>". Only roster agents' reports drive its status, so the operator cannot.

import type { MeshBoardEntry, MeshBoardSnapshot, MeshBoardTask, MeshBoardTaskAssignment, MeshParticipant } from '../api/mesh-client'

export type BoardTaskStatus = 'todo' | 'in_progress' | 'done'

type ReportMarker = 'in_progress' | 'done'

// marker: text starts with a status marker; claimant: an agent's such report, counts toward status.
export type BoardReport = {
  entry: MeshBoardEntry
  marker: ReportMarker | null
  claimant: boolean
}

// Legacy state comes from the "in progress:" / "done:" marker; a claimant is never merely 'assigned'.
export type BoardAssignee = {
  id: string
  state: 'assigned' | 'in_progress' | 'done'
}

export type BoardTask = {
  key: string
  // Legacy task only.
  entry?: MeshBoardEntry
  text?: string
  status: BoardTaskStatus
  assignees: BoardAssignee[]
  // Agents' latest report plus every non-agent entry, oldest first; empty on typed.
  reports: BoardReport[]
  author: string
  // A legacy task splits them out of its text.
  title: string
  description: string
  // Typed only.
  note?: string
  // The expectedVersion of a typed update.
  version: number
  // Absent on legacy.
  assignments?: MeshBoardTaskAssignment[]
  history?: MeshBoardTaskAssignment[]
}

// The form publishes "<title> — <details>"; agents may omit details.
const TITLE_SEPARATOR = ' — '

export function splitTaskText(text: string): { title: string; description: string } {
  const at = text.indexOf(TITLE_SEPARATOR)
  if (at < 0) return { title: text, description: '' }
  return { title: text.slice(0, at), description: text.slice(at + TITLE_SEPARATOR.length) }
}

const TASK_PREFIX = 'task/'
const AGENT_KINDS: ReadonlySet<string> = new Set(['stage_agent', 'helper', 'run_agent', 'side_agent'])

function isTaskKey(key: string): boolean {
  return key.startsWith(TASK_PREFIX) && key.length > TASK_PREFIX.length && !key.includes('/', TASK_PREFIX.length)
}

function markerOf(text: string): ReportMarker | null {
  if (/^in progress:/i.test(text)) return 'in_progress'
  if (/^done:/i.test(text)) return 'done'
  return null
}

// "<parent>/<alias>" -> "<parent>". A task is never a report, even if a fact's key prefixes it.
function reportParentKey(entry: MeshBoardEntry): string | undefined {
  if (isTaskKey(entry.key)) return undefined
  const slash = entry.key.lastIndexOf('/')
  if (slash <= 0 || slash === entry.key.length - 1) return undefined
  return entry.key.slice(0, slash)
}

// One level: hidden only under a parent that is itself shown, so no entry is lost.
export function boardTopLevel(entries: MeshBoardEntry[]): MeshBoardEntry[] {
  const shown = new Set<string>()
  // Parent keys are shorter, so short-to-long decides parents first.
  for (const e of [...entries].sort((a, b) => a.key.length - b.key.length)) {
    const parent = reportParentKey(e)
    if (parent === undefined || !shown.has(parent)) shown.add(e.key)
  }
  return entries.filter((e) => shown.has(e.key))
}

export function boardReportsOf(entry: MeshBoardEntry, entries: MeshBoardEntry[]): MeshBoardEntry[] {
  return entries.filter((e) => reportParentKey(e) === entry.key)
}

// Direct "task/<slug>" keys only.
export function boardTaskCount(entries: MeshBoardEntry[]): number {
  return entries.filter((e) => isTaskKey(e.key)).length
}

function taskReports(task: MeshBoardEntry, entries: MeshBoardEntry[], agentIds: ReadonlySet<string>): BoardReport[] {
  const children = boardReportsOf(task, entries)
  // Non-agents cannot claim, so all their entries stay visible.
  const latestByAgent = new Map<string, MeshBoardEntry>()
  for (const e of children) {
    const prev = latestByAgent.get(e.author_id)
    if (agentIds.has(e.author_id) && (prev === undefined || e.seq > prev.seq)) latestByAgent.set(e.author_id, e)
  }
  return children
    .filter((e) => !agentIds.has(e.author_id) || latestByAgent.get(e.author_id) === e)
    .sort((a, b) => a.seq - b.seq)
    .map((entry) => {
      const marker = markerOf(entry.status)
      return { entry, marker, claimant: marker !== null && agentIds.has(entry.author_id) }
    })
}

function taskStatus(claimants: BoardReport[]): BoardTaskStatus {
  if (claimants.length === 0) return 'todo'
  return claimants.every((r) => r.marker === 'done') ? 'done' : 'in_progress'
}

export function boardTasks(entries: MeshBoardEntry[], participants: MeshParticipant[]): BoardTask[] {
  const agentIds = new Set(participants.filter((p) => AGENT_KINDS.has(p.kind)).map((p) => p.id))
  return entries
    .filter((e) => isTaskKey(e.key))
    .map((entry) => {
      const reports = taskReports(entry, entries, agentIds)
      const claimants = reports.filter((r) => r.claimant)
      return {
        key: entry.key,
        entry,
        text: entry.status,
        status: taskStatus(claimants),
        assignees: claimants.map((r) => ({ id: r.entry.author_id, state: r.marker === 'in_progress' ? 'in_progress' : 'done' })),
        reports,
        author: entry.author_id,
        ...splitTaskText(entry.status),
        version: entry.version,
      }
    })
}

// The result once done, else progress.
export function assignmentText(a: MeshBoardTaskAssignment): string | undefined {
  return a.result || a.progress || undefined
}

// Across active and ended assignments.
function latestNote(assignments: MeshBoardTaskAssignment[]): string | undefined {
  let latest: MeshBoardTaskAssignment | undefined
  for (const a of assignments) {
    if (assignmentText(a) === undefined) continue
    if (latest === undefined || (a.reported_seq ?? 0) > (latest.reported_seq ?? 0)) latest = a
  }
  return latest === undefined ? undefined : assignmentText(latest)
}

export function taskFromView(view: MeshBoardTask): BoardTask {
  return {
    key: view.key,
    status: view.status,
    assignees: view.assignments.map((a) => ({ id: a.participant_id, state: a.state })),
    reports: [],
    author: view.author_id,
    title: view.title,
    description: view.description ?? '',
    note: latestNote([...view.assignments, ...(view.history ?? [])]),
    version: view.version,
    assignments: view.assignments,
    history: view.history,
  }
}

export function boardTasksOf(board: MeshBoardSnapshot, participants: MeshParticipant[]): BoardTask[] {
  return board.typedTasks ? board.tasks.map(taskFromView) : boardTasks(board.entries, participants)
}

export function boardTaskCountOf(board: MeshBoardSnapshot): number {
  return board.typedTasks ? board.tasks.length : boardTaskCount(board.entries)
}

// With typed tasks the "task/" keys are task storage, so only facts remain.
export function boardTopLevelOf(board: Pick<MeshBoardSnapshot, 'entries' | 'typedTasks'>): MeshBoardEntry[] {
  const entries = board.typedTasks ? board.entries.filter((e) => !e.key.startsWith(TASK_PREFIX)) : board.entries
  return boardTopLevel(entries)
}
