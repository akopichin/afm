// Ground truth for the wire types are the Go JSON tags (pkg/agentcomm/types.go, pkg/server/mesh.go).

export class MeshApiError extends Error {
  status: number
  code: string | undefined

  // reason becomes the error's message, so a form shows it as is.
  constructor(url: string, status: number, code: string | undefined, reason?: string) {
    super(reason !== undefined && reason !== '' ? reason : `${url} -> ${status}${code ? ` (${code})` : ''}`)
    this.name = 'MeshApiError'
    this.status = status
    this.code = code
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object'
}

async function apiError(url: string, response: Response): Promise<MeshApiError> {
  try {
    const body: unknown = await response.json()
    if (isRecord(body)) {
      const code = typeof body.error === 'string' ? body.error : undefined
      const reason = typeof body.message === 'string' ? body.message : undefined
      return new MeshApiError(url, response.status, code, reason)
    }
  } catch {
    // not JSON — the status alone
  }
  return new MeshApiError(url, response.status, undefined)
}

async function meshGet<T>(url: string): Promise<T> {
  const response = await fetch(url)
  if (!response.ok) throw await apiError(url, response)
  return response.json() as Promise<T>
}

async function meshPost<T>(url: string, body: unknown): Promise<T> {
  const response = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!response.ok) throw await apiError(url, response)
  return response.json() as Promise<T>
}

// --- Wire types ---

export type MeshParticipant = {
  id: string
  kind: string
  scope: string
  alias?: string
  display_name?: string
  stage_id?: string
  reachable: boolean
  unreachable_reason?: string
  // What a run agent or helper is doing now (working, waiting, idle, paused, done).
  activity?: string
  // readonly_enforcement ("os" | "none"): current for a live task, as run for a finished one; admitted_* is from
  // admission. Server-derived; absent for the user, the Side agent and script stages.
  command?: string
  // Absent from an older server.
  command_name?: string
  readonly_enforcement?: string
  admitted_readonly_enforcement?: string
}

export type MeshThreadBudgets = {
  max_messages?: number
}

export type MeshThread = {
  id: string
  title?: string
  scope: string
  members: string[]
  status: string
  budgets?: MeshThreadBudgets
  // Absent for older and run-level threads.
  origin_stage?: string
}

// Keyed by thread id.
export type MeshThreadSummary = {
  last_message?: {
    id: string
    seq: number
    created_at: string
    sender_id: string
    preview: string
  }
  last_other_message_seq: number
  // Newest message an agent explicitly sent to the human. Optional only for older fixtures.
  last_agent_to_user_message_seq?: number
  title_seq: number
}

export type MeshThreadSummaries = Record<string, MeshThreadSummary>

export type MeshMessage = {
  id: string
  thread_id: string
  sender_id: string
  recipient_ids: string[]
  kind: string
  in_reply_to?: string
  body: string
  artifact_refs?: string[]
  // afm posted this as an agent's turn result; it wakes nobody.
  auto_result?: boolean
  // Durable undeliverable receipt for this message.
  side_agent_failed?: boolean
  seq: number
  created_at: string
}

export type MeshMessagePage = {
  messages: MeshMessage[]
  next_cursor: number
}

// Messages in journal order.
export type MeshStageMessagePage = {
  messages: MeshMessage[]
  threads: MeshThread[]
  next_cursor: number
  has_more: boolean
}

export type MeshBoardEntry = {
  author_id: string
  key: string
  version: number
  status: string
  artifact_refs?: string[]
  seq: number
  ts: string
}

export type MeshBoardTaskStatus = 'todo' | 'in_progress' | 'done'
export type MeshAssignmentState = 'assigned' | 'in_progress' | 'done'

// ended is set only on history rows.
export type MeshBoardTaskAssignment = {
  id: string
  participant_id: string
  state: MeshAssignmentState
  assigned_by: string
  progress?: string
  result?: string
  artifact_refs?: string[]
  assigned_seq: number
  started_seq?: number
  completed_seq?: number
  // Seq of the latest progress or done report.
  reported_seq?: number
  ended?: 'released' | 'reopened'
  ended_by?: string
  end_reason?: string
  ended_seq?: number
}

// assignments are the active ones; history (released, reopened) is oldest first.
export type MeshBoardTask = {
  key: string
  author_id: string
  coordinator_id?: string
  title: string
  description?: string
  version: number
  generation: number
  assignments: MeshBoardTaskAssignment[]
  history?: MeshBoardTaskAssignment[]
  created_seq: number
  updated_seq: number
  created_at: string
  updated_at: string
  status: MeshBoardTaskStatus
}

// typedTasks false: tasks is empty and tasks are the legacy "task/<slug>" entries.
export type MeshBoardSnapshot = { entries: MeshBoardEntry[]; tasks: MeshBoardTask[]; typedTasks: boolean }

export type BoardTaskReceipt = {
  key: string
  version: number
  status: MeshBoardTaskStatus
  assignment_id?: string
  seq: number
  message_id?: string
  thread_id?: string
  // Why the coordinator was not told; the change itself committed.
  notice_skipped?: string
}

export type MeshSendReceipt = {
  message_id: string
  seq: number
  // The server picks or opens it for a send without one.
  thread_id?: string
}

export type MeshAttachAndSendResult = {
  task_id: string
  participant_id: string
  thread_id: string
  message_id?: string
  // Available before the roster poll has it.
  participant?: MeshParticipant
}

export type MeshLoopStatus = 'active' | 'stopped' | 'ended'

export type MeshLoop = {
  // Short id (L1, L2…) in creation order.
  id: string
  creator_id: string
  target_id: string
  // Short label such as "5m".
  every: string
  // Absent for a loop an agent made for the run.
  origin_stage?: string
  until_stage?: string
  status: MeshLoopStatus
  // Present only while the loop is active.
  next_tick_at?: string
  end_reason?: string
}

// For a caller that must hold one id across retries.
export function genMeshRequestId(prefix: string): string {
  return `${prefix}-${Date.now()}-${Math.random().toString(16).slice(2)}`
}

// A 404 means mesh is off; callers hide the Team tab instead of failing.
export async function listMeshParticipants(): Promise<{ participants: MeshParticipant[] }> {
  const body = await meshGet<{ participants?: MeshParticipant[] | null }>('/api/mesh/participants')
  return { participants: body.participants ?? [] }
}

export async function listMeshThreads(): Promise<{ threads: MeshThread[]; summaries: MeshThreadSummaries }> {
  const body = await meshGet<{ threads?: MeshThread[] | null; summaries?: Record<string, Partial<MeshThreadSummary>> | null }>('/api/mesh/threads')
  const summaries: MeshThreadSummaries = Object.fromEntries(
    Object.entries(body.summaries ?? {}).map(([id, summary]) => [id, {
      ...(summary.last_message === undefined ? {} : { last_message: summary.last_message }),
      last_other_message_seq: summary.last_other_message_seq ?? 0,
      last_agent_to_user_message_seq: summary.last_agent_to_user_message_seq ?? 0,
      title_seq: summary.title_seq ?? 0,
    }]),
  )
  return { threads: body.threads ?? [], summaries }
}

export async function getMeshThread(threadId: string, cursor = 0, limit = 0): Promise<MeshMessagePage> {
  const params = new URLSearchParams()
  if (cursor > 0) params.set('cursor', String(cursor))
  if (limit > 0) params.set('limit', String(limit))
  const qs = params.toString()
  const url = `/api/mesh/threads/${encodeURIComponent(threadId)}${qs ? `?${qs}` : ''}`
  const body = await meshGet<{ messages?: MeshMessage[] | null; next_cursor?: number }>(url)
  return { messages: body.messages ?? [], next_cursor: body.next_cursor ?? cursor }
}

// cursor is the seq of the last message read.
export async function getStageMessages(stageId: string, cursor: number, limit: number): Promise<MeshStageMessagePage> {
  const url = `/api/mesh/stages/${encodeURIComponent(stageId)}/messages?cursor=${cursor}&limit=${limit}`
  const body = await meshGet<Partial<Omit<MeshStageMessagePage, 'messages' | 'threads'>> & { messages?: MeshMessage[] | null; threads?: MeshThread[] | null }>(url)
  return { messages: body.messages ?? [], threads: body.threads ?? [], next_cursor: body.next_cursor ?? cursor, has_more: body.has_more === true }
}

// notify: participants messaged about the new entry; sent only when non-empty.
export async function publishMeshBoard(req: { requestId: string; key: string; status: string; notify?: string[] }): Promise<MeshBoardEntry> {
  const body: Record<string, unknown> = { request_id: req.requestId, key: req.key, status: req.status }
  if (req.notify !== undefined && req.notify.length > 0) body.notify = req.notify
  return meshPost<MeshBoardEntry>('/api/mesh/board', body)
}

// An empty key returns every entry.
export async function getMeshBoard(key = ''): Promise<MeshBoardSnapshot> {
  const url = key === '' ? '/api/mesh/board' : `/api/mesh/board?key=${encodeURIComponent(key)}`
  const body = await meshGet<{ entries?: MeshBoardEntry[] | null; typed_tasks?: boolean; tasks?: MeshBoardTask[] | null }>(url)
  return { entries: body.entries ?? [], tasks: body.tasks ?? [], typedTasks: body.typed_tasks === true }
}

// Only the fields the action uses are sent. requestId makes a retry idempotent.
export type PostMeshTaskRequest = {
  requestId: string
  action: string
  key: string
  expectedVersion?: number
  assignmentId?: string
  to?: string
  title?: string
  description?: string
  coordinator?: string
  text?: string
  artifactRefs?: string[]
}

export async function postMeshTask(req: PostMeshTaskRequest): Promise<BoardTaskReceipt> {
  const body: Record<string, unknown> = { request_id: req.requestId, action: req.action, key: req.key }
  if (req.expectedVersion !== undefined) body.expected_version = req.expectedVersion
  if (req.assignmentId !== undefined) body.assignment_id = req.assignmentId
  if (req.to !== undefined) body.to = req.to
  if (req.title !== undefined) body.title = req.title
  if (req.description !== undefined) body.description = req.description
  if (req.coordinator !== undefined) body.coordinator = req.coordinator
  if (req.text !== undefined) body.text = req.text
  if (req.artifactRefs !== undefined) body.artifact_refs = req.artifactRefs
  return meshPost<BoardTaskReceipt>('/api/mesh/tasks', body)
}

export type OpenMeshThreadRequest = {
  requestId: string
  title: string
  scope: 'stage' | 'run'
  memberIds: string[]
  maxMessages?: number
  // The thread shows in this stage's feed.
  originStage?: string
}

// The server adds the human operator, so callers need not list their own id.
export async function openMeshThread(req: OpenMeshThreadRequest): Promise<MeshThread> {
  return meshPost<MeshThread>('/api/mesh/threads', {
    request_id: req.requestId,
    title: req.title,
    scope: req.scope,
    member_ids: req.memberIds,
    ...(req.maxMessages !== undefined ? { max_messages: req.maxMessages } : {}),
    ...(req.originStage !== undefined ? { origin_stage: req.originStage } : {}),
  })
}

export type MeshThreadTitleReceipt = { title: string; title_seq: number }

export async function updateMeshThreadTitle(
  threadId: string,
  req: { requestId: string; title: string; expectedTitleSeq: number },
): Promise<MeshThreadTitleReceipt> {
  return meshPost<MeshThreadTitleReceipt>(`/api/mesh/threads/${encodeURIComponent(threadId)}/topic`, {
    request_id: req.requestId,
    title: req.title,
    expected_title_seq: req.expectedTitleSeq,
  })
}

export type SendMeshMessageRequest = {
  requestId: string
  recipientIds: string[]
  kind?: string
  inReplyTo?: string
  body: string
  artifactRefs?: string[]
}

// The server overwrites any thread_id in the body, so none is sent.
export async function sendMeshMessage(threadId: string, req: SendMeshMessageRequest): Promise<MeshSendReceipt> {
  return meshPost<MeshSendReceipt>(`/api/mesh/threads/${encodeURIComponent(threadId)}/messages`, {
    request_id: req.requestId,
    recipient_ids: req.recipientIds,
    kind: req.kind ?? 'message',
    ...(req.inReplyTo !== undefined ? { in_reply_to: req.inReplyTo } : {}),
    body: req.body,
    ...(req.artifactRefs !== undefined ? { artifact_refs: req.artifactRefs } : {}),
  })
}

export type SendMeshMessageToRequest = {
  requestId: string
  // Ids or aliases, with or without "@".
  recipientIds: string[]
  inReplyTo?: string
  body: string
  // The conversation shows in that stage's feed.
  originStage?: string
}

// The server continues the open conversation or opens one. A retry with the same requestId returns the first receipt.
export async function sendMeshMessageTo(req: SendMeshMessageToRequest): Promise<MeshSendReceipt> {
  return meshPost<MeshSendReceipt>('/api/mesh/messages', {
    request_id: req.requestId,
    recipient_ids: req.recipientIds,
    kind: 'message',
    ...(req.inReplyTo !== undefined ? { in_reply_to: req.inReplyTo } : {}),
    body: req.body,
    ...(req.originStage !== undefined ? { origin_stage: req.originStage } : {}),
  })
}

export type AddMeshLoopRequest = {
  requestId: string
  // Gets the prompt on every tick.
  target: string
  // Go duration such as "5m".
  every: string
  prompt: string
  // The loop ends when this stage ends.
  untilStage?: string
  // The loop stays shown in this Feed.
  originStage?: string
}

// Committed durably; a retry with the same requestId returns the original loop.
export async function addMeshLoop(req: AddMeshLoopRequest): Promise<MeshLoop> {
  return meshPost<MeshLoop>('/api/mesh/loop', {
    request_id: req.requestId,
    action: 'add',
    target: req.target,
    every: req.every,
    prompt: req.prompt,
    ...(req.untilStage !== undefined ? { until_stage: req.untilStage } : {}),
    ...(req.originStage !== undefined ? { origin_stage: req.originStage } : {}),
  })
}

export async function stopMeshLoop(req: { requestId: string; loopId: string }): Promise<MeshLoop> {
  return meshPost<MeshLoop>('/api/mesh/loop', { request_id: req.requestId, action: 'stop', loop_id: req.loopId })
}

export async function listMeshLoops(): Promise<{ loops: MeshLoop[] }> {
  const body = await meshGet<{ loops?: MeshLoop[] | null }>('/api/mesh/loops')
  return { loops: body.loops ?? [] }
}

export type AttachAndSendMeshRequest = {
  requestId: string
  profileId: string
  scope?: 'stage' | 'run'
  stageId?: string
  mode?: string
  title?: string
  instruction?: string
  firstMessage?: string
  recipientIds?: string[]
  // For a run agent: the stage whose feed shows its first conversation.
  originStage?: string
}

// The server attaches and sends atomically; callers never compose the two.
export async function attachAndSendMesh(req: AttachAndSendMeshRequest): Promise<MeshAttachAndSendResult> {
  return meshPost<MeshAttachAndSendResult>('/api/mesh/attach-and-send', {
    request_id: req.requestId,
    profile_id: req.profileId,
    ...(req.scope !== undefined ? { scope: req.scope } : {}),
    ...(req.stageId !== undefined ? { stage_id: req.stageId } : {}),
    ...(req.mode !== undefined ? { mode: req.mode } : {}),
    ...(req.title !== undefined ? { title: req.title } : {}),
    ...(req.instruction !== undefined ? { instruction: req.instruction } : {}),
    ...(req.firstMessage !== undefined ? { first_message: req.firstMessage } : {}),
    ...(req.recipientIds !== undefined ? { recipient_ids: req.recipientIds } : {}),
    ...(req.originStage !== undefined ? { origin_stage: req.originStage } : {}),
  })
}
