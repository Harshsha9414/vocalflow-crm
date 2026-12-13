import {
  AudioQueue,
  LinkController,
  TurnTracker,
  bargeIn,
  dropSocketAudio,
  handleServerFrame,
  type AudioSink,
  type ServerFrame,
} from "./voiceStream";
import { withVoiceLanguage } from "./voiceUrl";
export type ProviderInfo = {
  name: string;
  available: boolean;
  reason?: string;
};

export type ReadyEvent = {
  type: "ready";
  session_id: string;
  // The gateway's ready frame today only carries type/session_id/
  // tts_sample_rate. These fields stay optional so a frame that lacks one can
  // never crash the page that renders it.
  mode?: { stt: ProviderInfo; tts: ProviderInfo; llm: ProviderInfo };
  silent_mode?: boolean;
  business?: { name: string };
  languages?: string[];
  default_language?: string;
  refine?: boolean;
};

export type TranscriptEvent = {
  type: "transcript";
  turn_seq?: number;
  text: string;
  confidence: number;
  language: string;
  source: "voice" | "typed";
  interim?: boolean;
  ms?: number;
  stt_ms?: number;
  refine_ms?: number;
  raw_text?: string;
  refined?: boolean;
};

export type CustomerRecord = { name?: string; phone?: string; address?: string };

export type StockRecord = {
  item: string;
  qty: number;
  unit: string;
  amount_mode: string;
  rate_paise: number;
  total_paise: number;
  new_item: boolean;
  opening: boolean;
};

export type DraftLine = {
  name: string;
  qty: number;
  unit: string;
  amount_mode: string;
  rate_paise: number;
  line_amount_paise: number;
  line_total_paise: number;
  taxable_paise: number;
  cgst_paise: number;
  sgst_paise: number;
  igst_paise: number;
  gst_rate_bp: number;
};

export type DraftEvent = {
  type: "draft";
  kind: "invoice";
  customer: { name: string; phone?: string; is_walkin: boolean };
  lines: DraftLine[];
  totals: {
    subtotal_paise: number;
    tax_paise: number;
    cgst_paise: number;
    sgst_paise: number;
    igst_paise: number;
    round_off_paise: number;
    total_paise: number;
  } | null;
  gst_enabled: boolean;
  warnings?: string[];
  hint_hi: string;
  hint_en: string;
};

export type PaymentAllocation = {
  invoice_id: string;
  number: string;
  amount_paise: number;
};

export type PaymentRecord = {
  customer_id: string;
  customer_name: string;
  amount_paise: number;
  mode: string;
  allocations: PaymentAllocation[];
  advance_paise: number;
  uninvoiced_paise: number;
  balance_before: number;
  balance_after: number;
};

export type InvoiceRecord = {
  customer_id: string;
  customer_name: string;
  customer_phone?: string;
  is_walkin: boolean;
  lines: DraftLine[];
  subtotal_paise: number;
  tax_paise: number;
  cgst_paise: number;
  sgst_paise: number;
  igst_paise: number;
  round_off_paise: number;
  total_paise: number;
  gst_enabled: boolean;
  gst_inclusive: boolean;
  place_of_supply?: string;
  warnings?: string[];
};

export type CommittedEvent = {
  type: "committed";
  proposal_id: string;
  entity: { kind: string; id: string; name: string; number?: string };
  message_hi: string;
  message_en: string;
};

export type ErrorEvent = {
  type: "error";
  code: string;
  message_hi: string;
  message_en: string;
  retryable: boolean;
  attempts?: number;
  escalate?: boolean;
};

export type ListeningEvent = {
  type: "listening";
  turn_id?: string;
  language?: string;
  mode?: string;
};
export type PongEvent = { type: "pong"; t: number };

/** Gateway state frames: they drive the assistant indicator and barge-in. */
export type StreamStateEvent =
  | { type: "speaking"; turn_seq?: number }
  | { type: "idle"; turn_seq?: number }
  | { type: "interrupted"; turn_seq?: number }
  | { type: "reconnecting"; attempt?: number };

export type ServerEvent =
  | StreamStateEvent
  | DraftEvent
  | ReadyEvent
  | TranscriptEvent
  | CommittedEvent
  | ErrorEvent
  | ListeningEvent
  | PongEvent
  | { type: "reply"; text: string; turn_seq?: number };

type Listener = (event: ServerEvent) => void;

export type VoiceMode = "conversation" | "dictation";

export function voiceURL(
  sessionID?: string,
  mode: VoiceMode = "conversation",
  language?: string,
): string {
  const base = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";
  const url = `${base.replace(/^http/, "ws")}/ws/voice`;
  const params = new URLSearchParams();
  if (sessionID) params.set("session_id", sessionID);
  if (mode === "dictation") params.set("mode", "dictation");
  const query = params.toString();
  const withMode = query ? `${url}?${query}` : url;
  return withVoiceLanguage(withMode, language);
}

export function voiceSessionID(): string {
  const key = "vf_voice_session";
  try {
    const existing = window.localStorage.getItem(key);
    if (existing) return existing;
    const id =
      typeof crypto !== "undefined" && "randomUUID" in crypto
        ? crypto.randomUUID()
        : Math.random().toString(36).slice(2) + Date.now().toString(36);
    window.localStorage.setItem(key, id);
    return id;
  } catch {
    return Math.random().toString(36).slice(2);
  }
}

export function newTurnID(): string {
  return typeof crypto !== "undefined" && "randomUUID" in crypto
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2);
}

export function isDebugMode(): boolean {
  try {
    return typeof window !== "undefined" && window.location.hash.includes("#debug");
  } catch {
    return false;
  }
}

export type DebugEntry = {
  t: number;
  dir: "up" | "down" | "audio";
  kind: string;
  summary: string;
  data: unknown;
};

const debugLog: DebugEntry[] = [];
const debugListeners = new Set<() => void>();

export function getVoiceDebugLog(): DebugEntry[] {
  return debugLog;
}

export function onVoiceDebugLog(fn: () => void): () => void {
  debugListeners.add(fn);
  return () => {
    debugListeners.delete(fn);
  };
}

export function recordVoiceDebug(dir: DebugEntry["dir"], kind: string, summary: string, data: unknown) {
  debugLog.push({ t: Date.now(), dir, kind, summary, data });
  if (debugLog.length > 400) debugLog.splice(0, debugLog.length - 400);
  debugListeners.forEach((fn) => {
    try {
      fn();
    } catch {
      /* panel-only; never break voice */
    }
  });
}

export function clearVoiceDebugLog() {
  debugLog.length = 0;
  debugListeners.forEach((fn) => {
    try {
      fn();
    } catch {
      /* ignore */
    }
  });
}

/**
 * Gapless PCM playback: chunks are scheduled back to back on the audio clock so
 * consecutive 8 KB frames and consecutive sentences join without clicks.
 */
class WebAudioSink implements AudioSink {
  private ctx: AudioContext | null = null;
  private next = 0;
  private sources: AudioBufferSourceNode[] = [];

  play(pcm: Uint8Array, sampleRate: number): void {
    const ctx = this.context();
    const count = Math.floor(pcm.length / 2);
    const samples = new Float32Array(count);
    const view = new DataView(pcm.buffer, pcm.byteOffset, pcm.byteLength);
    for (let i = 0; i < count; i++) samples[i] = view.getInt16(i * 2, true) / 32768;

    const buffer = ctx.createBuffer(1, count, sampleRate);
    buffer.copyToChannel(samples, 0);

    const src = ctx.createBufferSource();
    src.buffer = buffer;
    src.connect(ctx.destination);

    const start = Math.max(ctx.currentTime, this.next);
    src.start(start);
    this.next = start + buffer.duration;

    src.onended = () => { this.sources = this.sources.filter((s) => s !== src); };
    this.sources.push(src);
  }

  stop(): void {
    for (const src of this.sources) {
      try { src.stop(); } catch { /* already stopped */ }
    }
    this.sources = [];
    this.next = 0;
  }

  private context(): AudioContext {
    if (!this.ctx) this.ctx = new AudioContext();
    if (this.ctx.state === "suspended") void this.ctx.resume();
    return this.ctx;
  }
}

const STREAM_FRAMES = new Set([
  "audio", "partial", "final", "speaking", "idle", "interrupted", "flush_audio",
]);

export class VoiceSocket {
  private tracker = new TurnTracker();
  private sink = new WebAudioSink();
  private queue = new AudioQueue(this.sink, this.tracker);

  private ws: WebSocket | null = null;
  private listeners = new Set<Listener>();
  private connecting: Promise<void> | null = null;
  private ready = false;
  private closedByUs = false;
  private sessionID = "";
  private link = new LinkController();
  private reconnectTimer: number | null = null;
  private mode: VoiceMode;
  private language: string;

  constructor(mode: VoiceMode = "conversation", language = "hinglish") {
    this.mode = mode;
    this.language = language;
  }

  connect(): Promise<void> {
    if (this.ready) return Promise.resolve();
    if (this.connecting) return this.connecting;
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.closedByUs = false;

    this.connecting = new Promise<void>((resolve, reject) => {
      let settled = false;
      const ws = new WebSocket(voiceURL(this.sessionID || undefined, this.mode, this.language));
      ws.binaryType = "arraybuffer";
      this.ws = ws;

      const timer = window.setTimeout(() => {
        ws.close();
        if (!settled) {
          settled = true;
          reject(new Error("Voice connection timed out"));
        }
      }, 10000);

      ws.onmessage = (ev) => {
        let event: ServerEvent;
        try {
          event = JSON.parse(ev.data as string) as ServerEvent;
        } catch {
          return;
        }
        if (event.type === "ready") {
          window.clearTimeout(timer);
          const resumed = this.link.status === "reconnecting";
          this.ready = true;
          this.sessionID = event.session_id || this.sessionID;
          this.link.ready();
          if (resumed) dropSocketAudio(this.tracker, this.queue);
          if (!settled) {
            settled = true;
            resolve();
          }
        }

        // Streaming gateway frames are applied here: audio goes to the gapless
        // queue, captions and state become the same events the UI already
        // consumes. Legacy frames fall through untouched.
        if (STREAM_FRAMES.has(event.type)) {
          handleServerFrame(event as unknown as ServerFrame, this.tracker, this.queue, {
            onPartial: (text, seq) =>
              this.emit({ type: "transcript", text, interim: true, turn_seq: seq } as unknown as ServerEvent),
            onFinal: (text, seq) =>
              this.emit({ type: "transcript", text, interim: false, turn_seq: seq } as unknown as ServerEvent),
            onSpeaking: () => this.emit({ type: "speaking" } as unknown as ServerEvent),
            onIdle: () => this.emit({ type: "idle" } as unknown as ServerEvent),
            onInterrupted: () => this.emit({ type: "interrupted" } as unknown as ServerEvent),
          });
          return;
        }

        this.emit(event);
      };

      ws.onerror = () => {
        window.clearTimeout(timer);
        if (!settled) {
          settled = true;
          reject(new Error("Voice connection failed"));
        }
      };

      ws.onclose = () => {
        window.clearTimeout(timer);
        this.ready = false;
        this.connecting = null;
        this.ws = null;
        if (!settled) {
          settled = true;
          reject(new Error("Voice connection closed"));
        }
        if (this.closedByUs) return;

        // Nothing from the dead socket may play or be replayed after reconnect.
        dropSocketAudio(this.tracker, this.queue);

        const delay = this.link.disconnect();
        if (delay === null) {
          this.emit({
            type: "error",
            code: "SOCKET_CLOSED",
            message_hi: "कनेक्शन बार-बार टूट रहा है। दोबारा कोशिश कीजिए।",
            message_en: "Could not reconnect. Try again.",
            retryable: true,
          });
          return;
        }
        this.emit({ type: "reconnecting", attempt: this.link.retries } as unknown as ServerEvent);
        this.reconnectTimer = window.setTimeout(() => {
          this.reconnectTimer = null;
          void this.connect().catch(() => {
            /* the next onclose schedules the following attempt */
          });
        }, delay);
      };
    });

    return this.connecting;
  }

  on(listener: Listener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  send(payload: unknown) {
    if (this.ws?.readyState !== WebSocket.OPEN) return;
    const debug = isDebugMode();
    const out: Record<string, unknown> =
      debug && payload !== null && typeof payload === "object" && !ArrayBuffer.isView(payload)
        ? { ...(payload as Record<string, unknown>), debug: true }
        : (payload as Record<string, unknown>);
    if (debug && !(payload instanceof ArrayBuffer) && !(payload instanceof Uint8Array)) {
      try {
        recordVoiceDebug("up", String((out as { type?: string }).type ?? "message"), JSON.stringify(out).slice(0, 400), out);
      } catch {
        /* ignore */
      }
    }
    this.ws.send(JSON.stringify(out));
  }

  sendAudio(audio: Float32Array) {
    if (this.ws?.readyState !== WebSocket.OPEN) return;
    if (isDebugMode()) {
      let peak = 0;
      for (let i = 0; i < audio.length; i++) {
        const v = Math.abs(audio[i]);
        if (v > peak) peak = v;
      }
      recordVoiceDebug("audio", "utterance", `${audio.length} samples ≈ ${Math.round((audio.length / 16000) * 1000)}ms @16kHz, peak ${peak.toFixed(3)}`, {
        samples: audio.length,
        ms: Math.round((audio.length / 16000) * 1000),
        peak: Number(peak.toFixed(4)),
      });
    }
    const pcm = floatTo16(normalizeUtterance(audio));
    // Sarvam's endpointer needs trailing silence inside the audio stream to
    // close a turn. A VAD-cut utterance ends exactly at speech, so a one-word
    // "हाँ" would sit un-finalized until the socket's 60s inactivity timeout
    // kills it — and the paused VAD never hears the owner again. Append
    // ~700ms of zeros so every utterance, however short, can finalize.
    const tail = new Int16Array(Math.round((700 * 16000) / 1000));
    const withTail = new Int16Array(pcm.length + tail.length);
    withTail.set(pcm, 0);
    withTail.set(tail, pcm.length);
    const bytes = new Uint8Array(withTail.buffer, withTail.byteOffset, withTail.byteLength);
    const chunk = 3200; // 100ms of 16kHz mono PCM16
    for (let i = 0; i < bytes.length; i += chunk) {
      this.ws.send(bytes.slice(i, Math.min(i + chunk, bytes.length)));
    }
  }

  /** Stop local playback and tell the gateway the owner is speaking. */
  bargeInNow() {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return;
    bargeIn(this.tracker, this.queue, (frame) => this.ws?.send(JSON.stringify(frame)));
  }

  close() {
    this.closedByUs = true;
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.link.reset();
    dropSocketAudio(this.tracker, this.queue);
    this.tracker.reset();
    this.sessionID = "";
    this.ws?.close();
    this.ws = null;
    this.ready = false;
    this.connecting = null;
  }

  private emit(event: ServerEvent) {
    if (isDebugMode()) {
      const e = event as unknown as Record<string, unknown>;
      const summary =
        event.type === "transcript"
          ? String(e["text"] ?? "").slice(0, 120)
          : event.type === "error"
              ? String(e["code"] ?? "")
              : event.type;
      recordVoiceDebug("down", event.type, summary, event);
    }
    for (const listener of this.listeners) listener(event);
  }
}

/**
 * Peak-normalize one VAD-gated utterance so quiet/far-mic speech still hits
 * the recogniser at full scale. Silence-guarded: near-zero input passes through
 * untouched instead of amplifying noise.
 */
function normalizeUtterance(audio: Float32Array): Float32Array {
  let peak = 0;
  for (let i = 0; i < audio.length; i++) {
    const v = Math.abs(audio[i]);
    if (v > peak) peak = v;
  }
  if (peak < 0.02 || peak >= 0.98) return audio;
  const gain = 0.92 / peak;
  const out = new Float32Array(audio.length);
  for (let i = 0; i < audio.length; i++) {
    const v = audio[i] * gain;
    out[i] = v > 1 ? 1 : v < -1 ? -1 : v;
  }
  return out;
}

function floatTo16(audio: Float32Array): Int16Array {
  const out = new Int16Array(audio.length);
  for (let i = 0; i < audio.length; i++) {
    const s = Math.max(-1, Math.min(1, audio[i]));
    out[i] = s < 0 ? s * 0x8000 : s * 0x7fff;
  }
  return out;
}
