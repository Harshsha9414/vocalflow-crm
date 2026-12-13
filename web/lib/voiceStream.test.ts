import { test } from "node:test";
import assert from "node:assert/strict";

import {
  AudioQueue,
  LinkController,
  TurnTracker,
  bargeIn,
  dropSocketAudio,
  handleServerFrame,
  type AudioSink,
  type ServerFrame,
} from "./voiceStream.ts";

function fakeSink() {
  const played: number[] = [];
  const stops: number[] = [];
  const sink: AudioSink = {
    play(pcm) {
      played.push(pcm.length);
    },
    stop() {
      stops.push(1);
    },
  };
  return { sink, played, stops };
}

function audioFrame(turnSeq: number, sentence: number, bytes = 8 * 1024): ServerFrame {
  // Valid base64 of `bytes` zero bytes, built cheaply.
  const b64 = Buffer.alloc(bytes).toString("base64");
  return { type: "audio", turn_seq: turnSeq, sentence_index: sentence, sample_rate: 16000, audio: b64 };
}

test("older turn_seq frames are dropped", () => {
  const tracker = new TurnTracker();
  const { sink, played } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  handleServerFrame(audioFrame(2, 0), tracker, queue);
  assert.equal(played.length, 1);
  assert.equal(tracker.current(), 2);

  // A frame from turn 1 arriving late must not play.
  handleServerFrame(audioFrame(1, 3), tracker, queue);
  assert.equal(played.length, 1);

  // A newer turn is accepted.
  handleServerFrame(audioFrame(3, 0), tracker, queue);
  assert.equal(played.length, 2);
  assert.equal(tracker.current(), 3);
});

test("stale partial/final captions are ignored", () => {
  const tracker = new TurnTracker();
  const { sink } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  const seen: string[] = [];
  const handlers = {
    onPartial: (text: string) => seen.push("partial:" + text),
    onFinal: (text: string) => seen.push("final:" + text),
  };

  handleServerFrame({ type: "final", turn_seq: 5, text: "haan" }, tracker, queue, handlers);
  handleServerFrame({ type: "final", turn_seq: 4, text: "stale" }, tracker, queue, handlers);

  assert.deepEqual(seen, ["final:haan"]);
});

test("multi-chunk sentence plays in order and drains fully", () => {
  const tracker = new TurnTracker();
  const { sink, played } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  handleServerFrame(audioFrame(1, 0), tracker, queue);
  handleServerFrame(audioFrame(1, 1), tracker, queue);
  handleServerFrame(audioFrame(1, 2), tracker, queue);

  assert.equal(played.length, 3, "every chunk of consecutive sentences must play");
  assert.deepEqual(queue.played, [0, 1, 2]);
  assert.equal(queue.size(), 0, "queue drained");
  assert.ok(played.every((n) => n === 8 * 1024), "8 KB chunks preserved intact");
});

test("flush_audio stops playback and clears queued audio", () => {
  const tracker = new TurnTracker();
  const { sink, played, stops } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  handleServerFrame(audioFrame(1, 0), tracker, queue);
  assert.equal(played.length, 1);

  handleServerFrame({ type: "flush_audio", turn_seq: 1 }, tracker, queue);
  assert.equal(stops.length, 1, "playback stopped immediately");

  // Anything still in flight from the flushed turn must not play.
  handleServerFrame(audioFrame(1, 4), tracker, queue);
  assert.equal(played.length, 1);
});

test("interrupted also stops playback and reports the turn", () => {
  const tracker = new TurnTracker();
  const { sink, stops } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  let interrupted = -1;
  handleServerFrame(audioFrame(2, 0), tracker, queue);
  handleServerFrame({ type: "interrupted", turn_seq: 2 }, tracker, queue, {
    onInterrupted: (seq: number) => {
      interrupted = seq;
    },
  });

  assert.equal(stops.length, 1);
  assert.equal(interrupted, 2);
});

test("local barge-in emits and flushes before any round-trip", () => {
  const tracker = new TurnTracker();
  const { sink, stops } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  handleServerFrame(audioFrame(3, 0), tracker, queue);

  const sent: Record<string, unknown>[] = [];
  bargeIn(tracker, queue, (frame) => sent.push(frame));

  assert.equal(stops.length, 1, "local playback flushed immediately");
  assert.deepEqual(sent, [{ type: "barge_in" }], "server told once");

  // The flushed turn cannot resume.
  handleServerFrame(audioFrame(3, 1), tracker, queue);
  assert.equal(stops.length, 1);
});

test("speaking and idle drive the UI state", () => {
  const tracker = new TurnTracker();
  const { sink } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  const states: string[] = [];
  const handlers = {
    onSpeaking: (seq: number) => states.push("speaking:" + seq),
    onIdle: (seq: number) => states.push("idle:" + seq),
  };

  handleServerFrame({ type: "speaking", turn_seq: 1 }, tracker, queue, handlers);
  handleServerFrame({ type: "idle", turn_seq: 1 }, tracker, queue, handlers);

  assert.deepEqual(states, ["speaking:1", "idle:1"]);
});

test("reconnect backoff is jittered, capped and resets on ready", () => {
  const link = new LinkController();
  const delays: number[] = [];
  for (let i = 0; i < 4; i++) {
    delays.push(link.disconnect(() => 0.5) as number);
  }
  assert.deepEqual(delays, [500, 1000, 2000, 4000], "500ms → 1s → 2s → 4s");
  assert.equal(link.status, "reconnecting");
  assert.equal(link.retries, 4);

  assert.equal(link.disconnect(() => 0.5), 5000, "the ladder caps at 5s");
  link.ready();
  assert.equal(link.status, "idle", "ready restores idle");
  assert.equal(link.retries, 0, "ready resets the retry budget");
});

test("reconnect budget closes after eight attempts", () => {
  const link = new LinkController();
  for (let i = 0; i < 8; i++) {
    assert.notEqual(link.disconnect(() => 0.5), null, `attempt ${i + 1} schedules`);
  }
  assert.equal(link.disconnect(() => 0.5), null, "ninth failure gives up");
  assert.equal(link.status, "closed");
});

test("reconnect drops pre-disconnect audio and keeps turn_seq monotonic", () => {
  const tracker = new TurnTracker();
  const { sink, played, stops } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  handleServerFrame(audioFrame(5, 0), tracker, queue);
  assert.equal(played.length, 1);
  assert.equal(tracker.current(), 5);

  // The socket closed: in-flight audio from turn 5 must never play later.
  dropSocketAudio(tracker, queue);
  assert.equal(stops.length, 1, "old playback stopped on disconnect");

  handleServerFrame(audioFrame(5, 1), tracker, queue);
  assert.equal(played.length, 1, "stale pre-disconnect frame dropped");

  // The resumed server session continues at turn 6.
  handleServerFrame(audioFrame(6, 0), tracker, queue);
  assert.equal(played.length, 2, "new turn accepted");
  assert.equal(tracker.current(), 6);

  // A very late turn-5 frame still cannot move the sequence backwards.
  handleServerFrame(audioFrame(5, 2), tracker, queue);
  assert.equal(played.length, 2);
  assert.equal(tracker.current(), 6);
});

test("ready after reconnect restores idle and accepts the next turn", () => {
  const link = new LinkController();
  link.disconnect(() => 0.5);
  assert.equal(link.status, "reconnecting");

  const tracker = new TurnTracker();
  const { sink } = fakeSink();
  const queue = new AudioQueue(sink, tracker);
  handleServerFrame(audioFrame(7, 0), tracker, queue);
  dropSocketAudio(tracker, queue);

  link.ready();
  assert.equal(link.status, "idle");

  const states: string[] = [];
  handleServerFrame({ type: "idle", turn_seq: 7 }, tracker, queue, {
    onIdle: (seq: number) => states.push("idle:" + seq),
  });
  assert.deepEqual(states, ["idle:7"]);
});

test("dictation finals with turn_seq 0 are not treated as flushed", () => {
  const tracker = new TurnTracker();
  const { sink } = fakeSink();
  const queue = new AudioQueue(sink, tracker);

  const seen: string[] = [];
  handleServerFrame({ type: "final", turn_seq: 0, text: "sharma at okaxis" }, tracker, queue, {
    onFinal: (text: string) => seen.push("final:" + text),
  });
  assert.deepEqual(seen, ["final:sharma at okaxis"], "onboarding transcript must reach the page");

  // A real conversation turn still advances the tracker normally afterwards.
  handleServerFrame({ type: "final", turn_seq: 1, text: "haan" }, tracker, queue, {
    onFinal: (text: string) => seen.push("final:" + text),
  });
  assert.equal(tracker.current(), 1);
});
