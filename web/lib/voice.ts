export type ProviderInfo = {
  name: string;
  available: boolean;
  reason?: string;
};

export type ReadyEvent = {
  type: "ready";
  session_id: string;
  mode: { stt: ProviderInfo; tts: ProviderInfo; llm: ProviderInfo };
  silent_mode: boolean;
  business: { name: string };
  languages?: string[];
  default_language?: string;
  refine?: boolean;
};

export type TranscriptEvent = {
  type: "transcript";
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

export type AnswerEvent = {
  type: "answer";
  kind: string;
  customer?: { id: string; name: string };
  item?: { id: string; name: string };
  balance_paise?: number;
  advance_paise?: number;
  period?: string;
  label_hi?: string;
  total_paise?: number;
  count?: number;
  qty?: number;
  unit?: string;
  low?: boolean;
  items?: { name: string; qty: number; unit: string }[];
  speech_hi: string;
  speech_en: string;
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

export type ProposalEvent = {
  type: "proposal";
  proposal_id: string;
  intent: string;
  record: CustomerRecord | StockRecord | InvoiceRecord | PaymentRecord;
  warnings: string[];
  readback_hi: string;
  readback_en: string;
  expires_in_secs: number;
};

export type ClarifyOption = { id: string; label_hi: string; label_en: string };

export type CommittedEvent = {
  type: "committed";
  proposal_id: string;
  entity: { kind: string; id: string; name: string; number?: string };
  message_hi: string;
  message_en: string;
};

export type ClarifyEvent = {
  type: "clarify";
  question_hi: string;
  question_en: string;
  options: ClarifyOption[];
  attempts?: number;
  escalate?: boolean;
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

export type ServerEvent =
  | AnswerEvent
  | DraftEvent
  | ReadyEvent
  | TranscriptEvent
  | ProposalEvent
  | CommittedEvent
  | ClarifyEvent
  | ErrorEvent
  | ListeningEvent
  | PongEvent;

type Listener = (event: ServerEvent) => void;

export function voiceURL(): string {
  const base = process.env.NEXT_PUBLIC_API_URL ?? "http://localhost:8080";
  return `${base.replace(/^http/, "ws")}/ws/voice`;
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

export class VoiceSocket {
  private ws: WebSocket | null = null;
  private listeners = new Set<Listener>();
  private connecting: Promise<void> | null = null;
  private ready = false;
  private closedByUs = false;

  connect(): Promise<void> {
    if (this.ready) return Promise.resolve();
    if (this.connecting) return this.connecting;

    this.connecting = new Promise<void>((resolve, reject) => {
      const ws = new WebSocket(voiceURL());
      ws.binaryType = "arraybuffer";
      this.ws = ws;

      const timer = window.setTimeout(() => {
        ws.close();
        reject(new Error("Voice connection timed out"));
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
          this.ready = true;
          resolve();
        }
        this.emit(event);
      };

      ws.onerror = () => {
        window.clearTimeout(timer);
        reject(new Error("Voice connection failed"));
      };

      ws.onclose = () => {
        this.ready = false;
        this.connecting = null;
        if (!this.closedByUs) {
          this.emit({
            type: "error",
            code: "SOCKET_CLOSED",
            message_hi: "कनेक्शन टूट गया।",
            message_en: "Connection lost. Reconnect.",
            retryable: true,
          });
        }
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
    const bytes = new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength);
    const chunk = 3200; // 100ms of 16kHz mono PCM16
    for (let i = 0; i < bytes.length; i += chunk) {
      this.ws.send(bytes.slice(i, Math.min(i + chunk, bytes.length)));
    }
  }

  close() {
    this.closedByUs = true;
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
          : event.type === "proposal"
            ? String(e["intent"] ?? "")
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
 * Deepgram at full scale. Silence-guarded: near-zero input passes through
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
