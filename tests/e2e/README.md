# End-to-end verification

Drives the real stack in Chrome and checks every feature: onboarding, language gate, consent,
microphone → Moonshine → proposal → commit, stock with ambiguity, GST invoices, PDF, QR, void,
payments/advances, statement, queries, CSV export, demo seed/purge, recovery escalation, accessibility
and mobile overflow.

## Run

```bash
# from the repo root, with the stack up
cd tests/e2e
npm install
npx playwright install chrome   # or use an existing Google Chrome

API_BASE=http://localhost:8080 WEB_BASE=http://localhost:3000 npm test
```

On a machine where port 8080 is taken (the API on 8081):

```bash
API_BASE=http://localhost:8081 WEB_BASE=http://localhost:3000 npm test
```

The real-audio check is skipped by default. To include it on macOS:

```bash
say -v Rishi -o /tmp/cmd.aiff "Add customer Rakesh Sharma, phone nine eight seven six five four three two one zero"
afconvert -f WAVE -d LEI16@16000 -c 1 /tmp/cmd.aiff /tmp/cmd.wav
python3 - <<'PY'
import wave
w=wave.open('/tmp/cmd.wav','rb'); p=w.getparams(); f=w.readframes(w.getnframes()); w.close()
o=wave.open('/tmp/cmd_loop.wav','wb'); o.setparams(p); o.writeframes(f+b'\x00'*(p.framerate*2*2)); o.close()
PY
E2E_AUDIO=1 API_BASE=http://localhost:8081 WEB_BASE=http://localhost:3000 npm test
```

The suite creates its own users; it does not touch existing data. It does seed demo data into its own
businesses and leaves the accounts behind.
