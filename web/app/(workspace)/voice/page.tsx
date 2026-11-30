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
  type AnswerEvent,
  type ClarifyEvent,
  type CustomerRecord,
  type DraftEvent,
  type InvoiceRecord,
  type PaymentRecord,
  type ProposalEvent,
  type ReadyEvent,
  type ServerEvent,
  type StockRecord,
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

const LANGUAGES: { id: string; label: string; hint: string }[] = [
  { id: "en", label: "English", hint: "English" },
  { id: "hi", label: "हिंदी", hint: "Hindi" },
  { id: "hinglish", label: "Hinglish", hint: "Hindi + English" },
];

export default function VoicePage() {
  const router = useRouter();
  const [phase, setPhase] = useState<Phase>("idle");
  const [ready, setReady] = useState<ReadyEvent | null>(null);
  const [transcript, setTranscript] = useState("");
  const [rawTranscript, setRawTranscript] = useState("");
  const [proposal, setProposal] = useState<ProposalEvent | null>(null);
  const [draft, setDraft] = useState<DraftEvent | null>(null);
  const [lastInvoice, setLastInvoice] = useState<{ id: string; number?: string } | null>(null);
  const [answer, setAnswer] = useState<AnswerEvent | null>(null);
  const [clarify, setClarify] = useState<ClarifyEvent | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [recent, setRecent] = useState<Customer[]>([]);
  const [typedOpen, setTypedOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [me, setMe] = useState<Me | null>(null);
  const [meta, setMeta] = useState<Meta | null>(null);
  const [lang, setLang] = useState<Lang>("en");
  const [selectedLanguage, setSelectedLanguage] = useState("en");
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
          if (event.languages?.length && !event.languages.includes(languageRef.current)) {
            setSelectedLanguage(event.default_language ?? event.languages[0]);
            languageRef.current = event.default_language ?? event.languages[0];
          }
          break;
        case "listening":
          setPhase((p) => (p === "capturing" ? p : "listening"));
          break;
        case "transcript":
          if (event.interim) {
            setTranscript(event.text);
            setPhase((p) => (p === "thinking" || p === "proposing" || p === "billing" ? p : "capturing"));
            break;
          }
          setTranscript(event.text);
          setRawTranscript(event.raw_text && event.raw_text !== event.text ? event.raw_text : "");
          setPhase("thinking");
          break;
        case "proposal":
          setProposal(event);
          setAnswer(null);
          setClarify(null);
          setNotice(null);
          setPhase("proposing");
          say(event.readback_en, event.readback_hi);
          resumeVad();
          break;
        case "answer":
          setAnswer(event);
          setNotice(null);
          setPhase("listening");
          say(event.speech_en, event.speech_hi);
          resumeVad();
          break;
        case "draft":
          setDraft(event);
          setAnswer(null);
          setProposal(null);
          setClarify(null);
          setPhase("billing");
          say(event.hint_en, event.hint_hi);
          resumeVad();
          break;
        case "committed":
          setProposal(null);
          setClarify(null);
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
        case "clarify":
          setClarify(event);
          setNotice(null);
          setPhase("proposing");
          say(event.question_en, event.question_hi);
          if (event.escalate) {
            setTypedOpen(true);
            window.setTimeout(() => typedRef.current?.focus(), 80);
          } else {
            resumeVad();
          }
          break;
        case "error":
          setError(event.message_en);
          setClarify(null);
          setPhase("listening");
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
        const voice = m.business?.voice_language || (chosen === "hi" ? "hi" : chosen === "hinglish" ? "hinglish" : "en");
        setSelectedLanguage(voice);
        languageRef.current = voice;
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
      const vad = vadRef.current;
      vadRef.current = null;
      void vad?.destroy();
      void audioContextRef.current?.close();
      audioContextRef.current = null;
      sockRef.current?.close();
      sockRef.current = null;
    };
  }, [router, refreshRecent]);

  const ensureSocket = useCallback(async (): Promise<VoiceSocket> => {
    if (sockRef.current) {
      await sockRef.current.connect();
      return sockRef.current;
    }
    const sock = new VoiceSocket();
    sock.on((event) => handlerRef.current(event));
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
    // Pin 16kHz: the VAD model and Deepgram both run at 16kHz, so capturing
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
          sock.send({
            type: "start",
            session_id: voiceSessionID(),
            turn_id: newTurnID(),
            language: languageRef.current,
            mode: "command",
          });
          setPhase("capturing");
        },
        onSpeechEnd: (audio: Float32Array) => {
          // Stop capturing while the server transcribes/parses. Without this,
          // ambient noise during a long LLM/STT turn becomes another paid turn.
          void vad.pause();
          sock.sendAudio(audio);
          sock.send({ type: "utterance_end" });
          setPhase("thinking");
        },
        onVADMisfire: () => setPhase("listening"),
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

  async function confirmProposal() {
    if (!proposal) return;
    await send({ type: "confirm", proposal_id: proposal.proposal_id });
  }

  async function denyProposal() {
    await send({ type: "deny" });
    setProposal(null);
    setClarify(null);
    setPhase("listening");
  }

  async function finalizeBill() {
    setPhase("thinking");
    await send({ type: "finalize" });
  }

  async function answerClarify(option: { id: string; label_en: string }) {
    setClarify(null);
    setPhase("thinking");
    // Explicit option taps resolve the pending question even if a stray turn
    // consumed it first; the server falls back to the remembered question.
    await send({ type: "option", option_id: option.id });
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
        mode: "command",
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
  const isStock = proposal?.intent === "stock.add" || proposal?.intent === "stock.adjust";
  const isDelete = proposal?.intent === "customer.delete";
  const isItemDelete = proposal?.intent === "item.delete";
  const isInvoiceVoid = proposal?.intent === "invoice.void";
  const isPaymentVoid = proposal?.intent === "payment.void";
  const isAdjust = proposal?.intent === "stock.adjust";
  const isInvoice = proposal?.intent === "invoice.create";
  const isPayment = proposal?.intent === "payment.record";
  const active = phase === "listening" || phase === "capturing";
  // Before the mic is started there is no `ready` event yet. Use /v1/meta so
  // the page tells the truth about Deepgram/Sarvam instead of defaulting to
  // the local model label.
  const provider = ready?.mode.stt ?? meta?.modes.stt;
  // Belt and suspenders: a null languages array unmounted the voice page
  // (null.includes). Anything non-array falls back to English-only.
  const rawLanguages = ready?.languages?.length ? ready.languages : (meta?.modes.stt.languages ?? ["en"]);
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
              {meta?.modes.stt.model ? ` · ${meta.modes.stt.model}` : ""} · STT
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

        {languages.length > 1 ? (
          <section className="mt-5 rounded-3xl border border-line bg-white p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <p className="text-sm font-medium">{t("Spoken language", "बोलने की भाषा")}</p>
                <p className="text-xs text-muted">
                  {t("Changes the next turn, not the app language.", "अगले काम पर लागू होगा, ऐप की भाषा नहीं बदलेगी।")}
                </p>
              </div>
              <div className="flex gap-2">
                {LANGUAGES.filter((l) => languages.includes(l.id)).map((l) => (
                  <button
                    key={l.id}
                    onClick={() => {
                      setSelectedLanguage(l.id);
                      languageRef.current = l.id;
                    }}
                    className={`h-10 rounded-full border px-4 text-sm font-medium transition ${
                      selectedLanguage === l.id
                        ? "border-ink bg-ink text-white"
                        : "border-line bg-white hover:border-ink"
                    }`}
                  >
                    {l.label}
                  </button>
                ))}
              </div>
            </div>
          </section>
        ) : (
          <p className="mt-4 text-xs text-muted">
            {t(
              "Local model · English only. Add DEEPGRAM_API_KEY or SARVAM_API_KEY for Hindi and Hinglish.",
              "लोकल मॉडल · सिर्फ़ English। हिंदी/Hinglish के लिए DEEPGRAM_API_KEY या SARVAM_API_KEY जोड़िए।",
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

        {transcript ? (
          <div aria-live="polite" className="mt-8 rounded-3xl border border-line bg-white p-5">
            <div className="flex items-center justify-between gap-3">
              <p className="text-xs uppercase tracking-[0.18em] text-muted">{t("I heard", "मैंने सुना")}</p>
              {rawTranscript ? <Badge tone="warn">cleaned up</Badge> : null}
            </div>
            <p className="mt-2 text-lg leading-relaxed">“{transcript}”</p>
            {rawTranscript ? (
              <p className="mt-2 text-xs leading-relaxed text-muted">
                Raw: “{rawTranscript}”
              </p>
            ) : null}
          </div>
        ) : null}

        {clarify ? (
          <div aria-live="polite" className="mt-4 rounded-3xl border border-amber-300 bg-amber-50 p-5">
            <p className="text-base leading-relaxed text-amber-950">
              {lang === "hi" ? clarify.question_hi : clarify.question_en}
            </p>
            <div className="mt-4 grid gap-2 sm:grid-cols-2">
              {clarify.options.slice(0, 2).map((o) => (
                <button
                  key={o.id}
                  onClick={() => void answerClarify(o)}
                  className="h-14 rounded-2xl border border-amber-400 bg-white text-base font-semibold text-amber-950 transition hover:border-amber-700"
                >
                  {lang === "hi" ? o.label_hi : o.label_en}
                </button>
              ))}
            </div>
          </div>
        ) : null}

        {draft && !proposal ? (
          <DraftCard draft={draft} onFinalize={() => void finalizeBill()} onCancel={() => void send({ type: "cancel" })} />
        ) : null}

        {answer ? <AnswerCard answer={answer} lang={lang} /> : null}

        {proposal && isPayment ? (
          <PaymentCard
            record={proposal.record as PaymentRecord}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isPaymentVoid ? (
          <PaymentCard
            record={proposal.record as PaymentRecord}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isInvoice ? (
          <InvoiceCard
            record={proposal.record as InvoiceRecord}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isStock ? (
          <StockCard
            record={proposal.record as StockRecord}
            warnings={proposal.warnings ?? []}
            isAdjust={isAdjust}
            readback={lang === "hi" ? proposal.readback_hi : proposal.readback_en}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isDelete ? (
          <DeleteCard
            record={proposal.record as CustomerRecord}
            readback={lang === "hi" ? proposal.readback_hi : proposal.readback_en}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isItemDelete ? (
          <DeleteCard
            record={{ name: (proposal.record as StockRecord).item }}
            title="Delete item"
            note="This removes the item permanently. Items with bills or sales cannot be deleted."
            confirmLabel="Yes, delete"
            readback={lang === "hi" ? proposal.readback_hi : proposal.readback_en}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && isInvoiceVoid ? (
          <DeleteCard
            record={{ name: (proposal.record as InvoiceRecord).customer_name }}
            title="Void bill"
            note="The bill is voided and its stock is restored. Paid bills cannot be voided."
            confirmLabel="Yes, void"
            readback={lang === "hi" ? proposal.readback_hi : proposal.readback_en}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
        ) : null}

        {proposal && !isStock && !isInvoice && !isPayment && !isDelete && !isItemDelete && !isInvoiceVoid && !isPaymentVoid ? (
          <CustomerCard
            record={proposal.record as CustomerRecord}
            warnings={proposal.warnings ?? []}
            readback={lang === "hi" ? proposal.readback_hi : proposal.readback_en}
            onConfirm={() => void confirmProposal()}
            onDeny={() => void denyProposal()}
          />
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

function CustomerCard({
  record,
  warnings,
  readback,
  onConfirm,
  onDeny,
}: {
  record: CustomerRecord;
  warnings: string[];
  readback: string;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  return (
    <div className="mt-4 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="accent">🔒 Confirm</Badge>
        <span className="text-xs text-muted">New customer</span>
      </div>

      <p className="mt-5 text-3xl font-semibold">{record.name || "—"}</p>
      {record.phone ? (
        <p className="tabular mt-1 text-2xl">
          {record.phone.slice(0, 5)} {record.phone.slice(5)}
        </p>
      ) : null}
      {record.address ? <p className="mt-2 text-base text-muted">{record.address}</p> : null}

      {warnings.includes("no_phone") ? (
        <p className="mt-3 rounded-xl bg-amber-50 px-3 py-2 text-xs text-amber-900">
          No phone number — udhaar will be harder to track.
        </p>
      ) : null}

      <Actions confirmLabel="Yes, save" onConfirm={onConfirm} onDeny={onDeny} />
      {readback ? <p className="mt-4 text-xs leading-relaxed text-muted">Readback: {readback}</p> : null}
    </div>
  );
}

function DeleteCard({
  record,
  readback,
  title = "Delete customer",
  note = "This removes the customer permanently. Customers with bills, payments or ledger entries cannot be deleted.",
  confirmLabel = "Yes, delete",
  onConfirm,
  onDeny,
}: {
  record: CustomerRecord;
  readback: string;
  title?: string;
  note?: string;
  confirmLabel?: string;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  return (
    <div className="mt-4 rounded-3xl border-2 border-rose-600 bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="warn">🔒 Confirm</Badge>
        <span className="text-xs text-rose-700">{title}</span>
      </div>

      <p className="mt-5 text-3xl font-semibold">{record.name || "—"}</p>
      <p className="mt-2 text-sm text-muted">
        {note}
      </p>

      <Actions confirmLabel={confirmLabel} onConfirm={onConfirm} onDeny={onDeny} />
      {readback ? <p className="mt-4 text-xs leading-relaxed text-muted">Readback: {readback}</p> : null}
    </div>
  );
}

function StockCard({
  record,
  warnings,
  isAdjust,
  readback,
  onConfirm,
  onDeny,
}: {
  record: StockRecord;
  warnings: string[];
  isAdjust: boolean;
  readback: string;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  const hasPrice = record.total_paise > 0;
  return (
    <div className="mt-4 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="accent">🔒 Confirm</Badge>
        <span className="text-xs text-muted">{isAdjust ? "Stock adjustment" : "Stock in"}</span>
      </div>

      <p className="mt-5 text-3xl font-semibold">{record.item}</p>
      <p className="tabular mt-1 text-2xl">
        {fmtQty(record.qty)} {record.unit}
      </p>

      {hasPrice ? (
        <p className="tabular mt-3 text-lg">
          {record.amount_mode === "total"
            ? `Total ${inr(record.total_paise)} · ${inr(record.rate_paise)} / ${record.unit}`
            : `${inr(record.rate_paise)} / ${record.unit} · total ${inr(record.total_paise)}`}
        </p>
      ) : (
        <p className="mt-3 text-sm text-muted">No price given.</p>
      )}

      <div className="mt-3 flex flex-wrap gap-2">
        {record.new_item ? <Badge tone="warn">New item will be created</Badge> : null}
        {warnings.includes("custom_unit") ? <Badge tone="warn">Unit will be kept as spoken</Badge> : null}
      </div>

      <Actions confirmLabel={isAdjust ? "Yes, adjust" : "Yes, add"} onConfirm={onConfirm} onDeny={onDeny} />
      {readback ? <p className="mt-4 text-xs leading-relaxed text-muted">Readback: {readback}</p> : null}
    </div>
  );
}

function Actions({
  confirmLabel,
  onConfirm,
  onDeny,
}: {
  confirmLabel: string;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  return (
    <div className="mt-6 grid grid-cols-2 gap-3">
      <button
        onClick={onConfirm}
        className="h-14 rounded-2xl bg-ink text-lg font-semibold text-white transition hover:bg-black"
      >
        {confirmLabel}
      </button>
      <button
        onClick={onDeny}
        className="h-14 rounded-2xl border border-line bg-white text-lg font-semibold transition hover:border-ink"
      >
        No
      </button>
    </div>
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

function InvoiceCard({
  record,
  onConfirm,
  onDeny,
}: {
  record: InvoiceRecord;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  return (
    <div className="mt-4 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="accent">🔒 Confirm</Badge>
        <span className="text-xs text-muted">
          {record.customer_name} · {record.lines.length} line{record.lines.length === 1 ? "" : "s"}
        </span>
      </div>

      <ul className="mt-4 divide-y divide-line">
        {record.lines.map((l, i) => (
          <li key={`${l.name}-${i}`} className="flex items-baseline justify-between gap-3 py-2.5 text-sm">
            <span className="min-w-0 truncate">
              {l.name}
              <span className="ml-1 text-muted">
                · {fmtQty(l.qty)} {l.unit} × {inr(l.rate_paise)}
              </span>
            </span>
            <span className="tabular shrink-0 font-medium">{inr(l.line_total_paise)}</span>
          </li>
        ))}
      </ul>

      <div className="mt-4 space-y-1.5 border-t border-line pt-3 text-sm">
        <SummaryRow label="Subtotal" value={inr(record.subtotal_paise)} />
        {record.cgst_paise > 0 ? <SummaryRow label="CGST" value={inr(record.cgst_paise)} /> : null}
        {record.sgst_paise > 0 ? <SummaryRow label="SGST" value={inr(record.sgst_paise)} /> : null}
        {record.igst_paise > 0 ? <SummaryRow label="IGST" value={inr(record.igst_paise)} /> : null}
        {record.round_off_paise !== 0 ? (
          <SummaryRow label="Round off" value={inr(record.round_off_paise)} />
        ) : null}
      </div>

      <div className="mt-3 flex items-baseline justify-between border-t border-ink pt-3">
        <span className="text-base font-medium">Total</span>
        <span className="tabular text-3xl font-semibold">{inr(record.total_paise)}</span>
      </div>

      <Actions confirmLabel="Yes, make the bill" onConfirm={onConfirm} onDeny={onDeny} />
    </div>
  );
}

function salesPeriodLabel(period?: string): string {
  switch (period) {
    case "yesterday":
      return "Yesterday’s sales";
    case "week":
      return "This week’s sales";
    case "month":
      return "This month’s sales";
    case "year":
      return "This year’s sales";
    default:
      return "Today’s sales";
  }
}

function SummaryRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between">
      <span className="text-muted">{label}</span>
      <span className="tabular">{value}</span>
    </div>
  );
}

function AnswerCard({ answer, lang }: { answer: AnswerEvent; lang: Lang }) {
  const speech = lang === "hi" ? answer.speech_hi : answer.speech_en;
  return (
    <div className="mt-4 rounded-3xl border border-teal/25 bg-teal-soft p-6">
      {answer.kind === "balance" && answer.customer ? (
        <>
          <p className="text-xs uppercase tracking-[0.18em] text-teal">Ledger</p>
          <p className="mt-2 text-xl font-semibold text-teal">{answer.customer.name}</p>
          <p className="tabular mt-2 text-4xl font-semibold text-ink">
            {inr(answer.balance_paise ?? 0)}
          </p>
          <p className="mt-1 text-sm text-muted">
            {(answer.advance_paise ?? 0) > 0
              ? `No pending balance · ${inr(answer.advance_paise ?? 0)} advance`
              : "Pending balance"}
          </p>
          <Link
            href={`/customers/${answer.customer.id}`}
            className="mt-4 inline-block text-sm font-semibold text-teal underline underline-offset-4"
          >
            Open the full ledger →
          </Link>
        </>
      ) : null}

      {answer.kind === "sales" ? (
        <>
          <p className="text-xs uppercase tracking-[0.18em] text-teal">Sales</p>
          <p className="mt-2 text-xl font-semibold text-teal">
            {lang === "hi" ? answer.label_hi : salesPeriodLabel(answer.period)}
          </p>
          <p className="tabular mt-2 text-4xl font-semibold text-ink">
            {inr(answer.total_paise ?? 0)}
          </p>
          <p className="mt-1 text-sm text-muted">{answer.count ?? 0} bill{(answer.count ?? 0) === 1 ? "" : "s"}</p>
        </>
      ) : null}

      {answer.kind === "stock" && answer.item ? (
        <>
          <p className="text-xs uppercase tracking-[0.18em] text-teal">Stock</p>
          <p className="mt-2 text-xl font-semibold text-teal">{answer.item.name}</p>
          <p className="tabular mt-2 text-4xl font-semibold text-ink">
            {fmtQty(answer.qty ?? 0)} <span className="text-lg font-normal text-muted">{answer.unit}</span>
          </p>
          <p className="mt-1 text-sm text-muted">{answer.low ? "Running low" : "In stock"}</p>
          <Link
            href="/stock"
            className="mt-4 inline-block text-sm font-semibold text-teal underline underline-offset-4"
          >
            Open stock →
          </Link>
        </>
      ) : null}

      {answer.kind === "low_stock" ? (
        <>
          <p className="text-xs uppercase tracking-[0.18em] text-teal">Low stock</p>
          {answer.items && answer.items.length > 0 ? (
            <ul className="mt-3 divide-y divide-teal/15">
              {answer.items.map((it) => (
                <li key={it.name} className="flex items-baseline justify-between py-2">
                  <span className="font-medium">{it.name}</span>
                  <span className="tabular">
                    {fmtQty(it.qty)} {it.unit}
                  </span>
                </li>
              ))}
            </ul>
          ) : (
            <p className="mt-3 text-sm text-muted">Nothing is low right now.</p>
          )}
          <Link
            href="/reports"
            className="mt-4 inline-block text-sm font-semibold text-teal underline underline-offset-4"
          >
            Open reports →
          </Link>
        </>
      ) : null}

      {speech ? <p className="mt-4 text-xs leading-relaxed text-muted">“{speech}”</p> : null}
    </div>
  );
}

function PaymentCard({
  record,
  onConfirm,
  onDeny,
}: {
  record: PaymentRecord;
  onConfirm: () => void;
  onDeny: () => void;
}) {
  return (
    <div className="mt-4 rounded-3xl border-2 border-ink bg-white p-6 shadow-card">
      <div className="flex items-center justify-between">
        <Badge tone="accent">🔒 Payment received</Badge>
        <span className="text-xs text-muted">{record.customer_name}</span>
      </div>

      <p className="tabular mt-5 text-4xl font-semibold">{inr(record.amount_paise)}</p>
      <p className="mt-1 text-sm text-muted">{record.mode} · received</p>

      {record.allocations.length > 0 ? (
        <ul className="mt-5 divide-y divide-line rounded-2xl border border-line">
          {record.allocations.map((a) => (
            <li key={a.invoice_id} className="flex items-baseline justify-between px-4 py-2.5 text-sm">
              <span>{a.number}</span>
              <span className="tabular font-medium">{inr(a.amount_paise)}</span>
            </li>
          ))}
        </ul>
      ) : null}

      <div className="mt-4 space-y-1 text-sm">
        {record.uninvoiced_paise > 0 ? (
          <SummaryRow label="Older balance" value={inr(record.uninvoiced_paise)} />
        ) : null}
        {record.advance_paise > 0 ? (
          <SummaryRow label="Advance" value={inr(record.advance_paise)} />
        ) : null}
        <SummaryRow label="Balance" value={inr(Math.max(record.balance_after, 0))} />
      </div>

      <Actions confirmLabel="Yes, record it" onConfirm={onConfirm} onDeny={onDeny} />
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
