"use client";

import { useEffect, useState } from "react";
import {
  clearVoiceDebugLog,
  getVoiceDebugLog,
  onVoiceDebugLog,
  type DebugEntry,
} from "@/lib/voice";

/**
 * #debug panel: shows everything crossing the browser/STT/LLM boundary for
 * the current interface. Rendered only when the URL contains #debug.
 * Rows: audio utterances sent up, WS messages sent up, server events down
 * (transcript incl. raw text, proposal/answer/clarify/error, and the debug
 * snapshot with parse intent, LLM calls and page context).
 */
export default function VoiceDebugPanel() {
  const [, setTick] = useState(0);

  useEffect(() => onVoiceDebugLog(() => setTick((t) => t + 1)), []);

  const entries = getVoiceDebugLog().slice().reverse();

  return (
    <section className="mt-6 rounded-3xl border border-dashed border-ink/40 bg-amber-50/60 p-4">
      <div className="flex items-center justify-between">
        <p className="text-sm font-semibold">Debug · voice pipeline (#debug)</p>
        <button
          onClick={() => clearVoiceDebugLog()}
          className="rounded-md border border-line bg-white px-2 py-1 text-[11px] font-medium text-muted transition hover:border-ink"
        >
          Clear
        </button>
      </div>
      <p className="mt-1 text-[11px] leading-relaxed text-muted">
        Up: audio + WS messages sent. Down: transcript (raw / refined), parser intent, LLM usage, proposals.
        Newest first.
      </p>
      {entries.length === 0 ? (
        <p className="mt-3 text-xs text-muted">No turns yet. Speak or type something.</p>
      ) : (
        <div className="mt-3 max-h-[420px] space-y-2 overflow-y-auto">
          {entries.map((e, i) => (
            <DebugRow key={`${e.t}-${i}`} entry={e} />
          ))}
        </div>
      )}
    </section>
  );
}

function DebugRow({ entry }: { entry: DebugEntry }) {
  const [open, setOpen] = useState(false);
  const color =
    entry.dir === "up" ? "text-sky-800" : entry.dir === "audio" ? "text-violet-800" : "text-emerald-800";
  return (
    <div className="rounded-xl border border-line bg-white px-3 py-2">
      <button onClick={() => setOpen((v) => !v)} className="flex w-full items-center gap-2 text-left">
        <span className={`text-[10px] font-bold uppercase ${color}`}>
          {entry.dir === "up" ? "↑ up" : entry.dir === "audio" ? "◉ mic" : "↓ down"}
        </span>
        <span className="truncate text-[11px] font-medium">{entry.kind}</span>
        <span className="truncate text-[11px] text-muted">{entry.summary}</span>
      </button>
      {open ? (
        <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-ink px-3 py-2 text-[10px] leading-relaxed text-white">
          {safeJson(entry.data)}
        </pre>
      ) : null}
    </div>
  );
}

function safeJson(data: unknown): string {
  try {
    return JSON.stringify(data, null, 1).slice(0, 8000);
  } catch {
    return String(data).slice(0, 2000);
  }
}
