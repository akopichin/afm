// Chrome's pipe separates messages with NUL, the broker with newline; serialized JSON contains neither.
export const MAX_MESSAGE = 8 << 20;

export class Framer {
  #buffer = '';
  constructor(separator) { this.separator = separator; }

  // A partial tail waits for the next chunk.
  push(chunk) {
    this.#buffer += chunk;
    const parts = this.#buffer.split(this.separator);
    this.#buffer = parts.pop();
    if (this.#buffer.length > MAX_MESSAGE) throw Error('CDP message exceeds the size limit.');
    return parts.filter(Boolean);
  }
}

export const pipeFramer = () => new Framer('\0');
export const lineFramer = () => new Framer('\n');
