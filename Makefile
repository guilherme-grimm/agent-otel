.DEFAULT_GOAL := help

.PHONY: help build test lint fmt vuln tidy-check pi sessions ci up down clean

help: ## Show targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

build: ## Build the binary into bin/
	CGO_ENABLED=0 go build -trimpath -o bin/agent-otel .

test: ## Run tests with race detector
	go test -race -shuffle=on -count=1 ./...

lint: ## Run golangci-lint
	golangci-lint run ./...

fmt: ## Format code
	golangci-lint fmt ./...

vuln: ## Scan for known vulnerabilities
	go tool govulncheck ./...

tidy-check: ## Fail if go.mod/go.sum are not tidy
	go mod tidy -diff

pi: ## Typecheck and test the Pi extension
	cd integrations/pi && npm ci && npm run typecheck && npm test

sessions: ## Test the session title exporter
	cd integrations/sessions && python3 -m unittest sessions_test

ci: tidy-check lint test vuln build pi sessions ## Everything CI runs

up: ## Start the local LGTM stack: Grafana :3000, OTLP :4317/:4318
	docker compose -f deploy/compose.yaml up -d

down: ## Stop the local LGTM stack
	docker compose -f deploy/compose.yaml down

clean: ## Remove build artifacts
	rm -rf bin coverage.out
