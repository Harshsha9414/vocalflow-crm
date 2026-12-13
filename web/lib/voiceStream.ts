/**
 * Streaming voice protocol core.
 *
 * This module owns the rules that keep a full-duplex conversation coherent, and
 * nothing else: it has no WebSocket, no React and no Web Audio, so every rule can
 * be tested with plain Node. The browser client feeds it server frames and
 * supplies a sink that actually plays audio.
 *
 * Contract (see docs/11-PHASE0-STATUS.md):
 *   ← {type:"audio", turn_seq, sentence_index, sample_rate, audio:"<base64>"}
 *   ← {type:"partial"|"final", text, turn_seq}
 *   ← {type:"speaking"|"idle"|"interrupted", turn_seq}
 *   ← {type:"flush_audio", turn_seq}
 *   → {type:"barge_in"}
 */

export interface AudioSink {
  /** Queue PCM16 for playback. The sink owns gapless scheduling. */
  play(pcm: Uint8Array, sampleRate: number): void;
  /** Stop immediately and discard anything already scheduled. */
  stop(): void;
}

export interface SendFrame {
  (frame: Record<string, unknown>): void;
}

export interface StreamHandlers {
  onPartial?: (text: string, turnSeq: number) => void;
  onFinal?: (text: string, turnSeq: number) => void;
  onSpeaking?: (turnSeq: number) => void;
  onIdle?: (turnSeq: number) => void;
  onInterrupted?: (turnSeq: number) => void;
}

export interface ServerFrame {
  type?: string;
  turn_seq?: number;
  sentence_index?: number;
  sample_rate?: number;
  audio?: string;
  text?: string;
}

/** Drop anything older than the turn currently in flight. */
export class TurnTracker {
  private active = 0;
  private flushed = 0;

  /** Returns true when the frame belongs to the active turn or a newer one. */
  accept(turnSeq: number | undefined): boolean {
    // turn_seq 0 is a dictation/onboarding final: there is no conversation
    // turn yet, so it must never be treated as an already-flushed turn.
    if (turnSeq === undefined || turnSeq === 0) return true;
    if (turnSeq < this.active) return false;
    // A flushed turn is dead: its own remaining frames must not play either.
    if (turnSeq <= this.flushed) return false;
    if (turnSeq > this.active) this.active = turnSeq;
    return true;
  }

  /** Invalidates a turn so its remaining frames are dropped. */
  flush(turnSeq: number | undefined): void {
    const seq = turnSeq ?? this.active;
    if (seq > this.flushed) this.flushed = seq;
  }

  current(): number {
    return this.active;
  }

  /** Forget all turn history. Only for an explicit close/new session. */
  reset(): void {
    this.active = 0;
    this.flushed = 0;
  }
}

export type LinkStatus = "idle" | "reconnecting" | "closed";

/**
 * Jittered reconnect policy. The first reconnect is about 500 ms, then 1 s,
 * 2 s, 4 s and 5 s, capped at eight attempts. `ready()` resets the ladder so a
 * later drop starts again at 500 ms instead of immediately giving up.
 */
export class LinkController {
  private attempts = 0;
  private state: LinkStatus = "idle";
  private readonly maxAttempts: number;

  constructor(maxAttempts = 8) {
    this.maxAttempts = maxAttempts;
  }

  get status(): LinkStatus {
    return this.state;
  }

  get retries(): number {
    return this.attempts;
  }

  /** Returns the next delay, or null when the retry budget is exhausted. */
  disconnect(random: () => number = Math.random): number | null {
    if (this.attempts >= this.maxAttempts) {
      this.state = "closed";
      return null;
    }
    const base = Math.min(500 * 2 ** this.attempts, 5000);
    this.attempts += 1;
    this.state = "reconnecting";
    const jitter = 0.8 + random() * 0.4; // ±20%
    return Math.min(5000, Math.round(base * jitter));
  }

  ready(): void {
    this.attempts = 0;
    this.state = "idle";
  }

  reset(): void {
    this.attempts = 0;
    this.state = "idle";
  }
}

/**
 * The socket is gone: stop playback and invalidate the last turn so frames that
 * were already in flight cannot play after reconnect. The high-water mark stays
 * set, so the resumed session's next turn (a higher turn_seq) is accepted.
 */
export function dropSocketAudio(tracker: TurnTracker, queue: AudioQueue): void {
  tracker.flush(tracker.current());
  queue.flush();
}

/** FIFO of audio chunks, ordered by sentence then arrival. */
export class AudioQueue {
  private readonly sink: AudioSink;
  private readonly tracker: TurnTracker;
  private pending: ServerFrame[] = [];
  played: number[] = [];

  constructor(sink: AudioSink, tracker: TurnTracker) {
    this.sink = sink;
    this.tracker = tracker;
  }

  enqueue(frame: ServerFrame): void {
    if (frame.audio === undefined) return;
    if (!this.tracker.accept(frame.turn_seq)) return;
    this.pending.push(frame);
    this.drain();
  }

  /** Plays everything queued. The sink schedules gaplessly; this only orders. */
  drain(): void {
    while (this.pending.length > 0) {
      const frame = this.pending.shift() as ServerFrame;
      if (!this.tracker.accept(frame.turn_seq)) continue; // flushed mid-queue
      const rate = frame.sample_rate ?? 16000;
      this.sink.play(decodeBase64(frame.audio as string), rate);
      this.played.push(frame.sentence_index ?? 0);
    }
  }

  /** Stops playback and drops everything not yet played. */
  flush(): void {
    this.pending = [];
    this.sink.stop();
  }

  size(): number {
    return this.pending.length;
  }
}

/**
 * Applies one server frame. Returns the queue so callers can inspect state.
 */
export function handleServerFrame(
  frame: ServerFrame,
  tracker: TurnTracker,
  queue: AudioQueue,
  handlers: StreamHandlers = {},
): void {
  switch (frame.type) {
    case "audio":
      queue.enqueue(frame);
      return;
    case "partial":
      if (tracker.accept(frame.turn_seq)) handlers.onPartial?.(frame.text ?? "", frame.turn_seq ?? 0);
      return;
    case "final":
      if (tracker.accept(frame.turn_seq)) handlers.onFinal?.(frame.text ?? "", frame.turn_seq ?? 0);
      return;
    case "speaking":
      if (tracker.accept(frame.turn_seq)) handlers.onSpeaking?.(frame.turn_seq ?? 0);
      return;
    case "idle":
      if (frame.turn_seq !== undefined && frame.turn_seq < tracker.current()) return;
      handlers.onIdle?.(frame.turn_seq ?? 0);
      return;
    case "flush_audio":
      tracker.flush(frame.turn_seq);
      queue.flush();
      return;
    case "interrupted":
      tracker.flush(frame.turn_seq);
      queue.flush();
      handlers.onInterrupted?.(frame.turn_seq ?? 0);
      return;
    default:
      return;
  }
}

/**
 * Local barge-in: stop our own playback at once, then tell the server. Waiting for
 * the round-trip would let the bot keep talking over the owner.
 */
export function bargeIn(tracker: TurnTracker, queue: AudioQueue, send: SendFrame): void {
  const seq = tracker.current();
  tracker.flush(seq);
  queue.flush();
  send({ type: "barge_in" });
}

/**
 * Decodes base64 PCM. Uses atob in the browser and Buffer in Node so the same
 * module works in tests and in the client.
 */
export function decodeBase64(data: string): Uint8Array {
  const globalAtob = (globalThis as { atob?: (s: string) => string }).atob;
  if (typeof globalAtob === "function") {
    const binary = globalAtob(data);
    const out = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i++) out[i] = binary.charCodeAt(i);
    return out;
  }
  const BufferCtor = (globalThis as unknown as { Buffer: { from(s: string, enc: string): Uint8Array } }).Buffer;
  return new Uint8Array(BufferCtor.from(data, "base64"));
}
