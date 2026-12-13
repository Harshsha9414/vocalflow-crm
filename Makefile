SHELL := /bin/bash
.DEFAULT_GOAL := help

.PHONY: help up down logs ps check typecheck test eval fetch-llm reset voice-eval voice-live-smoke cutover-verify

help:
	@echo "make up          - docker compose up --build (works with no .env)"
	@echo "make down        - stop the stack"
	@echo "make logs        - follow api and web logs"
	@echo "make check       - gofmt + go test + tsc (run before every deploy)"
	@echo "make evalvoice   - score the recorded shop clips: STT slots + confirmation gate"
	@echo "make load        - 50 concurrent turns against the turn machine"
	@echo "make e2e         - full browser suite (needs Chrome; API_BASE/WEB_BASE)"
	@echo "make phase0      - conversational voice: turn/barge-in + gate + embeddings harness"
	@echo "make sarvam      - live smoke test: realtime STT + streaming TTS (needs SARVAM_API_KEY)"
	@echo "make converse    - live full-duplex gateway: mic clip -> STT -> reply audio -> barge-in"
	@echo "make db-scenarios- Phase 2 DB-backed scenarios against the compose stack"
	@echo "make voice-eval  - deterministic gateway→brain→tools→memory suite against real Mongo"
	@echo "make voice-live-smoke - 3 real Sarvam+Groq+Mongo round-trips (needs keys)"
	@echo "make cutover-verify  - preflight, rollback tag, deploy and voice health checks"
	@echo "make voice-protocol- browser streaming protocol tests (turn_seq, audio queue, flush, barge-in)"
	@echo "make brain-smoke - live Groq multi-turn walkthrough against real Mongo"
	@echo "make recorder    - serve the eval clip recorder on :8099"
	@echo "make fetch-llm   - download the optional local Qwen3-0.6B model"
	@echo "make reset       - wipe volumes and rebuild from scratch"

up:
	docker compose up --build

down:
	docker compose down

logs:
	docker compose logs -f api web

ps:
	docker compose ps

check:
	@cd api && out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	@cd api && GOTOOLCHAIN=go1.27.4 go test ./...
	@cd web && npx tsc --noEmit
	@echo "check: ok"

typecheck:
	cd web && npx tsc --noEmit

test: check

evalvoice:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/evalvoice -clips ../eval -out ../eval/report.json

load:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/loadtest -base $${API_BASE:-http://localhost:8080}

e2e:
	@cd tests/e2e && npm install --no-audit --no-fund >/dev/null && \
		API_BASE=$${API_BASE:-http://localhost:8080} WEB_BASE=$${WEB_BASE:-http://localhost:3000} \
		node full-suite.mjs

phase0:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/phase0 selfcheck

sarvam:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/phase0 sarvam-stt -file ../eval/bill-01.wav -realtime
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/phase0 sarvam-tts -reuse

converse:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/phase0 converse -file ../eval/bill-02.wav -barge 120ms -barge-in

voice-protocol:
	@cd web && npm run -s test:voice

db-scenarios:
	@./scripts/db-scenarios.sh 'TestInvoice|TestVoid|TestUnspoken|TestPayment|TestComposite|TestVoidPayment|TestDelete|TestAddStock|TestCreateCustomer|TestCreateNote|TestCrossTenant|TestMemory|TestMemoryConfirmation|TestMemoryCrossSession|TestSessionCloseSummary|TestMemoryForgetAndBudget|TestStockNewItemCreatesItemAndLearnsName'

voice-eval:
	@BIN=vf-voiceeval ./scripts/db-scenarios.sh 'TestVoiceEval' ./internal/voiceeval/

voice-live-smoke:
	@BIN=vf-livesmoke TAGS=live_smoke ./scripts/db-scenarios.sh 'TestLiveSmoke' ./internal/voiceeval/

cutover-verify:
	@./scripts/cutover-verify.sh

brain-smoke:
	@LLM_MODEL=$${LLM_MODEL:-openai/gpt-oss-120b} ./scripts/db-scenarios.sh TestLiveGroqWalkthrough

recorder:
	@echo "open http://localhost:8099/scripts/recorder/"
	@python3 -m http.server 8099

fetch-llm:
	./scripts/fetch-llm-model.sh

reset:
	docker compose down -v
	docker compose up --build
