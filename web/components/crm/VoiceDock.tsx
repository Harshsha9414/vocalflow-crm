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
  type DraftEvent,
  isDebugMode,
  type ServerEvent,
} from "@/lib/voice";
import VoiceDebugPanel from "@/components/crm/VoiceDebugPanel";
import { useVoiceContextStore } from "@/lib/voice-context";

type Phase = "idle" | "connecting" | "listening" | "hearing" | "thinking" | "result" | "error";

// While the assistant is speaking, sustained local energy above this RMS for
// BARGE_DEBOUNCE_MS means the owner is interrupting. The debounce ignores a
// keyboard click or a single-frame mic pop.
const BARGE_RMS_THRESHOLD = 0.03;
const BARGE_DEBOUNCE_MS = 120;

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

export default function VoiceDock({ language = "hinglish" }: { language?: string }) {
  const router = useRouter();
  const { context } = useVoiceContextStore();
  const [open, setOpen] = useState(false);
  const [phase, setPhase] = useState<Phase>("idle");
  const [level, setLevel] = useState(0);
  const [transcript, setTranscript] = useState("");
  const [interim, setInterim] = useState("");
  const [assistant, setAssistant] = useState<"idle" | "speaking" | "interrupted" | "reconnecting">("idle");
  const [reconnectAttempt, setReconnectAttempt] = useState<number | null>(null);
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
  const speakingRef = useRef(false);
  const bargeTimerRef = useRef<number | null>(null);
  const bargeSentRef = useRef(false);
  const vadResumeTimerRef = useRef<number | null>(null);
  // Newest turn the dock has rendered. A late frame from an older turn must
  // not overwrite the sentence the owner is saying now.
  const activeTurnRef = useRef(0);

  useEffect(() => {
    contextRef.current = context;
  }, [context]);

  useEffect(() => {
    phaseRef.current = phase;
  }, [phase]);

  const resumeVad = useCallback(() => {
    if (vadResumeTimerRef.current !== null) {
      window.clearTimeout(vadResumeTimerRef.current);
    }
    vadResumeTimerRef.current = window.setTimeout(() => {
      vadResumeTimerRef.current = null;
      const vad = vadRef.current;
      if (!vad) return;
      void vad.start().catch(() => {
        /* already running, or the browser refused outside a gesture */
      });
    }, 350);
  }, []);

  const reset = useCallback(() => {
    if (bargeTimerRef.current !== null) {
      window.clearTimeout(bargeTimerRef.current);
      bargeTimerRef.current = null;
    }
    if (vadResumeTimerRef.current !== null) {
      window.clearTimeout(vadResumeTimerRef.current);
      vadResumeTimerRef.current = null;
    }
    speakingRef.current = false;
    bargeSentRef.current = false;
    activeTurnRef.current = 0;
    void vadRef.current?.pause();
    setAssistant("idle");
    setReconnectAttempt(null);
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
        case "ready":
          setAssistant("idle");
          setReconnectAttempt(null);
          setError(null);
          setPhase((current) => (current === "error" ? "idle" : current));
          resumeVad();
          break;
        case "listening":
          setEvent(null);
          setTranscript("");
          setInterim("");
          setPhase((current) => (current === "hearing" ? current : "listening"));
          break;
        case "speaking":
          setAssistant("speaking");
          speakingRef.current = true;
          bargeSentRef.current = false;
          if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
          // The capture loop must be alive during playback for barge-in.
          resumeVad();
          break;
        case "idle":
          setAssistant("idle");
          speakingRef.current = false;
          bargeSentRef.current = false;
          if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
          resumeVad();
          break;
        case "interrupted":
          setAssistant("interrupted");
          speakingRef.current = false;
          bargeSentRef.current = false;
          if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
          break;
        case "reconnecting":
          setAssistant("reconnecting");
          setReconnectAttempt(message.attempt ?? null);
          speakingRef.current = false;
          bargeSentRef.current = false;
          if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
          break;
        case "transcript": {
          // Drop anything from a turn older than the one on screen.
          const seq = message.turn_seq ?? 0;
          if (seq > 0) {
            if (seq < activeTurnRef.current) break;
            activeTurnRef.current = seq;
          }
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
        }
        case "draft":
        case "committed":
          setEvent(message);
          setPhase("result");
          break;
        case "error":
          setError(message.message_en);
          setAssistant("idle");
          setReconnectAttempt(null);
          setPhase("error");
          break;
        default:
          break;
      }
    },
    [resumeVad],
  );
  handlerRef.current = handleEvent;

  const ensureSocket = useCallback(async () => {
    if (sockRef.current) {
      await sockRef.current.connect();
      return sockRef.current;
    }
    const socket = new VoiceSocket("conversation", language);
    socket.on((message) => handlerRef.current(message));
    await socket.connect();
    sockRef.current = socket;
    return socket;
  }, [language]);

  useEffect(() => {
    sockRef.current?.close();
    sockRef.current = null;
  }, [language]);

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
      // Pin 16kHz: matches the VAD model and Sarvam, no resampling stage.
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
            // While the assistant is speaking, the RMS watcher below owns the
            // interruption. Starting a new turn here would fight it.
            if (speakingRef.current) return;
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
              context: {
                page: current.page,
                customer_id: current.customerId,
                invoice_id: current.invoiceId,
                item_id: current.itemId,
              },
            });
          },
          onSpeechEnd: (audio: Float32Array) => {
            if (speakingRef.current) {
              // The owner interrupted: stop playback, then send the utterance
              // as the next command. JSON ordering means the gateway rolls the
              // abandoned turn back before it sees this audio.
              if (bargeTimerRef.current !== null) {
                window.clearTimeout(bargeTimerRef.current);
                bargeTimerRef.current = null;
              }
              if (!bargeSentRef.current) {
                bargeSentRef.current = true;
                socket.bargeInNow();
              }
              void vad.pause();
              socket.sendAudio(audio);
              socket.send({ type: "utterance_end" });
              setPhase("thinking");
              return;
            }
            if (bargeTimerRef.current !== null) {
              window.clearTimeout(bargeTimerRef.current);
              bargeTimerRef.current = null;
            }
            // One paid turn at a time: stop capturing while STT/parser/LLM work.
            void vad.pause();
            socket.sendAudio(audio);
            socket.send({ type: "utterance_end" });
            setPhase("thinking");
          },
          onVADMisfire: () => {
            if (speakingRef.current) return;
            if (bargeTimerRef.current !== null) {
              window.clearTimeout(bargeTimerRef.current);
              bargeTimerRef.current = null;
            }
            setPhase("listening");
          },
          onFrameProcessed: (_probabilities, frame) => {
            if (!frame?.length) return;
            let sum = 0;
            for (let i = 0; i < frame.length; i += 1) sum += frame[i] * frame[i];
            const rms = Math.sqrt(sum / Math.max(1, frame.length));
            const next = Math.min(1, rms * 10);
            if (Math.abs(next - lastLevelRef.current) > 0.05) {
              lastLevelRef.current = next;
              setLevel(next);
            }

            // Debounced local barge-in while the assistant is speaking.
            if (!speakingRef.current || bargeSentRef.current) {
              if (bargeTimerRef.current !== null) {
                window.clearTimeout(bargeTimerRef.current);
                bargeTimerRef.current = null;
              }
              return;
            }
            if (rms >= BARGE_RMS_THRESHOLD) {
              if (bargeTimerRef.current === null) {
                bargeTimerRef.current = window.setTimeout(() => {
                  bargeTimerRef.current = null;
                  if (!speakingRef.current || bargeSentRef.current) return;
                  bargeSentRef.current = true;
                  socket.bargeInNow();
                }, BARGE_DEBOUNCE_MS);
              }
            } else if (bargeTimerRef.current !== null) {
              window.clearTimeout(bargeTimerRef.current);
              bargeTimerRef.current = null;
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
    if (bargeTimerRef.current !== null) {
      window.clearTimeout(bargeTimerRef.current);
      bargeTimerRef.current = null;
    }
    if (vadResumeTimerRef.current !== null) {
      window.clearTimeout(vadResumeTimerRef.current);
      vadResumeTimerRef.current = null;
    }
    speakingRef.current = false;
    bargeSentRef.current = false;
    activeTurnRef.current = 0;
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
              <p className="text-[13px] font-medium text-crm-text" aria-live="polite">
                {assistant === "speaking"
                  ? "Speaking…"
                  : assistant === "reconnecting"
                    ? `Reconnecting…${reconnectAttempt ? ` (${reconnectAttempt}/8)` : ""}`
                    : assistant === "interrupted"
                      ? "Interrupted — listening…"
                      : phase === "connecting"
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

          {event?.type === "draft" ? <DraftBox event={event} onFinalize={() => void send({ type: "finalize" })} onCancel={() => void send({ type: "cancel" })} /> : null}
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

function inr(paise: number): string {
  return new Intl.NumberFormat("en-IN", { style: "currency", currency: "INR", maximumFractionDigits: 0 }).format(paise / 100);
}
