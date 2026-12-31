import type { ReviewNote } from '../types'
import { parseAssistantActivityPage, type AssistantActivityPage } from '../types/assistant-activity'
import { toAssistantProfile, type AssistantProfile, type AssistantProfileWire } from '../types/assistant-profile'

async function postJson(url: string, body: unknown): Promise<void> {
  const response = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: body === null ? null : JSON.stringify(body),
  })

  if (!response.ok) {
    throw new Error(`POST ${url} -> ${response.status}`)
  }
}

// code — машинный код /api/flow/*, по нему UI различает конфликты.
export class FlowApiError extends Error {
  code: string | undefined
  status: number

  // reason becomes the error's message, so a form shows it as is.
  constructor(url: string, status: number, code: string | undefined, reason?: string) {
    super(reason !== undefined && reason !== '' ? reason : `${url} -> ${status}${code ? ` (${code})` : ''}`)
    this.status = status
    this.code = code
  }
}

async function flowApiError(url: string, response: Response): Promise<FlowApiError> {
  try {
    const body: unknown = await response.json()
    if (isRecord(body)) {
      return new FlowApiError(url, response.status, typeof body.error === 'string' ? body.error : undefined, typeof body.message === 'string' ? body.message : undefined)
    }
  } catch {
    /* no JSON body */
  }
  return new FlowApiError(url, response.status, undefined)
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object'
}

async function jsonRequest<T>(url: string, method: 'POST' | 'PUT', body: unknown): Promise<T> {
  const response = await fetch(url, {
    method,
    headers: { 'Content-Type': 'application/json' },
    body: body === null ? null : JSON.stringify(body),
  })

  if (!response.ok) {
    throw await flowApiError(url, response)
  }

  return response.json() as Promise<T>
}

function stageUrl(stageId: string, action: string): string {
  return `/api/stages/${encodeURIComponent(stageId)}/${action}`
}

export async function approveStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'approve'), null)
}

// approveStageExpected одобряет именно эту ревизию.
export type ApprovalSnapshot = { runId: string; revision: string; planMarkdown: string }

// Нужна capability conditional_approval.
export async function getApprovalSnapshot(stageId: string): Promise<ApprovalSnapshot> {
  const url = stageUrl(stageId, 'approval')
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body: unknown = await response.json()
  if (!isRecord(body) || typeof body.run_id !== 'string' || typeof body.revision !== 'string' || typeof body.plan_markdown !== 'string') {
    throw new FlowApiError(url, response.status, undefined, 'The server returned an unreadable plan.')
  }
  return { runId: body.run_id, revision: body.revision, planMarkdown: body.plan_markdown }
}

// Если ревизия плана изменилась: FlowApiError с кодом APPROVAL_STALE_CODE.
export async function approveStageExpected(stageId: string, snapshot: Pick<ApprovalSnapshot, 'runId' | 'revision'>): Promise<void> {
  await jsonRequest(stageUrl(stageId, 'approval'), 'POST', { run_id: snapshot.runId, expected_revision: snapshot.revision })
}

export const APPROVAL_STALE_CODE = 'approval_stale'

export async function reviseStage(stageId: string, feedback: string): Promise<void> {
  await postJson(stageUrl(stageId, 'revise'), { feedback })
}

// Клиент шлёт только имя кнопки, промпт сервер берёт из флоу.
export async function triggerStageButton(stageId: string, name: string): Promise<void> {
  await postJson(stageUrl(stageId, 'button'), { name })
}

// FSM не трогает, стадия остаётся pending. UI различает 400 и 409 по статусу.
export async function setStageNote(stageId: string, note: string): Promise<void> {
  await jsonRequest(stageUrl(stageId, 'note'), 'POST', { note })
}

export async function retryStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'retry'), null)
}

export async function pauseStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'pause'), null)
}

export async function continueStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'continue'), null)
}

export async function resetUsageLimit(provider: string): Promise<void> {
  await jsonRequest('/api/usage-limit/reset', 'POST', { provider })
}

export async function retryHookStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'retry-hook'), null)
}

export async function skipHookStage(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'skip-hook'), null)
}

// По коду answer_out_of_order DialogChannel решает, стоит ли резинхронизировать панель.
export async function answerDialog(
  stageId: string,
  phase: string,
  id: string,
  answer: string,
  fromOptions: boolean,
): Promise<void> {
  const url = stageUrl(stageId, 'dialog/answer')
  const response = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ id, phase, answer, from_options: fromOptions }),
  })
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
}

export async function cancelDialog(stageId: string): Promise<void> {
  await postJson(stageUrl(stageId, 'dialog/cancel'), null)
}

export class AttachmentUploadError extends Error {
  status: number

  constructor(status: number) {
    super(`upload attachment failed with status ${status}`)
    this.status = status
  }
}

// Возвращает только стадии, поставленные на паузу этим вызовом.
export async function pauseFlow(): Promise<{ paused_stages: string[] }> {
  return jsonRequest('/api/flow/pause', 'POST', null)
}

export async function injectNotes(stageId: string): Promise<void> {
  await postJson('/api/flow/notes/inject', { stage_id: stageId })
}

// Заметки остаются в сторе.
export async function cancelNotes(): Promise<void> {
  await postJson('/api/flow/notes/cancel', null)
}

// rev нужна для optimistic concurrency при update/delete.
export async function listNotes(): Promise<{ rev: number; notes: ReviewNote[] }> {
  const url = '/api/flow/notes'
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { rev?: number; notes?: ReviewNote[] | null }
  // A fresh store serializes an empty note list as `"notes": null`.
  return { rev: body.rev ?? 0, notes: body.notes ?? [] }
}

export type AddNoteRequest = {
  root: string
  path: string
  line: number | null
  text: string
  content_sha: string
  expected_rev: number
}

// content_sha: хэш файла на момент заметки, сервер сверяет его (stale_content).
export async function addNote(body: AddNoteRequest): Promise<{ note: ReviewNote; rev: number }> {
  return jsonRequest('/api/flow/notes', 'POST', body)
}

// expectedRev: расхождение с ревизией стора вернёт rev_conflict.
export async function updateNote(id: string, text: string, expectedRev: number): Promise<{ rev: number }> {
  return jsonRequest(`/api/flow/notes/${encodeURIComponent(id)}`, 'PUT', { text, expected_rev: expectedRev })
}

// expectedRev идёт в query: у DELETE нет тела.
export async function deleteNote(id: string, expectedRev: number): Promise<void> {
  const url = `/api/flow/notes/${encodeURIComponent(id)}?expected_rev=${expectedRev}`
  const response = await fetch(url, { method: 'DELETE' })
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
}

// --- Collaboration (helper assistants) ---

// request_id is generated client-side for idempotency.
export type AttachHelperRequest = {
  profileId: string
  title: string
  instruction: string
  mode: 'advisory' | 'required'
  trigger: 'one_shot' | 'checkpoints' | 'on_completion' | 'on_message' | 'pre_completion'
}

// Task-level actions, unlike pauseStage/continueStage which act on the stage's own agent.
function assistantTaskUrl(taskId: string, action: string): string {
  return `/api/assistants/${encodeURIComponent(taskId)}/${action}`
}

export async function pauseAssistantTask(taskId: string): Promise<void> {
  await jsonRequest(assistantTaskUrl(taskId, 'pause'), 'POST', null)
}

export async function continueAssistantTask(taskId: string): Promise<void> {
  await jsonRequest(assistantTaskUrl(taskId, 'continue'), 'POST', null)
}

export async function cancelAssistantTask(taskId: string): Promise<void> {
  await jsonRequest(assistantTaskUrl(taskId, 'cancel'), 'POST', null)
}

// The server requires a non-empty reason (400 reason_required).
export async function waiveAssistantTask(taskId: string, reason: string): Promise<void> {
  await jsonRequest(assistantTaskUrl(taskId, 'waive'), 'POST', { reason })
}

// Returns the new task id.
export async function attachAssistant(stageId: string, req: AttachHelperRequest): Promise<{ taskId: string }> {
  const body = await jsonRequest<{ task_id: string }>(stageUrl(stageId, 'assistants'), 'POST', {
    request_id: `attach-${Date.now()}-${Math.random().toString(16).slice(2)}`,
    profile_id: req.profileId,
    title: req.title,
    instruction: req.instruction,
    mode: req.mode,
    trigger: req.trigger,
  })
  return { taskId: body.task_id }
}

export type AssistantTaskWire = {
  id: string
  parent_task_id?: string
  profile_id: string
  title?: string
  mode: string
  trigger: string
  status: string
  status_reason?: string
  // 1 for a top-level task, parent+1 for each delegated level.
  depth?: number
  // Only for a checkpoints/on_completion watcher task.
  watch_passes?: number
  watch_last_checkpoint_seq?: number
  active_request_id?: string
  pending_requests?: number | string[]
  last_request_id?: string
  last_outcome?: string
  paused_by_user?: boolean
  turn?: number
  // Blocks the root stage's completion, not only its parent helper's.
  blocks_root_completion?: boolean
  // A human accepted the risk: stop rendering "blocks …" even though blocks_root_completion stays true.
  waived?: boolean
  waiver_reason?: string
  // Usage-limit park of a queued task, parsed by parseStageQuota.
  quota?: unknown
}

// Flat, parent-linked list. A 404 (capability off) is thrown; callers decide how to degrade.
export async function listStageAssistants(stageId: string): Promise<{ tasks: AssistantTaskWire[] }> {
  const url = stageUrl(stageId, 'assistants')
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { tasks?: AssistantTaskWire[] | null }
  return { tasks: body.tasks ?? [] }
}

// 404 when collaboration is off. With stageId profiles are resolved in that stage's context.
export async function listAssistantProfiles(stageId?: string): Promise<{ profiles: AssistantProfile[]; maxDepth: number; maxDepthSource: string }> {
  const url = stageId === undefined ? '/api/assistant-profiles' : `/api/assistant-profiles?stage_id=${encodeURIComponent(stageId)}`
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { profiles?: AssistantProfileWire[] | null; max_depth?: number; max_depth_source?: string }
  return {
    profiles: (body.profiles ?? []).map(toAssistantProfile),
    maxDepth: body.max_depth ?? 0,
    maxDepthSource: body.max_depth_source ?? 'default',
  }
}

export type AssistantEventWire = { seq: number; type: string; data?: unknown }

// Strictly after cursor.
export async function getAssistantTaskEvents(
  taskId: string,
  cursor: number,
): Promise<{ events: AssistantEventWire[]; nextCursor: number; hasMore: boolean }> {
  const url = `/api/assistants/${encodeURIComponent(taskId)}/events?cursor=${cursor}`
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { events?: AssistantEventWire[] | null; next_cursor?: number; has_more?: boolean }
  return { events: body.events ?? [], nextCursor: body.next_cursor ?? cursor, hasMore: body.has_more === true }
}

// No cursor is the tail; the server rejects `before` with `after`.
export type ActivityQuery = { limit?: number; before?: string; after?: string }

// 404: no activity available; 400: invalid cursor.
export async function getAssistantActivity(taskId: string, query: ActivityQuery): Promise<AssistantActivityPage> {
  const params = new URLSearchParams()
  if (query.limit !== undefined) params.set('limit', String(query.limit))
  if (query.before !== undefined) params.set('before', query.before)
  if (query.after !== undefined) params.set('after', query.after)
  const queryString = params.toString()
  const suffix = queryString !== '' ? `?${queryString}` : ''
  const url = `/api/assistants/${encodeURIComponent(taskId)}/activity${suffix}`
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  return parseAssistantActivityPage(await response.json())
}

// Only meaningful for a failed task (protocol_error).
export async function getAssistantTaskRaw(taskId: string): Promise<string> {
  const url = `/api/assistants/${encodeURIComponent(taskId)}/raw`
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { content?: string }
  return body.content ?? ''
}

export type DiscussionMessageWire = {
  id: string
  author_kind: string
  author_id?: string
  role?: string
  executor?: string
  round: number
  parent_message_id?: string
  context_version?: string
  evidence?: string[]
  body?: string
  mentions?: string[]
  interrupt?: boolean
  unanswered?: boolean
  auto_result?: boolean
  created_at: string
  // Journal seq of the post; absent from an older server cache.
  seq?: number
}

// A 404 (capability off) is thrown.
export async function listStageDiscussion(
  stageId: string,
  cursor: number,
  limit = 50,
): Promise<{ messages: DiscussionMessageWire[]; nextCursor: number; hasMore: boolean }> {
  const url = `${stageUrl(stageId, 'discussion')}?cursor=${cursor}&limit=${limit}`
  const response = await fetch(url)
  if (!response.ok) {
    throw await flowApiError(url, response)
  }
  const body = (await response.json()) as { messages?: DiscussionMessageWire[] | null; next_cursor?: number; has_more?: boolean }
  return { messages: body.messages ?? [], nextCursor: body.next_cursor ?? cursor, hasMore: body.has_more === true }
}

// Mentioned participants receive the post besides the stage agent.
export type DiscussionPost = {
  body: string
  mentions: string[]
  interrupt: boolean
}

// Never revises the stage's work; `interrupt` affects only a RUNNING stage.
export async function postStageDiscussionMessage(stageId: string, requestId: string, post: DiscussionPost): Promise<{ messageId: string }> {
  const resp = await jsonRequest<{ message_id: string }>(stageUrl(stageId, 'discussion'), 'POST', {
    request_id: requestId,
    body: post.body,
    mentions: post.mentions,
    interrupt: post.interrupt,
  })
  return { messageId: resp.message_id }
}

// --- Dynamic "add stage" dialog: preview never mutates, commit is the idempotent write ---

export type AddStageRequest = {
  kind: 'insert_before' | 'append'
  id: string
  name?: string
  command: string
  prompt: string
  target_id?: string
  // Append only: overrides the default (current sinks).
  depends_on?: string[]
  // 0 or omitted: don't check.
  expected_revision?: number
  // Idempotency key, required for /commit.
  request_id?: string
}

// extra_deps: existing stage id -> newly added dependencies. order/warnings come only from /preview.
export type AddStagePreviewView = {
  id: string
  name?: string
  command: string
  // The request still sends the raw command.
  command_name?: string
  prompt: string
  depends_on: string[] | null
  // Hidden insertion points of depends_on: the plan file whose stages each still has to add, '' once added.
  planned_in?: Record<string, string>
  extra_deps?: Record<string, string[]>
  order?: string[]
  warnings?: string[]
}

export type AddStagePreviewResponse = {
  stage: AddStagePreviewView
  graph_revision: number
}

export type AddStageCommitResponse = {
  stage: AddStagePreviewView
  graph_revision: number
}

// Rejections carry graph_mutate.go error codes.
export async function previewAddStage(req: AddStageRequest): Promise<AddStagePreviewResponse> {
  return jsonRequest('/api/run/graph/preview', 'POST', req)
}

// Resending the same request_id is safe.
export async function commitAddStage(req: AddStageRequest): Promise<AddStageCommitResponse> {
  return jsonRequest('/api/run/graph/commit', 'POST', req)
}

export async function uploadAttachment(stageId: string, file: Blob): Promise<{ path: string }> {
  const url = stageUrl(stageId, 'attachments')
  const response = await fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': file.type },
    body: file,
  })

  if (!response.ok) {
    throw new AttachmentUploadError(response.status)
  }

  return (await response.json()) as { path: string }
}
