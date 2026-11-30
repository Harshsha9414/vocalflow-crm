SHELL := /bin/bash
.DEFAULT_GOAL := help

.PHONY: help up down logs ps check typecheck test eval fetch-llm reset

help:
	@echo "make up          - docker compose up --build (works with no .env)"
	@echo "make down        - stop the stack"
	@echo "make logs        - follow api and web logs"
	@echo "make check       - gofmt + go test + tsc (run before every deploy)"
	@echo "make eval        - 50-case accuracy gates (zero money errors)"
	@echo "make load        - 50 concurrent turns against the turn machine"
	@echo "make e2e         - full browser suite (needs Chrome; API_BASE/WEB_BASE)"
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

eval:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/eval -corpus ../eval/corpus.json

load:
	@cd api && GOTOOLCHAIN=go1.27.4 go run ./cmd/loadtest -base $${API_BASE:-http://localhost:8080}

e2e:
	@cd tests/e2e && npm install --no-audit --no-fund >/dev/null && \
		API_BASE=$${API_BASE:-http://localhost:8080} WEB_BASE=$${WEB_BASE:-http://localhost:3000} \
		node full-suite.mjs

fetch-llm:
	./scripts/fetch-llm-model.sh

reset:
	docker compose down -v
	docker compose up --build
