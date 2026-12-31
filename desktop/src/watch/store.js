import path from 'node:path';
import { desktopDir, Mutex, readJSON, writeJSON } from '../files.js';

const MAX_TASKS = 50;
export const MAX_RESULTS = 200;

// Kept apart from the chat so /clear never touches them. Memory is the truth; writes always save the latest list.
export class WatchStore {
  // `onChange` runs on every save, not only on a window's own actions.
  constructor(home, onChange = () => {}) {
    this.onChange = onChange;
    this.file = path.join(desktopDir(home), 'watch-tasks.json');
    this.lock = new Mutex();
    this.tasks = [];
    this.pending = Promise.resolve();
    this.version = 0;
    this.writing = 0;
    // Stays set after a failed write so it is retried.
    this.dirty = false;
  }

  async load() {
    const stored = await readJSON(this.file, {});
    this.tasks = Array.isArray(stored?.tasks) ? stored.tasks.filter(task => task && typeof task.id === 'string') : [];
    return this.tasks;
  }

  get(id) { return this.tasks.find(task => task.id === id) ?? null; }

  add(task) {
    if (this.tasks.length >= MAX_TASKS) {
      const finished = this.tasks.find(item => item.status === 'stopped' || item.status === 'completed');
      if (!finished) throw Error(`At most ${MAX_TASKS} watch tasks can exist. Stop one first.`);
      this.tasks = this.tasks.filter(item => item !== finished);
    }
    this.tasks.push(task);
    return task;
  }

  // Rejects if the last write failed, so Quit and tests see real storage state.
  flush() { return this.pending; }

  save() {
    const version = ++this.version;
    this.dirty = true;
    this.writing += 1;
    this.pending = this.lock.run(async () => {
      try {
        await writeJSON(this.file, { tasks: this.tasks });
        if (version === this.version) this.dirty = false;
      } finally {
        this.writing -= 1;
      }
    });
    this.pending.catch(() => {});
    this.onChange();
    return this.pending;
  }

  // No-op while a write is running or the file is current.
  retry() { return this.dirty && !this.writing ? this.save() : null; }
}
