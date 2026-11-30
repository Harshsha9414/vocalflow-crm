"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { MicVAD as MicVADInstance } from "@ricky0123/vad-web";
import {
  ArrowRight,
  Check,
  CircleAlert,
  Mic,
  RotateCcw,
  Sparkles,
  X,
} from "lucide-react";
import {
  newTurnID,
  VoiceSocket,
  voiceSessionID,
  type AnswerEvent,
  type ClarifyEvent,
  type ClarifyOption,
  type DraftEvent,
  isDebugMode,
  type ProposalEvent,
  type ServerEvent,
} from "@/lib/voice";
import VoiceDebugPanel from "@/components/crm/VoiceDebugPanel";
import { useVoiceContextStore } from "@/lib/voice-context";

type Phase = "idle" | "connecting" | "listening" | "hearing" | "thinking" | "result" | "error";

const SUGGESTIONS: Record<string, { label: string; command: string }[]> = {
  customer: [
    { label: "Record ₹500 payment", command: "500 jama kiye" },
    { label: "Make a bill", command: "make a bill" },
    { label: "Add a note", command: "add a note: prefers delivery on Monday" },
  ],
  invoice: [
    { label: "Record ₹500 payment", command: "500 jama kiye" },
    { label: "How much is due?", command: "how much is still due" },
    { label: "Make another bill", command: "make a bill" },
  ],
  item: [
    { label: "Add 10 kg", command: "10 kg aaya" },
    { label: "Adjust 2 kg", command: "2 kg kharab ho gaya" },
  ],
  workspace: [
    { label: "Sales today", command: "how much did I sell today" },
    { label: "Add a customer", command: "add customer Sham 9876543210" },
    { label: "Make a bill", command: "make a bill" },
    { label: "Open payments", command: "open payments" },
  ],
};

export default function VoiceDock() {
  const router = useRouter();
  const { context } = useVoiceContextStore();
  const [open, setOpen] = useState(false);
  const [phase, setPhase] = useState<Phase>("idle");
  const [level, setLevel] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [interim, setInterim] = useState("");
  const [event, setEvent] = useState<ServerEvent | null>(null);
  const [error, setError] = useState<string | null>(null);

  const sockRef = useRef<VoiceSocket | null>(null);
  const vadRef = useRef<MicVADInstance | null>(null);
  const ctxRef = useRef<AudioContext | null>(null);
  const lastLevelRef = useRef(0);
  const phaseRef = useRef<Phase>("idle");
  const contextRef = useRef(context);
  const handlerRef = useRef<(event: ServerEvent) => void>(() => {});
  const navigationRef = useRef<(text: string) => boolean>(() => false);

  useEffect(() => {
    contextRef.current = context;
  }, [context]);

  useEffect(() => {
    phaseRef.current = phase;
  }, [phase]);

  const reset = useCallback(() => {
    void vadRef.current?.pause();
    setPhase("idle");
    setTranscript("");
    setInterim("");
    setEvent(null);
    setError(null);
    setLevel(0);
  }, []);

  const handleEvent = useCallback(
    (message: ServerEvent) => {
      switch (message.type) {
        case "listening":
          setEvent(null);
          setTranscript("");
          setInterim("");
          setPhase((current) => (current === "hearing" ? current : "listening"));
          break;
        case "transcript":
          if (message.interim) {
            setInterim(message.text);
            setPhase((current) => (current === "thinking" || current === "result" ? current : "hearing"));
            break;
          }
          setInterim("");
          if (navigationRef.current(message.text)) return;
          setTranscript(message.text);
          setPhase("thinking");
          break;
        case "proposal":
        case "draft":
        case "answer":
        case "clarify":
        case "committed":
          setEvent(message);
          setPhase("result");
          break;
        case "error":
          setError(message.message_en);
          setPhase("error");
          break;
        default:
          break;
      }
    },
    [],
  );
  handlerRef.current = handleEvent;

  const ensureSocket = useCallback(async () => {
    if (sockRef.current) {
      await sockRef.current.connect();
      return sockRef.current;
    }
    const socket = new VoiceSocket();
    socket.on((message) => handlerRef.current(message));
    await socket.connect();
    sockRef.current = socket;
    return socket;
  }, []);

  const start = useCallback(async () => {
    // Mic toggle: tapping while live pauses the mic, tapping again resumes.
    if (phaseRef.current === "listening" || phaseRef.current === "hearing") {
      void vadRef.current?.pause();
      setPhase("idle");
      setLevel(0);
      return;
    }
    setError(null);
    setEvent(null);
    setPhase("connecting");

    if (!("mediaDevices" in navigator)) {
      setError("This browser cannot use the microphone. Try Chrome.");
      setPhase("error");
      return;
    }

    if (!ctxRef.current) {
      // Pin 16kHz: matches the VAD model and Deepgram, no resampling stage.
      let audioContext: AudioContext;
      try {
        audioContext = new AudioContext({ sampleRate: 16000 });
      } catch {
        audioContext = new AudioContext();
      }
      void audioContext.resume();
      ctxRef.current = audioContext;
    }

    try {
      const socket = await ensureSocket();
      if (!vadRef.current) {
        const { MicVAD } = await import("@ricky0123/vad-web");
        const vad = await MicVAD.new({
          audioContext: ctxRef.current ?? undefined,
          baseAssetPath: "/vad/",
          onnxWASMBasePath: "/ort/",
          model: "v5",
          startOnLoad: false,
          processorType: "auto",
          positiveSpeechThreshold: 0.45,
          negativeSpeechThreshold: 0.3,
          redemptionMs: 800,
          minSpeechMs: 220,
          preSpeechPadMs: 200,
          getStream: () =>
            navigator.mediaDevices.getUserMedia({
              audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true, channelCount: 1 },
            }),
          onSpeechStart: () => {
            const current = contextRef.current;
            setPhase("hearing");
            setTranscript("");
            setInterim("");
            setEvent(null);
            socket.send({
              type: "start",
              session_id: voiceSessionID(),
              turn_id: newTurnID(),
              language: "en",
              mode: "command",
              context: {
                page: current.page,
                customer_id: current.customerId,
                invoice_id: current.invoiceId,
                item_id: current.itemId,
              },
            });
          },
          onSpeechEnd: (audio: Float32Array) => {
            // One paid turn at a time: stop capturing while STT/parser/LLM work.
            // The next tap on Start speaking resumes the same VAD instance.
            void vad.pause();
            socket.sendAudio(audio);
            socket.send({ type: "utterance_end" });
            setPhase("thinking");
          },
          onVADMisfire: () => setPhase("listening"),
          onFrameProcessed: (_probabilities, frame) => {
            if (!frame?.length) return;
            let sum = 0;
            for (let i = 0; i < frame.length; i += 1) sum += frame[i] * frame[i];
            const next = Math.min(1, Math.sqrt(sum / Math.max(1, frame.length)) * 10);
            if (Math.abs(next - lastLevelRef.current) > 0.05) {
              lastLevelRef.current = next;
              setLevel(next);
            }
          },
        });
        vadRef.current = vad;
      }
      try {
        await vadRef.current.start();
      } catch {
        /* already running */
      }
      setPhase("listening");
    } catch {
      setError("Could not start the microphone. Allow access and try again.");
      setPhase("error");
    }
  }, [ensureSocket]);

  async function send(payload: Record<string, unknown>) {
    try {
      const socket = await ensureSocket();
      socket.send(payload);
    } catch {
      setError("Could not send that. Try again.");
      setPhase("error");
    }
  }

  async function sendCommand(command: string) {
    if (navigationRef.current(command)) return;
    setError(null);
    setEvent(null);
    setTranscript(command);
    setPhase("thinking");
    try {
      const socket = await ensureSocket();
      const current = contextRef.current;
      socket.send({
        type: "start",
        session_id: voiceSessionID(),
        turn_id: newTurnID(),
        language: "en",
        mode: "command",
        context: {
          page: current.page,
          customer_id: current.customerId,
          invoice_id: current.invoiceId,
          item_id: current.itemId,
        },
      });
      socket.send({ type: "text", text: command, language: "en" });
    } catch {
      setError("Could not connect. Try again.");
      setPhase("error");
    }
  }

  function stop() {
    void vadRef.current?.destroy();
    vadRef.current = null;
    void ctxRef.current?.close();
    ctxRef.current = null;
    sockRef.current?.close();
    sockRef.current = null;
  }

  function close() {
    stop();
    setOpen(false);
    reset();
  }

  navigationRef.current = (text: string) => {
    const target = navigationTarget(text);
    if (!target) return false;
    close();
    router.push(target);
    return true;
  };

  useEffect(() => {
    return () => stop();
  }, []);

  const suggestions = useMemo(() => SUGGESTIONS[context.page] ?? SUGGESTIONS.workspace, [context.page]);
  const contextLabel =
    context.customerName ||
    (context.itemName ? context.itemName : context.page === "invoice" ? "this bill" : "workspace");

  if (!open) {
    return (
      <button
        onClick={() => {
          setOpen(true);
          reset();
        }}
        className="crm-mic fixed bottom-20 right-4 z-40 flex h-12 w-12 items-center justify-center rounded-full bg-gradient-to-br from-vermillion via-orange-500 to-rose-600 text-white shadow-lg transition hover:scale-105 print:hidden lg:bottom-6 lg:right-6 lg:h-14 lg:w-14"
        aria-label="Open voice"
        title="Speak anywhere"
      >
        <Mic className="h-5 w-5 lg:h-6 lg:w-6" strokeWidth={2} />
      </button>
    );
  }

  return (
    <div className="fixed inset-0 z-[80] flex items-end justify-end bg-black/20 p-0 backdrop-blur-[2px] sm:items-start sm:justify-end sm:p-4">
      <div className="crm-rise flex h-[100dvh] w-full flex-col border border-crm-line bg-white shadow-2xl sm:mt-14 sm:h-auto sm:max-h-[calc(100dvh-5rem)] sm:w-[420px] sm:rounded-xl">
        <div className="flex items-center justify-between border-b border-crm-line px-4 py-3">
          <div className="flex items-center gap-2">
            <span className="flex h-7 w-7 items-center justify-center rounded-md bg-vermillion text-white">
              <Mic className="h-3.5 w-3.5" />
            </span>
            <div>
              <p className="text-[13px] font-semibold text-crm-text">Vocalflow voice</p>
              <p className="text-[10px] text-crm-muted">On {contextLabel} · English</p>
            </div>
          </div>
          <button onClick={close} className="rounded p-1.5 text-crm-muted transition hover:bg-crm-hover hover:text-crm-text" aria-label="Close voice">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="crm-scroll flex-1 overflow-y-auto p-4">
          <div className="flex items-center gap-3 rounded-lg border border-crm-line bg-crm-hover/40 p-3">
            <button
              onClick={() => void start()}
              disabled={phase === "connecting" || phase === "thinking"}
              aria-label={phase === "listening" || phase === "hearing" ? "Turn the microphone off" : "Start speaking"}
              aria-pressed={phase === "listening" || phase === "hearing"}
              className={`relative flex h-14 w-14 shrink-0 items-center justify-center rounded-full text-white transition ${
                phase === "listening" || phase === "hearing"
                  ? "bg-gradient-to-br from-vermillion via-orange-500 to-rose-600 shadow-[0_0_30px_rgba(216,66,28,0.4)]"
                  : "bg-vermillion hover:bg-vermillion-dark"
              }`}
            >
              <Mic className="h-5 w-5" />
              {(phase === "listening" || phase === "hearing") && (
                <span className="absolute inset-0 animate-ping rounded-full bg-vermillion/20" />
              )}
            </button>
            <div className="min-w-0 flex-1">
              <p className="text-[13px] font-medium text-crm-text">
                {phase === "connecting"
                  ? "Connecting…"
                  : phase === "listening"
                    ? "Listening…"
                    : phase === "hearing"
                      ? "I'm hearing you…"
                      : phase === "thinking"
                        ? "Thinking…"
                        : phase === "result"
                          ? "Review the action"
                          : phase === "error"
                            ? "Try again"
                            : "Tap to speak"}
              </p>
              <p className="text-[11px] text-crm-muted">
                {context.customerName
                  ? `Commands apply to ${context.customerName}.`
                  : "Say what you want to do, or pick a shortcut."}
              </p>
            </div>
          </div>

          {phase === "hearing" ? (
            <div className="mt-3 flex h-6 items-end gap-1" aria-hidden>
              {Array.from({ length: 20 }).map((_, index) => (
                <span key={index} className="flex-1 rounded-full bg-vermillion/70 transition-all duration-75" style={{ height: `${Math.max(10, Math.round(level * 100 * (0.4 + (index % 4) * 0.2)))}%` }} />
              ))}
            </div>
          ) : null}

          {transcript ? (
            <div className="mt-3 rounded-md border border-crm-line bg-white px-3 py-2">
              <p className="text-[10px] uppercase tracking-[0.1em] text-crm-muted">I heard</p>
              <p className="mt-0.5 text-[12px] text-crm-text">“{transcript}”</p>
            </div>
          ) : interim ? (
            <div className="mt-3 rounded-md border border-dashed border-crm-line bg-white px-3 py-2" aria-live="polite">
              <p className="text-[10px] uppercase tracking-[0.1em] text-crm-muted">Hearing…</p>
              <p className="mt-0.5 text-[12px] text-crm-muted">“{interim}”</p>
            </div>
          ) : null}

          {event?.type === "proposal" ? <ProposalBox event={event} onConfirm={() => void send({ type: "confirm", proposal_id: event.proposal_id })} onDeny={() => void send({ type: "deny" })} /> : null}
          {event?.type === "draft" ? <DraftBox event={event} onFinalize={() => void send({ type: "finalize" })} onCancel={() => void send({ type: "cancel" })} /> : null}
          {event?.type === "clarify" ? <ClarifyBox event={event} onChoose={(option) => void send({ type: "option", option_id: option.id })} /> : null}
          {event?.type === "answer" ? <AnswerBox event={event} /> : null}
          {event?.type === "committed" ? (
            <div className="mt-3 rounded-md border border-emerald-200 bg-emerald-50 px-3 py-3">
              <p className="flex items-center gap-1.5 text-[12px] font-medium text-emerald-800"><Check className="h-3.5 w-3.5" /> {event.message_en}</p>
              <button onClick={reset} className="mt-2 text-[11px] font-medium text-emerald-700 underline">Done</button>
            </div>
          ) : null}

          {error ? (
            <div className="mt-3 rounded-md border border-rose-200 bg-rose-50 px-3 py-2 text-[12px] text-rose-700">
              <p className="flex items-start gap-1.5"><CircleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" /> {error}</p>
              <button onClick={() => { setError(null); setPhase("idle"); }} className="mt-2 inline-flex items-center gap-1 text-[11px] font-medium underline"><RotateCcw className="h-3 w-3" /> Try again</button>
            </div>
          ) : null}

          {isDebugMode() ? <VoiceDebugPanel /> : null}

          {!event && phase !== "result" ? (
            <div className="mt-4">
              <p className="mb-2 flex items-center gap-1 text-[10px] font-semibold uppercase tracking-[0.12em] text-crm-muted"><Sparkles className="h-3 w-3" /> Shortcuts</p>
              <div className="flex flex-wrap gap-1.5">
                {suggestions.map((suggestion) => (
                  <button key={suggestion.label} onClick={() => void sendCommand(suggestion.command)} className="rounded-full border border-crm-line bg-white px-2.5 py-1.5 text-[11px] text-crm-text transition hover:border-vermillion/30 hover:bg-vermillion/[0.03]">
                    {suggestion.label}
                  </button>
                ))}
              </div>
            </div>
          ) : null}
        </div>

        <div className="flex items-center justify-between border-t border-crm-line px-4 py-2.5 text-[10px] text-crm-muted">
          <span>Speak naturally. Writes always ask for confirmation.</span>
          <Link href="/voice" className="inline-flex items-center gap-1 font-medium text-crm-text hover:underline">
            Full console <ArrowRight className="h-3 w-3" />
          </Link>
        </div>
      </div>
    </div>
  );
}

function navigationTarget(text: string): string | null {
  const match = text
    .toLowerCase()
    .trim()
    .match(/^(?:open|go to|show me|show|navigate to)\s+(?:the\s+)?(dashboard|home|customers|bills|invoices|inventory|stock|payments|analytics|reports|activity|settings)$/);
  if (!match) return null;
  const page = match[1];
  if (page === "home") return "/app";
  if (page === "invoices") return "/invoices";
  if (page === "stock") return "/stock";
  return `/${page}`;
}

function ProposalBox({ event, onConfirm, onDeny }: { event: ProposalEvent; onConfirm: () => void; onDeny: () => void }) {
  const isDelete = event.intent === "customer.delete" || event.intent === "item.delete" || event.intent === "invoice.void" || event.intent === "payment.void";
  return (
    <div className={`mt-3 rounded-md border p-3 ${isDelete ? "border-rose-300 bg-rose-50" : "border-vermillion/20 bg-vermillion/[0.03]"}`}>
      <p className="text-[10px] uppercase tracking-[0.1em] text-crm-muted">Review · {isDelete ? "delete customer" : event.intent.replaceAll(".", " ")}</p>
      <p className="mt-1 text-[13px] font-medium text-crm-text">{event.readback_en}</p>
      {isDelete ? <p className="mt-1 text-[10px] font-medium text-rose-700">This cannot be undone. Customers with bills cannot be deleted.</p> : null}
      {event.warnings?.length ? <p className="mt-1 text-[10px] text-amber-800">{event.warnings.join(" · ")}</p> : null}
      <div className="mt-3 grid grid-cols-2 gap-2">
        <button onClick={onConfirm} className={`h-8 rounded-md text-[12px] font-medium text-white transition ${isDelete ? "bg-rose-700 hover:bg-rose-800" : "bg-crm-text hover:bg-black"}`}>{isDelete ? "Yes, delete" : "Yes, save"}</button>
        <button onClick={onDeny} className="h-8 rounded-md border border-crm-line bg-white text-[12px] font-medium transition hover:border-crm-text/30">No</button>
      </div>
    </div>
  );
}

function DraftBox({ event, onFinalize, onCancel }: { event: DraftEvent; onFinalize: () => void; onCancel: () => void }) {
  return (
    <div className="mt-3 rounded-md border border-crm-line bg-white p-3">
      <p className="text-[10px] uppercase tracking-[0.1em] text-crm-muted">Open bill · {event.customer.name}</p>
      <p className="mt-1 text-[12px] text-crm-text">{event.lines.length} line{event.lines.length === 1 ? "" : "s"} · {event.totals ? inr(event.totals.total_paise) : "—"}</p>
      <p className="mt-1 text-[10px] text-crm-muted">{event.hint_en}</p>
      <div className="mt-3 grid grid-cols-2 gap-2">
        <button onClick={onFinalize} className="h-8 rounded-md bg-crm-text text-[12px] font-medium text-white transition hover:bg-black">Finalize bill</button>
        <button onClick={onCancel} className="h-8 rounded-md border border-crm-line bg-white text-[12px] font-medium transition hover:border-crm-text/30">Cancel</button>
      </div>
    </div>
  );
}

function ClarifyBox({ event, onChoose }: { event: ClarifyEvent; onChoose: (option: ClarifyOption) => void }) {
  return (
    <div className="mt-3 rounded-md border border-amber-200 bg-amber-50 p-3">
      <p className="text-[12px] text-amber-900">{event.question_en}</p>
      <div className="mt-2 flex flex-wrap gap-1.5">
        {event.options.slice(0, 2).map((option) => (
          <button key={option.id} onClick={() => onChoose(option)} className="h-8 rounded-md border border-amber-300 bg-white px-3 text-[11px] font-medium text-amber-900 transition hover:border-amber-500">
            {option.label_en}
          </button>
        ))}
      </div>
    </div>
  );
}

function AnswerBox({ event }: { event: AnswerEvent }) {
  return (
    <div className="mt-3 rounded-md border border-emerald-200 bg-emerald-50 p-3">
      <p className="text-[10px] uppercase tracking-[0.1em] text-emerald-700">{event.kind.replaceAll("_", " ")}</p>
      <p className="mt-1 text-[13px] font-medium text-emerald-950">{event.speech_en}</p>
      {event.customer ? <Link href={`/customers/${event.customer.id}`} className="mt-2 inline-block text-[11px] font-medium text-emerald-800 underline">Open customer →</Link> : null}
    </div>
  );
}

function inr(paise: number): string {
  return new Intl.NumberFormat("en-IN", { style: "currency", currency: "INR", maximumFractionDigits: 0 }).format(paise / 100);
}
