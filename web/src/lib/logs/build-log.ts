/** The stock image marks already-masked workflow output before relaying it. */
const PREFIX = 'ZOOMIES_BUILD_LOG ';
const VERSION = 'ZOOMIES_BUILD_LOG_V1';

/**
 * Where the viewer writes that the stream reopened.
 *
 * The relay sends its backlog again from the top on every reopen, so the lines
 * after this one may repeat lines above it. The raw tab shows the marker as it
 * is; the build log keeps only prefixed lines and would have dropped it, leaving
 * the repeat in the scrollback and in the saved file with nothing to explain it.
 * One definition, so what the viewer writes and what the build log recognises
 * cannot drift apart.
 */
const RECONNECT_MARKER = '-- reconnected to the log stream --';
const RECONNECT_LINE = `\x1b[2m${RECONNECT_MARKER}\x1b[0m`;
export const RECONNECT_NOTICE = `\r\n${RECONNECT_LINE}\r\n`;

/**
 * Joins a reopened stream to what the viewer already holds.
 *
 * The replay is the end of the same log, so it begins with lines already shown
 * and carries on past them: those are swallowed and only the rest is given back.
 * Where the two do not meet (more was written than the replay holds, or the
 * relay had dropped some), the notice marks the seam and nothing is hidden.
 */
export class Rejoin {
  #kept: string;
  /** Where in `#kept` the replay may have begun, and how much of it agrees from there. */
  #at = 0;
  #agreed = 0;
  /** The last line start worth trying. */
  #last = 0;
  #got = '';
  /** `#got` by character: indexing a string that has just grown copies all of it. */
  #codes: number[] = [];
  /** For each length of `#got`, how much of its end is also its beginning. */
  #border = [0, 0];
  /** The carriage return a chunk ended with, until the next says what follows it. */
  #cr = '';
  #joined: boolean;

  constructor(kept: string) {
    this.#kept = kept;
    this.#joined = kept === '';
    // A line or two in common, a blank one say, is a coincidence and not a join.
    this.#last = kept.length;
    for (let line = 0; line < 3; line += 1)
      this.#last = this.#last > 1 ? kept.lastIndexOf('\n', this.#last - 2) + 1 : 0;
  }

  take(chunk: string): string {
    if (this.#joined) return chunk;
    // What is kept has bare newlines, and a chunk can end between the two characters.
    let fresh = this.#cr + chunk;
    this.#cr = fresh.endsWith('\r') ? '\r' : '';
    if (this.#cr) fresh = fresh.slice(0, -1);
    fresh = fresh.replaceAll('\r\n', '\n');
    this.#got += fresh;
    this.#grow(fresh);
    this.#search();
    // The longest overlap still possible; it is settled once the replay is past it.
    if (this.#agreed === this.#codes.length) return '';
    this.#joined = true;
    this.#codes = this.#border = [];
    const shown =
      this.#at > this.#last ? RECONNECT_NOTICE + this.#got : this.#got.slice(this.#agreed);
    return shown + this.#cr;
  }

  #grow(fresh: string): void {
    const codes = this.#codes;
    const border = this.#border;
    for (let i = 0; i < fresh.length; i += 1) {
      const code = fresh.charCodeAt(i);
      const length = codes.push(code);
      if (length === 1) continue;
      let same = border[length - 1]!;
      while (same > 0 && codes[same] !== code) same = border[same]!;
      border[length] = codes[same] === code ? same + 1 : 0;
    }
  }

  /**
   * Knuth, Morris and Pratt's search. Trying each line start afresh compared the
   * whole replay again for every one, and a job that prints one line over and
   * over while it waits makes every line a likely start: that held the tab still
   * for seconds.
   */
  #search(): void {
    const kept = this.#kept;
    while (
      this.#at <= this.#last &&
      this.#agreed < this.#codes.length &&
      this.#at + this.#agreed < kept.length
    ) {
      if (kept.charCodeAt(this.#at + this.#agreed) === this.#codes[this.#agreed]) {
        this.#agreed += 1;
        continue;
      }
      do {
        if (this.#agreed === 0) {
          this.#at = kept.indexOf('\n', this.#at) + 1 || kept.length;
        } else {
          const border = this.#border[this.#agreed]!;
          this.#at += this.#agreed - border;
          this.#agreed = border;
        }
      } while (this.#at <= this.#last && kept[this.#at - 1] !== '\n');
    }
  }
}

export class BuildLog {
  #partial = '';
  #lines: string[] = [];
  #limit: number;
  supported = false;
  lineCount = 0;

  constructor(limit: number) {
    this.#limit = limit;
  }

  push(chunk: string): string {
    const lines = (this.#partial + chunk).split('\n');
    this.#partial = lines.pop() ?? '';
    const output: string[] = [];
    for (const raw of lines) {
      const line = raw.replace(/\r$/, '');
      if (line === VERSION) this.supported = true;
      if (line === RECONNECT_LINE) {
        // A seam separates something from something. Before any build output
        // there is nothing above it, and a lone seam would hide the waiting
        // message and switch on Save log for a file of one line about the
        // connection.
        if (this.#lines.length > 0 || output.length > 0)
          output.push(`##[debug]${RECONNECT_MARKER}`);
        continue;
      }
      if (/^\[log stream fell behind, \d+ bytes dropped\]$/.test(line)) {
        output.push(`##[warning]${line}. Open GitHub for the complete build log.`);
      }
      if (line.startsWith("zoomies: could not open this runner's log stream: ")) {
        output.push(`##[error]${line}`);
      }
      if (!line.startsWith(PREFIX)) continue;
      this.supported = true;
      output.push(line.slice(PREFIX.length));
    }
    this.lineCount += output.length;
    for (const line of output) this.#lines.push(line);
    if (this.#lines.length > this.#limit) {
      this.#lines.splice(0, this.#lines.length - this.#limit);
    }
    return output.length ? output.join('\n') + '\n' : '';
  }

  replay(): string {
    return this.#lines.length ? this.#lines.join('\n') + '\n' : '';
  }

  clear(): void {
    this.#lines = [];
    this.lineCount = 0;
  }
}

/** Runner control tags become readable headings and severity labels. */
export function formatBuildLog(text: string, colour = true): string {
  return text.replace(
    /^##\[(group|endgroup|command|error|warning|notice|debug)\](.*)$/gm,
    (_tag, kind: string, message: string) => {
      if (kind === 'endgroup') return '';
      const label = kind === 'error' ? 'Error: ' : kind === 'warning' ? 'Warning: ' : '';
      const plain = kind === 'command' ? `$ ${message}` : label + message;
      if (!colour) return plain;
      const code =
        kind === 'group'
          ? '1'
          : kind === 'error'
            ? '31'
            : kind === 'warning'
              ? '33'
              : kind === 'command' || kind === 'debug'
                ? '2'
                : '0';
      return `\x1b[${code}m${plain}\x1b[0m`;
    },
  );
}
