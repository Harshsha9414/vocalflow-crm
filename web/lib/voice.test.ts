import { test } from "node:test";
import assert from "node:assert/strict";

import { withVoiceLanguage } from "./voiceUrl.ts";

test("withVoiceLanguage carries a supported spoken language", () => {
  assert.match(withVoiceLanguage("ws://localhost:8080/ws/voice", "hi"), /[?&]language=hi(&|$)/);
  assert.match(
    withVoiceLanguage("ws://localhost:8080/ws/voice?mode=dictation", "hinglish"),
    /[?&]language=hinglish(&|$)/,
  );
});

test("withVoiceLanguage drops an unsupported language", () => {
  assert.doesNotMatch(withVoiceLanguage("ws://localhost:8080/ws/voice", "fr"), /language=/);
});
