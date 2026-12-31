import { MAX_RESULTS } from './store.js';
import { stageKey, stillUnconfirmed, unconfirmedKeys } from '../unconfirmed.js';

const TERMINAL = ['finished', 'failed', 'interrupted'];
export const EVENT_KINDS = ['question', 'approval', 'decision', 'failed', 'finished'];
// Resolved keys kept beyond visible ones; a key older than that can be reported again.
const RESOLVED_KEPT = 200;

export const isLive = snapshot => snapshot.host.state === 'connected' && !snapshot.host.error;

function pruned(seen, visible) {
  const resolved = seen.filter(key => !visible.has(key)).slice(-RESOLVED_KEPT);
  return [...resolved, ...seen.filter(key => visible.has(key))];
}

function runsOf(snapshot, scope) {
  return [...snapshot.projects.flatMap(project => project.runs.map(run => ({ run, projectId: project.id }))),
    ...snapshot.unassigned.map(run => ({ run, projectId: null }))].filter(entry => inScope(scope, entry));
}

// A reused run id on another instance is another run: an exact watch needs both.
export function inScope(scope, { run, projectId }) {
  if (scope.kind === 'run') return run.runId === scope.runId && run.instanceId === scope.instanceId;
  if (scope.kind === 'project') return projectId === scope.projectId;
  return true;
}

// A failed stage and its failed run share this key, so a run fails once.
const outcomeKey = (run, outcome) => JSON.stringify([run.instanceId, run.runId, outcome]);

// A live discovered run's outcome comes only from its own status read.
function outcomeOf(run, observed) {
  const status = run.state === 'finished' ? run.status : observed?.status?.[run.key];
  if (!run.runId || !TERMINAL.includes(status)) return null;
  return status === 'failed' ? 'failed' : 'finished';
}

function itemsOf(snapshot, scope) {
  const keys = new Set(runsOf(snapshot, scope).map(entry => entry.run.key));
  return [...snapshot.attention, ...(snapshot.observed?.notices ?? [])].filter(item => keys.has(item.runKey));
}

// Stable key, so a reconnect is not a new event; `requestAt` is opaque, never a time.
// A row without a run id is a launch not yet started.
function eventsOf(snapshot, scope) {
  const runs = runsOf(snapshot, scope);
  const byKey = new Map(runs.map(entry => [entry.run.key, entry]));
  const found = new Map();
  const add = event => { if (!found.has(event.key)) found.set(event.key, event); };
  for (const item of [...snapshot.attention, ...(snapshot.observed?.notices ?? [])]) {
    const entry = byKey.get(item.runKey);
    if (!entry || !item.requestAt) continue;
    const { run } = entry;
    const key = item.kind === 'failed' ? outcomeKey(run, 'failed') : JSON.stringify([run.instanceId, run.runId, item.stageId, item.kind, item.requestAt]);
    add({ key, kind: item.kind, entry, stageId: item.stageId, stageName: item.stageName });
  }
  for (const entry of runs) {
    const outcome = outcomeOf(entry.run, snapshot.observed);
    if (outcome) add({ key: outcomeKey(entry.run, outcome), kind: outcome, entry });
  }
  return [...found.values()];
}

// Read-only: never calls the host or a model.
export class WatchObserver {
  constructor({ store, now = () => Date.now(), onResult = () => {}, onSummaryDue = () => {}, onError = () => {} }) {
    Object.assign(this, { store, now, onResult, onSummaryDue, onError });
    // Never saved: loaded, resumed or offline-polled tasks have no entry and re-baseline silently.
    this.live = new WeakMap();
    // Run + kind of events recorded by the latest poll: those watches announce.
    this.announced = new Set();
  }

  get active() { return this.store.tasks.some(task => task.status === 'active' && task.kind !== 'repeating'); }

  // The next connected poll re-baselines and reports nothing.
  interrupt(task) { this.live.delete(task); }

  // Events before the baseline are never reported; unread runs are unknown, seeded by their first read.
  baseline(task, snapshot) {
    if (!isLive(snapshot)) return false;
    const events = eventsOf(snapshot, task.scope);
    const unavailable = new Set(snapshot.observed?.unavailable ?? []);
    this.live.set(task, {
      unknown: new Set(runsOf(snapshot, task.scope).map(entry => entry.run.key).filter(key => unavailable.has(key))),
      unconfirmed: unconfirmedKeys(itemsOf(snapshot, task.scope)),
    });
    return this.#advance(task, events);
  }

  onSnapshot(snapshot) {
    let changed = false;
    // Retries a failed write even if nothing changes.
    this.store.retry()?.catch(this.onError);
    this.announced = new Set();
    for (const task of this.store.tasks) {
      if (task.status !== 'active' || task.kind === 'repeating') continue;
      if (!isLive(snapshot)) this.interrupt(task);
      // A poll at or after the deadline collects nothing; timers then complete the task.
      else if (!this.#expired(task)) changed = this.#collect(task, snapshot) || changed;
      changed = this.#timers(task) || changed;
    }
    if (changed) this.store.save().catch(this.onError);
    return changed;
  }

  #expired(task) { return Boolean(task.deadline) && this.now() >= Date.parse(task.deadline); }

  #collect(task, snapshot) {
    if (!task.cursor.baselined || !this.live.has(task)) return this.baseline(task, snapshot);
    const events = eventsOf(snapshot, task.scope);
    const known = new Set(task.cursor.seen);
    const live = this.live.get(task);
    const { unknown } = live;
    for (const event of events) {
      const reported = !unknown.has(event.entry.run.key) && !live.unconfirmed.has(stageKey({ runKey: event.entry.run.key, stageId: event.stageId, kind: event.kind }));
      if (!known.has(event.key) && reported && task.events.includes(event.kind)) this.#record(task, event);
    }
    live.unconfirmed = stillUnconfirmed(live.unconfirmed, itemsOf(snapshot, task.scope));
    const unavailable = new Set(snapshot.observed?.unavailable ?? []);
    for (const key of unknown) if (!unavailable.has(key)) unknown.delete(key);
    return this.#advance(task, events);
  }

  // Keys no longer visible stay within the resolved horizon.
  #advance(task, events) {
    const { baselined, seen: before } = task.cursor;
    const known = new Set(before);
    const keys = events.map(event => event.key);
    const seen = pruned([...before, ...keys.filter(key => !known.has(key))], new Set(keys));
    task.cursor = { baselined: true, seen };
    return !baselined || seen.length !== before.length || seen.some((key, i) => key !== before[i]);
  }

  #record(task, event) {
    const { run } = event.entry;
    const result = { id: `${task.id}:${task.results.length}:${event.key}`, key: event.key, kind: event.kind, at: new Date(this.now()).toISOString(),
      runKey: run.key, runId: run.runId, instanceId: run.instanceId, runName: run.name ?? '', projectId: event.entry.projectId,
      stageId: event.stageId ?? null, stageName: event.stageName ?? null };
    task.results = [...task.results, result].slice(-MAX_RESULTS);
    task.unread += 1;
    this.announced.add(`${run.key}|${event.kind}`);
    this.onResult(task, result);
  }

  #timers(task) {
    const now = this.now();
    let changed = false;
    if (task.summaryAt && !task.summaryDue && !task.summaryDone && now >= Date.parse(task.summaryAt)) {
      task.summaryDue = true;
      changed = true;
      this.onSummaryDue(task);
    }
    if (task.deadline && now >= Date.parse(task.deadline)) {
      task.status = 'completed';
      changed = true;
    }
    return changed;
  }
}
