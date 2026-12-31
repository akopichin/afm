import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFile, stat } from 'node:fs/promises';
import { promisify, parseEnv } from 'node:util';
import path from 'node:path';

const exec = promisify(execFile);
const variable = /^[A-Za-z_][A-Za-z0-9_]*$/;
const reserved = /^(ELECTRON_|AFM_DESKTOP_|AFM_STAGE_BROWSER_)/;
export const validVariable = name => typeof name === 'string' && variable.test(name) && !reserved.test(name);

const STARTUP_FILES = ['.zshenv', '.zprofile', '.zshrc', '.zlogin', '.bash_profile', '.bashrc', '.profile'];
const MAX_SNAPSHOTS = 8;
// Enough to discover a redirected startup dir and survive one edit during the read.
const MAX_ATTEMPTS = 3;
const ENV_MARKER = '\0AFM_ENV\0';
const ZDOTDIR_MARKER = '\0AFM_ZDOTDIR\0';
const snapshots = new Map();
const imports = new Map();
// Bumped by refresh so a running import cannot store a stale result.
let generation = 0;
// Quit is final: nothing re-arms it.
const quit = new AbortController();

const hash = value => createHash('sha256').update(JSON.stringify(value)).digest('hex');
const fingerprint = file => stat(file).then(info => [info.mtimeMs, info.size], () => null);
const startupFiles = dirs => dirs.flatMap(dir => STARTUP_FILES.map(name => path.join(dir, name)));
const fingerprints = files => Promise.all(files.map(async file => [file, await fingerprint(file)]));
const unchanged = async watched => (await fingerprints(watched.map(([file]) => file))).every(([, current], index) => JSON.stringify(current) === JSON.stringify(watched[index][1]));

// Files the settings point to are fingerprinted per import instead (`watched`).
const snapshotKey = (environment, home, base) => hash([environment, home, Object.entries(base).sort()]);

// Files are fingerprinted before the shell starts to catch edits during the run; zsh may move `dir` (ZDOTDIR).
async function importEnvironment({ shell, file, variables }, home, base, dirs, signal) {
  const resolvedFile = file && (file.startsWith('~/') ? path.join(home, file.slice(2)) : file);
  const watched = await fingerprints([...(shell === 'none' ? [] : startupFiles(dirs)), ...(resolvedFile ? [resolvedFile] : [])]);
  let imported = {};
  let dir;
  if (shell !== 'none') {
    const executable = shell === 'zsh' && base.SHELL?.endsWith('/zsh') || shell === 'bash' && base.SHELL?.endsWith('/bash')
      ? base.SHELL : '/bin/' + shell;
    signal.throwIfAborted();
    try {
      // ZDOTDIR ends with its own NUL, so exit output of the shell is not read as part of it.
      const importing = exec(executable, ['-ic', 'printf "\\000AFM_ENV\\000"; /usr/bin/env -0; printf "\\000AFM_ZDOTDIR\\000%s\\000" "${ZDOTDIR-}"'],
        {cwd: home, env: base, timeout: 15000, maxBuffer: 1 << 20, killSignal: 'SIGKILL', signal});
      importing.child.stdin.end();
      // SIGTERM from `signal` is ignored by an interactive shell, so kill it here.
      const kill = () => importing.child.kill('SIGKILL');
      signal.addEventListener('abort', kill);
      const { stdout } = await importing.finally(() => signal.removeEventListener('abort', kill));
      const marker = stdout.lastIndexOf(ENV_MARKER);
      const redirect = stdout.indexOf(ZDOTDIR_MARKER, marker);
      const end = stdout.indexOf('\0', redirect + ZDOTDIR_MARKER.length);
      if (marker < 0 || redirect < 0 || end < 0) throw Error('Environment output is missing.');
      imported = Object.fromEntries(stdout.slice(marker + ENV_MARKER.length, redirect).split('\0')
        .filter(value => value.includes('=')).map(value => [value.slice(0, value.indexOf('=')), value.slice(value.indexOf('=') + 1)]));
      const shellDir = stdout.slice(redirect + ZDOTDIR_MARKER.length, end);
      dir = shellDir && path.resolve(home, shellDir);
    } catch {
      signal.throwIfAborted();
      throw Error('Could not load the exported environment from .' + shell + 'rc.');
    }
  }
  let extra = {};
  if (resolvedFile) {
    try { extra = parseEnv(await readFile(resolvedFile, 'utf8')); }
    catch { throw Error('Could not read the environment file selected in Desktop Settings.'); }
  }
  // Quit may have arrived while the file was read.
  signal.throwIfAborted();
  return {result: {...base, ...Object.fromEntries(Object.entries({...imported, ...extra, ...variables}).filter(([name]) => validVariable(name)))}, watched, dir};
}

// A newly found startup dir was not fingerprinted, so that run is repeated with it.
async function validatedImport(environment, home, base, dirs, signal) {
  for (let attempt = 0; attempt < MAX_ATTEMPTS; attempt++) {
    const { result, watched, dir } = await importEnvironment(environment, home, base, dirs, signal);
    const found = dir && !dirs.includes(dir);
    if (found) dirs = [...dirs, dir];
    const kept = !found && await unchanged(watched);
    // Quit may have arrived while the files were checked.
    signal.throwIfAborted();
    if (kept) return {result, watched, dirs};
  }
  throw Error('Shell startup files kept changing while the environment was loading. Try again.');
}

// Shared by concurrent callers; failures are not kept. Callers get a copy.
export async function desktopEnvironment(prefs, home, base = process.env) {
  const { environment } = await prefs.get();
  const key = snapshotKey(environment, home, base);
  const kept = snapshots.get(key);
  if (kept && await unchanged(kept.watched)) return {...kept.result};
  let running = imports.get(key);
  if (!running) {
    const started = generation;
    const dirs = kept?.dirs ?? [...new Set([home, base.ZDOTDIR && path.resolve(home, base.ZDOTDIR)].filter(Boolean))];
    running = validatedImport(environment, home, base, dirs, quit.signal).then(entry => {
      if (quit.signal.aborted) throw quit.signal.reason;
      if (started === generation) {
        if (snapshots.size >= MAX_SNAPSHOTS) snapshots.clear();
        snapshots.set(key, entry);
      }
      return entry;
    }).finally(() => { if (imports.get(key) === running) imports.delete(key); });
    imports.set(key, running);
  }
  return {...(await running).result};
}

export function refreshEnvironment() {
  generation++;
  snapshots.clear();
  imports.clear();
}

// No new shell starts afterwards; a kept result is still returned.
export function stopEnvironmentImports() {
  quit.abort(Error('Desktop is quitting, so the shell environment was not loaded.'));
}
