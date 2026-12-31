import path from 'node:path';
import { desktopDir, Mutex, readJSON, writeAtomic } from './files.js';
import { liveMs } from './costs.js';

export const RETENTION_MS = 7 * 24 * 3600 * 1000;
export const GAP_MS = 5 * 60 * 1000;
// Last hour keeps every changed snapshot (one per SAMPLE_MS max); older ones are thinned per bucket.
export const SAMPLE_MS = 30 * 1000;
export const MAX_SAMPLES = 2000;
const RECENT_MS = 3600 * 1000;
const BUCKET_MS = 10 * 60 * 1000;
const MAX_RUNS = 50;
const FIELDS = ['elapsedMs', 'idleMs', 'workMs', 'tokens', 'usd'];

// Keyed by instance and run id so a reused port never joins histories. Gaps and resets (`gapFrom`, `breaks`)
// and unreported (null) figures are pinned, so thinning never joins non-continuous snapshots.
export class CostsHistory {
  #runs = new Map();
  #lock = new Mutex();
  #loaded;

  constructor(home) { this.file = path.join(desktopDir(home), 'costs-history.json'); }

  load() { return (this.#loaded ??= this.#read()); }

  async #read() {
    const stored = await readJSON(this.file, {});
    for (const [key, run] of Object.entries(stored.runs ?? {})) {
      if (!Array.isArray(run?.samples) || !run.samples.length) continue;
      this.#runs.set(key, stored.version === 1 ? fromVersion1(run) : { ...run, outage: run.outage ?? null });
    }
  }

  async record(entries, now, { hidePrices = false } = {}) {
    await this.load();
    let changed = false;
    // Followed runs keep their history; only others can give up a place.
    const live = new Set(entries.filter(entry => !entry.stale).map(entry => entry.key));
    for (const entry of entries) {
      const run = this.#runs.get(entry.key);
      if (entry.stale) { changed = this.#openOutage(run, now) || changed; continue; }
      if (!run && !this.#admit(live)) continue;
      changed = this.#add(entry, run, now, hidePrices) || changed;
    }
    if (this.#prune(now, live) || changed) await this.#save();
  }

  async markOutage(keys, now) {
    await this.load();
    let changed = false;
    for (const key of keys) changed = this.#openOutage(this.#runs.get(key), now) || changed;
    if (changed) await this.#save();
  }

  // With no unfollowed run to evict, the new one waits, so followed runs never push each other out.
  #admit(live) {
    if (this.#runs.size < MAX_RUNS) return true;
    const victim = this.#oldestUnfollowed(live);
    if (victim === null) return false;
    this.#runs.delete(victim);
    return true;
  }

  #oldestUnfollowed(live) {
    let victim = null;
    for (const [key, run] of this.#runs) {
      if (!live.has(key) && (victim === null || run.samples.at(-1).t < this.#runs.get(victim).samples.at(-1).t)) victim = key;
    }
    return victim;
  }

  #openOutage(run, now) {
    if (!run || run.outage !== null) return false;
    run.outage = run.samples.at(-1)?.t ?? now;
    return true;
  }

  #add(entry, existing, now, hidePrices) {
    const sample = sampleOf(entry, now, hidePrices);
    const run = existing ?? { name: entry.name, projectId: entry.projectId, startedAt: entry.startedAt, samples: [], outage: null, truncated: false };
    const last = run.samples.at(-1);
    const hadMoney = sample.usd === undefined && run.samples.some(item => item.usd !== undefined);
    if (hadMoney) run.samples.forEach(forgetMoney);
    const gapFrom = run.outage ?? (last && now - last.t > GAP_MS ? last.t : null);
    if (last && gapFrom !== null) {
      sample.gapFrom = gapFrom;
      last.pin = sample.pin = true;
    } else if (last && !markBreaks(last, sample)) {
      if (FIELDS.every(field => last[field] === sample[field]) || now - last.t < SAMPLE_MS) return hadMoney;
    }
    run.outage = null;
    Object.assign(run, { name: entry.name, projectId: entry.projectId, startedAt: entry.startedAt });
    run.samples.push(sample);
    this.#thin(run, now);
    this.#runs.set(entry.key, run);
    return true;
  }

  // The cap drops the oldest snapshots, making periods that needed them partial.
  #thin(run, now) {
    const kept = [];
    for (const [index, sample] of run.samples.entries()) {
      const next = run.samples[index + 1];
      const old = now - sample.t > RECENT_MS;
      const lastInBucket = !next || Math.floor(next.t / BUCKET_MS) !== Math.floor(sample.t / BUCKET_MS);
      if (!old || sample.pin || lastInBucket || index === 0) kept.push(sample);
    }
    if (kept.length > MAX_SAMPLES) {
      run.truncated = true;
      run.samples = kept.slice(-MAX_SAMPLES);
    } else {
      run.samples = kept;
    }
  }

  async dropMoney() {
    await this.load();
    for (const run of this.#runs.values()) run.samples.forEach(forgetMoney);
    await this.#save();
  }

  #prune(now, live = new Set()) {
    let pruned = false;
    for (const [key, run] of this.#runs) {
      const keep = run.samples.filter(sample => now - sample.t <= RETENTION_MS);
      if (keep.length === run.samples.length) continue;
      pruned = true;
      if (keep.length) Object.assign(run, { samples: keep, truncated: true });
      else this.#runs.delete(key);
    }
    while (this.#runs.size > MAX_RUNS) {
      const victim = this.#oldestUnfollowed(live);
      if (victim === null) break;
      this.#runs.delete(victim);
      pruned = true;
    }
    return pruned;
  }

  #save() {
    const runs = Object.fromEntries(this.#runs);
    // Saves rewrite the whole history, so no indentation.
    return this.#lock.run(() => writeAtomic(this.file, JSON.stringify({ version: 2, runs }) + '\n'));
  }

  keys() { return [...this.#runs.keys()]; }

  run(key) { return this.#runs.get(key) ?? null; }

  // Never falls back to an earlier reading: a figure the last snapshot lacks was unknown then.
  valueAt(key, field, to) {
    return this.#runs.get(key)?.samples.findLast(sample => sample.t <= to)?.[field] ?? null;
  }

  presentAt(key, at, following) {
    const samples = this.#runs.get(key)?.samples;
    if (!samples?.length || samples[0].t > at) return false;
    return following || at <= samples.at(-1).t + GAP_MS;
  }

  observation(key, at) {
    const run = this.#runs.get(key);
    const sample = run?.samples.findLast(item => item.t <= at);
    if (!sample) return null;
    const next = run.samples.find(item => item.t > at);
    const gap = Boolean((next?.gapFrom !== undefined && next.gapFrom < at) || (run.outage !== null && run.outage < at && !next));
    return { observedAt: sample.t, gap };
  }

  // Keeps first and last readings per bucket, so a gap does not erase older points.
  recorded(key, field, from, to, buckets) {
    const run = this.#runs.get(key);
    if (!run) return [];
    const byBucket = new Map();
    for (const sample of run.samples) {
      if (sample.t < from || sample.t > to || sample[field] == null) continue;
      const bucket = Math.min(buckets - 1, Math.floor((sample.t - from) * buckets / (to - from)));
      const pair = byBucket.get(bucket);
      if (pair) pair[1] = sample;
      else byBucket.set(bucket, [sample, sample]);
    }
    const gaps = missedStretches(run, field);
    const points = [...byBucket.values()].flatMap(([first, last]) => first === last ? [first] : [first, last]);
    return points.map((sample, i) => ({
      at: sample.t, value: sample[field],
      breakBefore: i > 0 && gaps.some(([start, end]) => start < sample.t && end > points[i - 1].t),
    }));
  }

  // `partial`: no baseline at or before `from`, or older snapshots dropped; `gaps`: unfollowed stretches not counted.
  delta(key, field, from, to) {
    return this.deltas(key, field, [[from, to]])[0];
  }

  deltas(key, field, ranges) {
    const run = this.#runs.get(key);
    if (!run) return ranges.map(() => null);
    // Slices share the same gaps, including stretches ending after the slice.
    const stretches = missedStretches(run, field);
    const ordered = run.samples.every((sample, i, samples) => i === 0 || sample.t >= samples[i - 1].t);
    return ranges.map(([from, to]) => deltaWithin(run, field, from, to, stretches, ordered));
  }
}

function afterTime(samples, time) {
  let lo = 0, hi = samples.length;
  while (lo < hi) {
    const mid = Math.floor((lo + hi) / 2);
    if (samples[mid].t <= time) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

function deltaWithin(run, field, from, to, stretches, ordered) {
  const samples = run.samples;
  const end = ordered ? afterTime(samples, to) : samples.length;
  const boundary = ordered ? afterTime(samples, Math.min(from, to)) : end;
  let base;
  for (let i = boundary - 1; i >= 0; i--) {
    const sample = samples[i];
    if (sample.t <= from && sample.t <= to && sample[field] != null) {
      base = sample;
      break;
    }
  }
  let first = base;
  let value = 0;
  let observed = false;
  let previous = base;
  let unobserved = false;
  // A host clock adjustment can leave older history out of order.
  const start = ordered && base ? afterTime(samples, base.t) : 0;
  for (let i = start; i < end; i++) {
    const sample = samples[i];
    if (!ordered && (!(sample.t <= to) || (base && !(sample.t > base.t)))) continue;
    if (sample.gapFrom !== undefined) unobserved = true;
    if (sample[field] == null) { unobserved = true; continue; }
    first ??= sample;
    if (previous && !unobserved && !sample.breaks?.includes(field)) {
      observed = true;
      value += sample[field] - previous[field];
    }
    previous = sample;
    unobserved = false;
  }
  if (!first) return null;
  const gaps = stretches.filter(([start, end]) => start < to && end > from).length;
  const covered = run.startedAt >= from && !run.truncated;
  return { value, observed, partial: !base && !covered, gaps, from: (base ?? first).t };
}

// Unobserved time, snapshots lacking the field and resets; built from all snapshots, overlaps merged.
function missedStretches(run, field) {
  const stretches = [];
  let last = null;
  let missingSince = null;
  for (const sample of run.samples) {
    if (sample.gapFrom !== undefined) stretches.push([sample.gapFrom, sample.t]);
    if (sample[field] == null) {
      missingSince ??= last?.t ?? sample.t;
      continue;
    }
    if (missingSince !== null || sample.breaks?.includes(field)) stretches.push([missingSince ?? last?.t ?? sample.t, sample.t]);
    last = sample;
    missingSince = null;
  }
  if (missingSince !== null) stretches.push([missingSince, Infinity]);
  if (run.outage !== null) stretches.push([run.outage, Infinity]);
  const joined = [];
  for (const [start, end] of stretches.sort((a, b) => a[0] - b[0])) {
    const previous = joined.at(-1);
    // Stretches that only touch stay apart.
    if (previous && start < previous[1]) previous[1] = Math.max(previous[1], end);
    else joined.push([start, end]);
  }
  return joined;
}

// Pins both snapshots where a figure goes back, appears or disappears, so thinning keeps the stretch.
function markBreaks(last, sample) {
  const breaks = FIELDS.filter(field => sample[field] != null && last[field] != null && sample[field] < last[field]);
  const switched = FIELDS.some(field => (sample[field] == null) !== (last[field] == null));
  if (breaks.length) sample.breaks = breaks;
  if (breaks.length || switched) last.pin = sample.pin = true;
  return breaks.length > 0 || switched;
}

// v1 could lose gaps or pre-reset snapshots: marked stretches are unobserved, no baseline means partial.
function fromVersion1(run) {
  const stored = new Map((run.gaps ?? []).map(gap => [gap.to, gap.from]));
  const samples = [];
  for (const { pin, breaks, gap, reset, ...sample } of run.samples) {
    const last = samples.at(-1);
    if (last && (pin || breaks || gap || reset || stored.has(sample.t))) {
      sample.gapFrom = stored.get(sample.t) ?? last.t;
      last.pin = sample.pin = true;
    } else if (last) markBreaks(last, sample);
    samples.push(sample);
  }
  return { name: run.name, projectId: run.projectId, startedAt: run.startedAt, samples, outage: run.outage ?? null, truncated: true };
}

function forgetMoney(sample) {
  delete sample.usd;
  const breaks = sample.breaks?.filter(field => field !== 'usd');
  if (breaks?.length) sample.breaks = breaks;
  else delete sample.breaks;
}

function sampleOf(entry, now, hidePrices) {
  const sample = { t: now, elapsedMs: liveMs(entry.elapsed, now), idleMs: liveMs(entry.idle, now), tokens: entry.tokens };
  sample.workMs = entry.stageWork ? liveMs(entry.stageWork, now) : null;
  if (entry.money && !hidePrices) sample.usd = entry.money.usd;
  return sample;
}
