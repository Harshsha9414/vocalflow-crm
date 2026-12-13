"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { MicVAD as MicVADInstance } from "@ricky0123/vad-web";
import { newTurnID, VoiceSocket, voiceSessionID, type ServerEvent } from "@/lib/voice";

export type DictationState = "idle" | "connecting" | "listening" | "hearing" | "thinking" | "ready" | "error";

type Options = {
  language: string;
  onTranscript: (text: string) => void;
  onError?: (message: string) => void;
};

/**
 * One-utterance-at-a-time dictation. It deliberately pauses after each
 * transcript so onboarding can ask a confirmation question without the next
 * sentence being swallowed.
 */
export function useDictation({ language, onTranscript, onError }: Options) {
  const [state, setState] = useState<DictationState>("idle");
  const [level, setLevel] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const sockRef = useRef<VoiceSocket | null>(null);
  const vadRef = useRef<MicVADInstance | null>(null);
  const ctxRef = useRef<AudioContext | null>(null);
  const lastLevelRef = useRef(0);
  const languageRef = useRef(language);
  const transcriptRef = useRef(onTranscript);
  const errorRef = useRef(onError);
  const mountedRef = useRef(true);
  const activeRef = useRef(false);

  useEffect(() => {
    languageRef.current = language;
    // The live STT language is chosen when the socket is dialled. Onboarding
    // changes language between steps (e.g. English for a UPI ID), so drop the
    // old socket and let the next start dial with the new language.
    const old = sockRef.current;
    sockRef.current = null;
    old?.close();
  }, [language]);
  useEffect(() => {
    transcriptRef.current = onTranscript;
    errorRef.current = onError;
  }, [onTranscript, onError]);

  const handleEvent = useCallback((event: ServerEvent) => {
    if (!mountedRef.current) return;
    if (event.type === "transcript") {
      if (event.interim) return;
      activeRef.current = false;
      setState("ready");
      void vadRef.current?.pause();
      transcriptRef.current(event.text);
      return;
    }
    if (event.type === "error") {
      activeRef.current = false;
      void vadRef.current?.pause();
      setState("error");
      setError(event.message_en);
      errorRef.current?.(event.message_en);
    }
  }, []);

  const start = useCallback(async () => {
    setError(null);
    activeRef.current = true;
    setState("connecting");

    if (!("mediaDevices" in navigator)) {
      setState("error");
      setError("This browser cannot use the microphone. Try Chrome.");
      return;
    }

    // The AudioContext must be created and resumed inside the click gesture.
    if (!ctxRef.current) {
      let ctx: AudioContext;
      try {
        ctx = new AudioContext({ sampleRate: 16000 });
      } catch {
        ctx = new AudioContext();
      }
      void ctx.resume();
      ctxRef.current = ctx;
    }

    try {
      let sock = sockRef.current;
      if (!sock) {
        sock = new VoiceSocket("dictation", languageRef.current);
        sock.on(handleEvent);
        sockRef.current = sock;
      }
      await sock.connect();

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
              audio: {
                echoCancellation: true,
                noiseSuppression: true,
                autoGainControl: true,
                channelCount: 1,
              },
            }),
          onSpeechStart: () => {
            setState("hearing");
            sockRef.current?.send({
              type: "start",
              session_id: voiceSessionID(),
              turn_id: newTurnID(),
              language: languageRef.current,
              mode: "dictation",
            });
          },
          onSpeechEnd: (audio: Float32Array) => {
            sockRef.current?.sendAudio(audio);
            sockRef.current?.send({ type: "utterance_end" });
            setState("thinking");
          },
          onVADMisfire: () => setState("listening"),
          onFrameProcessed: (_probabilities, frame) => {
            if (!frame?.length) return;
            let sum = 0;
            for (let i = 0; i < frame.length; i += 1) sum += frame[i] * frame[i];
            const rms = Math.sqrt(sum / Math.max(1, frame.length));
            const next = Math.min(1, rms * 9);
            if (Math.abs(next - lastLevelRef.current) > 0.05) {
              lastLevelRef.current = next;
              setLevel(next);
            }
          },
        });
        vadRef.current = vad;
      }

      if (!activeRef.current) return;
      try {
        await vadRef.current.start();
      } catch {
        /* already running */
      }
      if (!activeRef.current) return;
      setState("listening");
    } catch {
      setState("error");
      setError("Could not start the microphone. Allow access and try again.");
    }
  }, [handleEvent]);

  const listenAgain = useCallback(async () => {
    setError(null);
    activeRef.current = true;
    setState("listening");
    try {
      await vadRef.current?.start();
    } catch {
      /* already running */
    }
  }, []);

  const pause = useCallback(() => {
    activeRef.current = false;
    void vadRef.current?.pause();
    setState("idle");
  }, []);

  const stop = useCallback(() => {
    activeRef.current = false;
    void vadRef.current?.destroy();
    vadRef.current = null;
    void ctxRef.current?.close();
    ctxRef.current = null;
    sockRef.current?.close();
    sockRef.current = null;
    setState("idle");
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      activeRef.current = false;
      const vad = vadRef.current;
      vadRef.current = null;
      void vad?.destroy();
      void ctxRef.current?.close();
      ctxRef.current = null;
      sockRef.current?.close();
      sockRef.current = null;
    };
  }, []);

  return { state, level, error, start, listenAgain, pause, stop, setState };
}
