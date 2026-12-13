"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { MicVAD as MicVADInstance } from "@ricky0123/vad-web";
import { api, getMe, ApiError, type Customer, type Me, type Meta } from "@/lib/api";
import { inr, qty as fmtQty } from "@/lib/format";
import { normalizeLang, speak, translator, type Lang } from "@/lib/i18n";
import {
  newTurnID,
  VoiceSocket,
  voiceSessionID,
  type DraftEvent,
  type ReadyEvent,
  type ServerEvent,
} from "@/lib/voice";
import { Badge, ErrorNote, Wordmark } from "@/components/ui";
import VoiceDebugPanel from "@/components/crm/VoiceDebugPanel";
import { isDebugMode } from "@/lib/voice";

type Phase =
  | "idle"
  | "connecting"
  | "listening"
  | "capturing"
  | "thinking"
  | "proposing"
  | "billing"
  | "committed";

// Client-side barge-in: while the assistant is speaking, sustained local energy
// above this RMS for BARGE_DEBOUNCE_MS is the owner interrupting. The debounce
// ignores keyboard clicks and single-frame mic pops.
const BARGE_RMS_THRESHOLD = 0.03;
const BARGE_DEBOUNCE_MS = 120;

const STATUS: Record<Phase, { en: string; hi: string }> = {
  idle: { en: "Tap the mic to speak", hi: "बोलने के लिए माइक दबाइए" },
  connecting: { en: "Connecting the mic…", hi: "माइक जोड़ रहे हैं…" },
  listening: { en: "Listening… speak naturally", hi: "सुन रहा हूँ… सहज बोलिए" },
  capturing: { en: "I'm hearing you…", hi: "सुन रहा हूँ…" },
  thinking: { en: "Checking what I heard…", hi: "सुनकर जाँच रहा हूँ…" },
  proposing: { en: "Is this right?", hi: "क्या यह सही है?" },
  billing: { en: "Building the bill…", hi: "बिल बन रहा है…" },
  committed: { en: "Saved", hi: "सेव हो गया" },
};

export default function VoicePage() {
  const router = useRouter();
  const [phase, setPhase] = useState<Phase>("idle");
  const [ready, setReady] = useState<ReadyEvent | null>(null);
  const [transcript, setTranscript] = useState("");
  const [replies, setReplies] = useState<{ text: string; at: number }[]>([]);
  const [assistant, setAssistant] = useState<"idle" | "speaking" | "interrupted" | "reconnecting">("idle");
  const [reconnectAttempt, setReconnectAttempt] = useState<number | null>(null);
  // Newest turn seen by the UI. A late frame from an older turn must not overwrite
  // what the owner is saying now.
  const activeTurnRef = useRef(0);
  const [rawTranscript, setRawTranscript] = useState("");
  const [draft, setDraft] = useState<DraftEvent | null>(null);
  const [lastInvoice, setLastInvoice] = useState<{ id: string; number?: string } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [recent, setRecent] = useState<Customer[]>([]);
  const [typedOpen, setTypedOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [lang, setLang] = useState<Lang>("en");
  // The recogniser auto-detects the spoken language (hinglish → Sarvam `auto`),
  // so the page no longer picks one.
  const [selectedLanguage, setSelectedLanguage] = useState("hinglish");
  const [level, setLevel] = useState(0);

  const sockRef = useRef<VoiceSocket | null>(null);
  const vadRef = useRef<MicVADInstance | null>(null);
  const audioContextRef = useRef<AudioContext | null>(null);
  const typedRef = useRef<HTMLInputElement | null>(null);
  const handlerRef = useRef<(e: ServerEvent) => void>(() => {});
  const resumeTimerRef = useRef<number | null>(null);
  const lastLevelRef = useRef(0);
  const languageRef = useRef("en");
  const langRef = useRef<Lang>("en");
  const ttsRef = useRef(false);

  const t = useMemo(() => translator(lang), [lang]);
  const ttsOn = me?.business?.tts_provider === "browser";

  const refreshRecent = useCallback(async () => {
    try {
      const res = await api.listCustomers();
      setRecent(res.customers ?? []);
    } catch {
      /* the list is a convenience; never block the voice flow on it */
    }
  }, []);

  const resumeVad = useCallback(() => {
    if (!vadRef.current) return;
    if (resumeTimerRef.current !== null) window.clearTimeout(resumeTimerRef.current);
    resumeTimerRef.current = window.setTimeout(() => {
      resumeTimerRef.current = null;
      // The component may have unmounted while waiting: vadRef is nulled on
      // cleanup, so a destroyed instance can never be restarted here.
      const vad = vadRef.current;
      if (!vad) return;
      void vad.start().catch(() => {
        /* the owner can tap the mic if the browser refuses to resume */
      });
    }, 450);
  }, []);

  const handleEvent = useCallback(
    (event: ServerEvent) => {
      const say = (en: string, hi: string) => {
        if (ttsRef.current) speak(langRef.current === "hi" ? hi : en, langRef.current, true);
      };
      switch (event.type) {
        case "ready":
          setReady(event);
          setAssistant("idle");
          setReconnectAttempt(null);
          setError(null);
          resumeVad();
          // The spoken language is fixed to auto-detect; a ready frame cannot
          // switch it any more.
          break;
        case "reply":
          // The exact text the assistant is speaking, shown as a card.
          setReplies((r) => [...r.slice(-5), { text: event.text, at: Date.now() }]);
          break;
        case "listening":
          setPhase((p) => (p === "capturing" ? p : "listening"));
          // A redial or reconnect announces itself with this event: reopen the
          // mic, or the owner's next "haan" is never captured.
          resumeVad();
          break;
        case "speaking":
          setAssistant("speaking");
          // Keep the capture loop alive during playback so a barge-in can be
          // heard. Client AEC plus the constraints in getUserMedia keep the
          // bot's own voice out of the recogniser.
          resumeVad();
          break;
        case "idle":
          setAssistant("idle");
          // The assistant finished its readback; reopen the mic so the owner
          // can answer with "haan" — confirmation is voice-only now.
          resumeVad();
          break;
        case "interrupted":
          setAssistant("interrupted");
          break;
        case "reconnecting":
          setAssistant("reconnecting");
          setReconnectAttempt(event.attempt ?? null);
          break;
        case "transcript": {
          // Drop anything from a turn older than the one on screen.
          const seq = event.turn_seq ?? 0;
          if (seq > 0) {
            if (seq < activeTurnRef.current) break;
            activeTurnRef.current = seq;
          }
          if (event.interim) {
            setTranscript(event.text);
            setPhase((p) => (p === "thinking" || p === "proposing" || p === "billing" ? p : "capturing"));
            break;
          }
          setTranscript(event.text);
          setRawTranscript(event.raw_text && event.raw_text !== event.text ? event.raw_text : "");
          setPhase("thinking");
          break;
        }
        case "draft":
          setDraft(event);
          setPhase("billing");
          say(event.hint_en, event.hint_hi);
          resumeVad();
          break;
        case "committed":
          setDraft(null);
          setNotice(event.message_en);
          setPhase("committed");
          setTranscript("");
          setRawTranscript("");
          if (event.entity.kind === "invoice") {
            setLastInvoice({ id: event.entity.id, number: event.entity.number });
          }
          void refreshRecent();
          say(event.message_en, event.message_hi);
          window.setTimeout(() => setPhase((p) => (p === "committed" ? "listening" : p)), 1800);
          window.setTimeout(resumeVad, 1800);
          break;
        case "error":
          setError(event.message_en);
          setAssistant("idle");
          setReconnectAttempt(null);
          setPhase("listening");
          // The recogniser dropped; the mic must reopen or the owner's retry
          // is never captured and every following turn looks ignored.
          resumeVad();
          if (event.escalate) {
            setTypedOpen(true);
            window.setTimeout(() => typedRef.current?.focus(), 80);
          }
          break;
        default:
          break;
      }
    },
    [refreshRecent, resumeVad],
  );

  handlerRef.current = handleEvent;
  languageRef.current = selectedLanguage;
  langRef.current = lang;
  ttsRef.current = ttsOn;

  useEffect(() => {
    Promise.all([getMe(), api.meta().catch(() => null)])
      .then(([m, info]) => {
        if (!m) {
          router.replace("/login");
          return;
        }
        if (m.onboarding.required) {
          router.replace("/onboarding");
          return;
        }
        setMe(m);
        setMeta(info);
        const chosen = normalizeLang(m.business?.ui_language);
        setLang(chosen);
        // Auto-detect is the only spoken mode: the stored voice_language
        // preference no longer narrows the recogniser.
        setSelectedLanguage("hinglish");
        languageRef.current = "hinglish";
        void refreshRecent();
      })
      .catch((err) => {
        if (err instanceof ApiError && err.status === 401) router.replace("/login");
        else setError("Could not load your account. Refresh the page.");
      });

    return () => {
      if (resumeTimerRef.current !== null) {
        window.clearTimeout(resumeTimerRef.current);
        resumeTimerRef.current = null;
      }
      if (bargeTimerRef.current !== null) {
        window.clearTimeout(bargeTimerRef.current);
        bargeTimerRef.current = null;
      }
      const vad = vadRef.current;
      vadRef.current = null;
      void vad?.destroy();
      void audioContextRef.current?.close();
      audioContextRef.current = null;
      sockRef.current?.close();
      sockRef.current = null;
    };
  }, [router, refreshRecent]);

  // Barge-in state: whether the bot is speaking, and the 120 ms debounce timer
  // that stops a transient click from cancelling the reply.
  const speakingRef = useRef(false);
  const bargeTimerRef = useRef<number | null>(null);
  // One barge-in frame per bot turn: the RMS timer and the VAD end can both
  // observe the interruption, and the gateway must not receive duplicates.
  const bargeSentRef = useRef(false);
  // When the assistant's playback last ended. A VAD start within the cooldown
  // is the bot's own echo coming back through the speakers, not the owner.
  const speakEndedAtRef = useRef(0);

  const ensureSocket = useCallback(async (): Promise<VoiceSocket> => {
    if (sockRef.current) {
      await sockRef.current.connect();
      return sockRef.current;
    }
    const sock = new VoiceSocket("conversation", languageRef.current);
    sock.on((event) => handlerRef.current(event));
    // A second, additive listener: streaming state only. It cannot disturb the
    // existing handler, which still owns transcripts and cards.
    sock.on((event) => {
      if (event.type === "speaking") {
        speakingRef.current = true;
        bargeSentRef.current = false;
        if (bargeTimerRef.current !== null) {
          window.clearTimeout(bargeTimerRef.current);
          bargeTimerRef.current = null;
        }
      }
      if (event.type === "reconnecting") {
        speakingRef.current = false;
        bargeSentRef.current = false;
        if (bargeTimerRef.current !== null) {
          window.clearTimeout(bargeTimerRef.current);
          bargeTimerRef.current = null;
        }
      }
      if (event.type === "idle" || event.type === "interrupted") {
        speakingRef.current = false;
        bargeSentRef.current = false;
        // The playback just stopped: the room still carries the assistant's
        // voice for a few hundred milliseconds, and a VAD start here is far
        // more likely to be the bot's own echo than the owner. Cool down.
        speakEndedAtRef.current = Date.now();
        if (bargeTimerRef.current !== null) {
          window.clearTimeout(bargeTimerRef.current);
          bargeTimerRef.current = null;
        }
      }
    });
    await sock.connect();
    sockRef.current = sock;
    return sock;
  }, []);

  async function startMicrophone() {
    // Mic toggle: tapping while live turns it off, tapping again restarts.
    if (phase === "listening" || phase === "capturing") {
      void vadRef.current?.pause();
      setPhase("idle");
      return;
    }
    setError(null);
    setPhase("connecting");

    if (!("mediaDevices" in navigator)) {
      setError("This browser cannot use the microphone. Try Chrome.");
      setPhase("idle");
      return;
    }

    if (vadRef.current) {
      try {
        await ensureSocket();
        await vadRef.current.start();
        setPhase("listening");
      } catch {
        setError("Could not reconnect. Try again.");
        setPhase("idle");
      }
      return;
    }

    // AudioContext must be created/resumed inside the click gesture.
    // Pin 16kHz: the VAD model and Sarvam both run at 16kHz, so capturing
    // natively removes a whole resampling stage from the hot path.
    let audioContext: AudioContext;
    try {
      audioContext = new AudioContext({ sampleRate: 16000 });
    } catch {
      audioContext = new AudioContext();
    }
    void audioContext.resume();

    try {
      const sock = await ensureSocket();
      const { MicVAD } = await import("@ricky0123/vad-web");

      const vad = await MicVAD.new({
        audioContext,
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
            audio: {
              echoCancellation: true,
              noiseSuppression: true,
              autoGainControl: true,
              channelCount: 1,
            },
          }),
        onSpeechStart: () => {
          // While the bot is speaking the RMS watcher in onFrameProcessed owns
          // the interruption; starting a new turn here would fight it.
          if (speakingRef.current) return;
          // Just after playback the speakers are still ringing: a start here
          // is the bot's own echo far more often than the owner.
          if (Date.now() - speakEndedAtRef.current < 500) return;
          // A stale error from the previous turn reads like this one failed
          // too: drop the banner the moment the owner starts speaking again.
          setError(null);
          sock.send({
            type: "start",
            session_id: voiceSessionID(),
            turn_id: newTurnID(),
            language: languageRef.current,
          });
          setPhase("capturing");
        },
        onSpeechEnd: (audio: Float32Array) => {
          if (speakingRef.current) {
            // The owner spoke over the assistant — or the assistant's own
            // voice leaked back through the speakers and tripped the VAD.
            // Either way the captured audio is contaminated with TTS, so it
            // must never be sent as a command: barge-in only stops playback,
            // and whatever the owner says next is captured fresh once the
            // mic reopens.
            if (bargeTimerRef.current !== null) {
              window.clearTimeout(bargeTimerRef.current);
              bargeTimerRef.current = null;
            }
            if (!bargeSentRef.current) {
              bargeSentRef.current = true;
              sock.bargeInNow();
            }
            void vad.pause();
            setPhase("listening");
            return;
          }
          if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
          // Stop capturing while the server transcribes/parses. Without this,
          // ambient noise during a long LLM/STT turn becomes another paid turn.
          void vad.pause();
          sock.sendAudio(audio);
          sock.send({ type: "utterance_end" });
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
          // Audio frames arrive many times per second: only re-render on a
          // visible change, or the meter itself hangs the page.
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
                // The owner is talking again: a stale error banner would
                // read as if this barge-in also failed.
                setError(null);
                sock.bargeInNow();
              }, BARGE_DEBOUNCE_MS);
            }
          } else if (bargeTimerRef.current !== null) {
            window.clearTimeout(bargeTimerRef.current);
            bargeTimerRef.current = null;
          }
        },
      });

      await vad.start();
      vadRef.current = vad;
      audioContextRef.current = audioContext;
      setPhase("listening");
    } catch {
      setError("Could not start the microphone. Allow access and try again.");
      setPhase("idle");
    }
  }

  async function send(payload: Record<string, unknown>) {
    try {
      const sock = await ensureSocket();
      sock.send(payload);
    } catch {
      setError("Could not send that. Try again.");
    }
  }

  async function finalizeBill() {
    setPhase("thinking");
    await send({ type: "finalize" });
  }

  async function submitTyped(e: React.FormEvent) {
    e.preventDefault();
    const text = typed.trim();
    if (!text) return;
    setError(null);
    try {
      const sock = await ensureSocket();
      sock.send({
        type: "start",
        session_id: voiceSessionID(),
        turn_id: newTurnID(),
        language: selectedLanguage,
      });
      sock.send({ type: "text", text, language: selectedLanguage });
      setTyped("");
      setTypedOpen(false);
      setPhase("thinking");
    } catch {
      setError("Could not connect. Try again.");
    }
  }

  const status = STATUS[phase];
  const active = phase === "listening" || phase === "capturing";
  // Before the mic is started there is no `ready` event yet. Use /v1/meta so
  // the page tells the truth about whether Sarvam speech is configured. The
  // gateway's ready frame carries no `mode` block, so every read falls back
  // to meta through optional chains — a bare `ready.mode.stt` is the crash
  // "cannot read properties of undefined (reading 'stt')".
  const provider = ready?.mode?.stt ?? meta?.modes?.stt;
  // Belt and suspenders: a null languages array unmounted the voice page
  // (null.includes). Anything non-array falls back to English-only.
  const rawLanguages = ready?.languages?.length ? ready.languages : (meta?.modes?.stt?.languages ?? ["en"]);
  const languages = Array.isArray(rawLanguages) ? rawLanguages : ["en"];
  const refineEnabled = ready?.refine ?? meta?.refine ?? false;
  const silentMode = ready?.silent_mode ?? meta?.silent_mode ?? true;

  return (
    <main className="min-h-dvh">

      <div className="mx-auto max-w-3xl px-6 py-10">
        <div className="flex flex-wrap items-center gap-2">
          <Badge tone="accent">{t("Voice", "आवाज़")}</Badge>
          {provider?.available ? (
            <Badge tone="good">
              {provider.name}
              {meta?.modes?.stt?.model ? ` · ${meta.modes.stt.model}` : ""} · STT
            </Badge>
          ) : (
            <Badge tone="warn">STT off</Badge>
          )}
          {refineEnabled ? <Badge tone="good">Groq fallback</Badge> : null}
          {silentMode ? <Badge tone="warn">{t("Silent prompts", "आवाज़ बंद")}</Badge> : null}
        </div>

        <h1 className="mt-4 text-4xl font-semibold tracking-tight">
          {t("Speak your books", "बोलकर हिसाब")}
        </h1>
        <p className="mt-2 text-sm leading-relaxed text-muted">
          {t(
            "Try “add customer Sham, nine eight seven six five four three two one zero”, “five hundred kilos of wheat at forty rupees a kilo”, or “make a bill for Ramesh”. I repeat it; you say yes.",
            "“ग्राहक Sham जोड़ो, नौ आठ सात छह पाँच चार तीन दो एक शून्य”, “पाँच सौ किलो गेहूँ चालीस रुपये किलो”, या “राकेश का बिल बनाओ”। मैं दोहराऊँगा, आप हाँ कहिए।",
          )}
        </p>

        {/* The recogniser auto-detects Hindi / English / Hinglish per utterance,
            so there is no spoken-language selector any more. */}
        {languages.length > 1 ? (
          <p className="mt-4 text-xs text-muted">
            {t(
              "I understand Hindi, English and Hinglish automatically — just speak.",
              "मैं हिंदी, English और Hinglish अपने आप समझता हूँ — बस बोलिए।",
            )}
          </p>
        ) : (
          <p className="mt-4 text-xs text-muted">
            {t(
              "Voice input is off. Add SARVAM_API_KEY to enable Hindi, Hinglish and English speech.",
              "आवाज़ बंद है। हिंदी/Hinglish/English के लिए SARVAM_API_KEY जोड़िए।",
            )}
          </p>
        )}

        <section className="mt-8 flex flex-col items-center">
          <div className="relative flex h-48 w-48 items-center justify-center">
            {(phase === "capturing" || phase === "listening") && (
              <>
                <span className="absolute h-44 w-44 animate-ping rounded-full bg-vermillion/15" />
                <span className="absolute h-36 w-36 animate-pulse rounded-full bg-vermillion/20" />
              </>
            )}
            <button
              onClick={() => {
                if (phase === "idle" || phase === "listening" || phase === "capturing") void startMicrophone();
              }}
              disabled={phase === "connecting" || phase === "thinking"}
              aria-label={active ? t("Turn the microphone off", "माइक बंद कीजिए") : t("Start the microphone", "माइक शुरू करें")}
              aria-pressed={active}
              className={`mic-live relative flex h-32 w-32 items-center justify-center rounded-full text-white transition disabled:cursor-wait ${
                active
                  ? "bg-gradient-to-br from-vermillion via-orange-500 to-rose-600 shadow-[0_0_60px_rgba(216,66,28,0.45)]"
                  : "bg-vermillion shadow-[0_10px_30px_rgba(216,66,28,0.25)] hover:bg-vermillion-dark"
              }`}
            >
              <MicGlyph className="h-12 w-12" />
              {phase === "capturing" ? (
                <span className="absolute -bottom-1 flex h-8 items-end gap-1" aria-hidden>
                  {Array.from({ length: 7 }).map((_, i) => (
                    <span
                      key={i}
                      className="w-1.5 rounded-full bg-white/90 transition-all duration-75"
                      style={{ height: `${Math.max(12, Math.round(level * 100 * (0.5 + (i % 3) * 0.25)))}%` }}
                    />
                  ))}
                </span>
              ) : null}
            </button>
          </div>

          <p role="status" aria-live="polite" className="mt-6 text-lg font-medium">
            {lang === "hi" ? status.hi : status.en}
          </p>
          <p className="text-sm text-muted">
            {phase === "listening"
              ? t("The mic is on. Start speaking whenever you are ready.", "माइक चालू है। जब चाहें बोलिए।")
              : phase === "capturing"
                ? t("Keep going — I will wait for you to finish.", "बोलते रहिए — मैं पूरा सुनूँगा।")
                : t("One short command works best.", "छोटा वाक्य सबसे अच्छा चलता है।")}
          </p>
        </section>

        {assistant !== "idle" ? (
          <div className="mt-8">
            <Badge tone={assistant === "speaking" ? "good" : "warn"}>
              {assistant === "speaking"
                ? t("Assistant is speaking…", "सहायक बोल रहा है…")
                : assistant === "reconnecting"
                  ? `${t("Reconnecting…", "फिर से जुड़ रहे हैं…")}${reconnectAttempt ? ` (${reconnectAttempt}/8)` : ""}`
                  : t("Interrupted — listening", "रुका — सुन रहा हूँ")}
            </Badge>
          </div>
        ) : null}

        {replies.length > 0 ? (
          <div aria-live="polite" className="mt-8 space-y-2">
            {replies.map((r, i) => (
              <div
                key={`${r.at}-${i}`}
                className="rounded-3xl border border-line bg-white p-4 shadow-sm"
              >
                <div className="flex items-center gap-2">
                  <span className="flex h-6 w-6 items-center justify-center rounded-full bg-vermillion/10 text-[10px] font-bold text-vermillion">
                    V
                  </span>
                  <p className="text-[10px] font-semibold uppercase tracking-[0.18em] text-muted">
                    Vocalflow
                  </p>
                </div>
                <p className="mt-2 text-[15px] leading-relaxed">{r.text}</p>
              </div>
            ))}
          </div>
        ) : null}

        {draft ? (
          <DraftCard draft={draft} onFinalize={() => void finalizeBill()} onCancel={() => void send({ type: "cancel" })} />
        ) : null}

        {notice ? (
          <div aria-live="polite" className="mt-4 rounded-2xl border border-teal/20 bg-teal-soft px-4 py-3 text-sm text-teal">
            <p>{notice}</p>
            {lastInvoice ? (
              <Link href={`/invoices/${lastInvoice.id}`} className="mt-1 inline-block font-semibold underline">
                {t("Open the bill", "बिल देखिए")}
                {lastInvoice.number ? ` (${lastInvoice.number})` : ""} →
              </Link>
            ) : null}
          </div>
        ) : null}

        {error ? (
          <div className="mt-4">
            <ErrorNote>{error}</ErrorNote>
          </div>
        ) : null}

        <section className="mt-8">
          <button
            onClick={() => setTypedOpen((v) => !v)}
            className="text-sm font-medium text-muted underline underline-offset-4"
          >
            {typedOpen ? t("Close typing", "लिखना बंद कीजिए") : t("Can't speak right now? Type instead", "बोल नहीं पा रहे? लिखिए")}
          </button>

          {typedOpen ? (
            <form onSubmit={submitTyped} className="mt-3 flex gap-2">
              <input
                ref={typedRef}
                aria-label={t("Type a command", "कमांड लिखिए")}
                value={typed}
                onChange={(e) => setTyped(e.target.value)}
                placeholder={t("add customer Sham 9876543210", "ग्राहक Sham 9876543210 जोड़ो")}
                className="h-14 flex-1 rounded-2xl border border-line bg-white px-4 text-base outline-none focus:border-ink"
                autoFocus
              />
              <button
                type="submit"
                className="h-14 rounded-2xl bg-vermillion px-6 text-base font-semibold text-white transition hover:bg-vermillion-dark"
              >
                {t("Send", "भेजिए")}
              </button>
            </form>
          ) : null}
        </section>

        {isDebugMode() ? <VoiceDebugPanel /> : null}

        {recent.length > 0 ? (
          <section className="mt-10">
            <h2 className="text-sm uppercase tracking-[0.18em] text-muted">{t("Recently added", "हाल में जोड़े गए")}</h2>
            <ul className="mt-3 divide-y divide-line rounded-3xl border border-line bg-white">
              {recent.slice(0, 5).map((c) => (
                <li key={c.id} className="flex items-center justify-between px-5 py-4">
                  <div>
                    <p className="font-medium">{c.name}</p>
                    {c.phone ? <p className="tabular text-sm text-muted">{c.phone}</p> : null}
                  </div>
                  <Badge tone={c.created_via === "voice" ? "good" : "neutral"}>
                    {c.created_via === "voice" ? t("Voice", "आवाज़") : c.created_via === "seed" ? "Demo" : t("Typed", "लिखकर")}
                  </Badge>
                </li>
              ))}
            </ul>
          </section>
        ) : null}
      </div>
    </main>
  );
}

function DraftCard({
  draft,
  onFinalize,
  onCancel,
}: {
  draft: DraftEvent;
  onFinalize: () => void;
  onCancel: () => void;
}) {
  const total = draft.totals?.total_paise ?? 0;
  return (
    <div className="mt-4 rounded-3xl border border-line bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="accent">Open bill</Badge>
        <span className="text-xs text-muted">{draft.customer.name}</span>
      </div>

      {draft.lines.length === 0 ? (
        <p className="mt-4 text-sm leading-relaxed text-muted">{draft.hint_en}</p>
      ) : (
        <>
          <ul className="mt-4 divide-y divide-line">
            {draft.lines.map((l, i) => (
              <li key={`${l.name}-${i}`} className="flex items-baseline justify-between gap-3 py-2.5 text-sm">
                <span className="min-w-0 truncate">
                  {l.name}
                  <span className="ml-1 text-muted">
                    · {fmtQty(l.qty)} {l.unit}
                  </span>
                </span>
                <span className="tabular shrink-0 font-medium">{inr(l.line_total_paise)}</span>
              </li>
            ))}
          </ul>

          <div className="mt-4 flex items-baseline justify-between border-t border-ink pt-3">
            <span className="text-sm text-muted">Total</span>
            <span className="tabular text-2xl font-semibold">{inr(total)}</span>
          </div>

          {draft.gst_enabled && draft.warnings?.includes("gst_rate_unset") ? (
            <p className="mt-2 rounded-xl bg-amber-50 px-3 py-2 text-xs text-amber-900">
              GST rate is not set — this bill will use 0% GST.
            </p>
          ) : null}

          <p className="mt-3 text-xs leading-relaxed text-muted">{draft.hint_en}</p>

          <div className="mt-4 grid grid-cols-2 gap-3">
            <button
              onClick={onFinalize}
              className="h-14 rounded-2xl bg-ink text-lg font-semibold text-white transition hover:bg-black"
            >
              Finalize bill
            </button>
            <button
              onClick={onCancel}
              className="h-14 rounded-2xl border border-line bg-white text-lg font-semibold transition hover:border-ink"
            >
              Cancel
            </button>
          </div>
        </>
      )}
    </div>
  );
}

function MicGlyph({ className = "" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden>
      <rect x="9" y="3" width="6" height="11" rx="3" />
      <path d="M5 11a7 7 0 0 0 14 0" strokeLinecap="round" />
      <path d="M12 18v3" strokeLinecap="round" />
    </svg>
  );
}
