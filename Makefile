BINARY  := agent-otel
MODULE  := $(shell go list -m)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X $(MODULE)/internal/buildinfo.Version=$(VERSION) \
	-X $(MODULE)/internal/buildinfo.Commit=$(COMMIT) \
	-X $(MODULE)/internal/buildinfo.Date=$(DATE)

.DEFAULT_GOAL := help

.PHONY: help build run test cover lint fmt vuln tidy-check ci docker up down rename clean

help: ## Show targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-12s %s\n", $$1, $$2}'

build: ## Build the binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(BINARY) ./cmd/sidecar

run: build ## Build and run the sidecar
	./bin/$(BINARY) serve

test: ## Run tests with race detector
	go test -race -shuffle=on -count=1 ./...

cover: ## Run tests with coverage report
	go test -race -shuffle=on -count=1 -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

lint: ## Run golangci-lint
	golangci-lint run ./...

fmt: ## Format code
	golangci-lint fmt ./...

vuln: ## Scan for known vulnerabilities
	go tool govulncheck ./...

tidy-check: ## Fail if go.mod/go.sum are not tidy
	go mod tidy -diff

ci: tidy-check lint test vuln build ## Everything CI runs

docker: ## Build the container image
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t $(BINARY):$(VERSION) .

up: ## Start the local stack (sidecar + Grafana LGTM) on :4820 and :3000
	docker compose -f deploy/compose.yaml up --build -d

down: ## Stop the local stack
	docker compose -f deploy/compose.yaml down

rename: ## Rename the project: make rename NAME=new-name [MODULE_PATH=github.com/x/new-name]
	@test -n "$(NAME)" || (echo "NAME is required" && exit 1)
	./scripts/rename.sh "$(NAME)" "$(MODULE_PATH)"

clean: ## Remove build artifacts
	rm -rf bin dist coverage.out
