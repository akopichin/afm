import { readRunStatus } from '../workspace.js';

const ENDED = new Set(['done', 'failed', 'hook_failed']);
const CANDIDATE_LIMIT = 6;

// AFM names the profile after the stage with unsafe characters replaced by "_".
const profileName = id => String(id).replace(/[^A-Za-z0-9.-]/g, '_');

function within(folder, root) {
  return folder === root || folder.startsWith(root.endsWith('/') ? root : root + '/');
}

// Only the run with the host-reported process id can own the companion; with no id (older AFM) nothing is tied.
function ownsProcess(run, entry) {
  return !Number.isSafeInteger(entry.pid) || run.pid === entry.pid;
}

// The run must own the folder and confirm it started the stage; ambiguity ties nothing, a tie never moves.
export function createInspector({ request = fetch } = {}) {
  return async function inspect(entry, runs) {
    const running = runs.filter(run => run.state === 'running');
    const candidates = entry.runKey
      ? runs.filter(run => run.key === entry.runKey)
      : running.filter(run => run.projectRoot && within(entry.cwd, run.projectRoot) && ownsProcess(run, entry));
    // Unchecked candidates make the answer non-unique.
    if (!entry.runKey && candidates.length > CANDIDATE_LIMIT) return null;
    if (entry.runKey && !candidates.length) return { ended: true };
    if (entry.runKey && candidates[0].state !== 'running') return { ended: true };
    const found = [];
    for (const run of candidates) {
      let status;
      // A silent run may be the real owner, so another answering proves nothing.
      try { status = await readRunStatus(run, request); } catch { if (!entry.runKey) return null; continue; }
      const stage = (status.stages ?? []).find(item => profileName(item.id) === entry.stagePart && item.status !== 'pending');
      if (stage) found.push({ runKey: run.key, stageId: stage.id, ended: ENDED.has(stage.status) });
    }
    return found.length === 1 ? found[0] : null;
  };
}
