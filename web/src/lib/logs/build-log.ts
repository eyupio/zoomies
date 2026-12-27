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
  /** Where in `#kept` the replay may have begun: line starts, the earliest first. */
  #starts: number[] = [];
  #next = 0;
  #got = '';
  /** The carriage return a chunk ended with, until the next says what follows it. */
  #cr = '';
  #joined: boolean;

  constructor(kept: string) {
    this.#kept = kept;
    this.#joined = kept === '';
    for (let at = 0; at >= 0 && at < kept.length; at = kept.indexOf('\n', at) + 1 || -1)
      this.#starts.push(at);
    // A line or two in common, a blank one say, is a coincidence and not a join.
    this.#starts = this.#starts.filter((_, i, all) => i === 0 || i < all.length - 2);
  }

  take(chunk: string): string {
    if (this.#joined) return chunk;
    // What is kept has bare newlines, and a chunk can end between the two characters.
    let fresh = this.#cr + chunk;
    this.#cr = fresh.endsWith('\r') ? '\r' : '';
    if (this.#cr) fresh = fresh.slice(0, -1);
    fresh = fresh.replaceAll('\r\n', '\n');
    const before = this.#got.length;
    const got = (this.#got += fresh);
    // Whether the replay from `from` on agrees with what is kept.
    const inStep = (at: number, text: string, from: number) =>
      this.#kept.startsWith(text.slice(0, this.#kept.length - at - from), at + from);
    // Once out of step a start never comes back, so only the earliest is compared,
    // and only over the new chunk: a long replay comes in thousands of them.
    if (this.#next < this.#starts.length && !inStep(this.#starts[this.#next]!, fresh, before)) {
      do this.#next += 1;
      while (this.#next < this.#starts.length && !inStep(this.#starts[this.#next]!, got, 0));
    }
    const at = this.#starts[this.#next];
    // The longest overlap still possible; it is settled once the replay is past it.
    if (at !== undefined && got.length <= this.#kept.length - at) return '';
    this.#joined = true;
    const shown = at === undefined ? RECONNECT_NOTICE + got : got.slice(this.#kept.length - at);
    return shown + this.#cr;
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
