BIN := bin
GO ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null)
LDFLAGS := -X main.version=$(VERSION)

.PHONY: build pool-binary test lint dev run install up clean-dev graph

build:
	@mkdir -p $(BIN)
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BIN)/lattice.tmp ./cmd/lattice && mv $(BIN)/lattice.tmp $(BIN)/lattice
	$(GO) build -o $(BIN)/fakeagent.tmp ./cmd/fakeagent && mv $(BIN)/fakeagent.tmp $(BIN)/fakeagent

# The linux/amd64 lattice the pool sandboxes run; lattice pool puts it on the volume.
# It follows LATTICE_HOME, as lattice looks for it there.
POOL_BIN ?= $(or $(LATTICE_HOME),$(HOME)/.lattice)/pools/lattice-linux-amd64
pool-binary:
	@mkdir -p $(dir $(POOL_BIN))
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -ldflags "$(LDFLAGS)" -o $(POOL_BIN).tmp ./cmd/lattice && mv $(POOL_BIN).tmp $(POOL_BIN)

test: SHELL := /bin/bash
test:
	@mkdir -p "$(HOME)/.lattice/logs"
	set -o pipefail; $(GO) test ./... 2>&1 | tee -a "$(HOME)/.lattice/logs/test.log"

# golangci-lint v2 (.golangci.yml) on what changed since main, as CI gates it.
# LINT_BASE=<rev> moves the base; LINT_BASE= lints everything.
LINT_BASE ?= main
GOLANGCI_LINT ?= $(or $(shell command -v golangci-lint),$(shell go env GOPATH)/bin/golangci-lint)
lint:
	$(GOLANGCI_LINT) run $(if $(LINT_BASE),--new-from-merge-base=$(LINT_BASE)) ./...

install: build
	mkdir -p $(HOME)/.local/bin
	ln -sf $(CURDIR)/$(BIN)/lattice $(HOME)/.local/bin/lattice
	# The old name keeps working for now.
	ln -sf $(CURDIR)/$(BIN)/lattice $(HOME)/.local/bin/fleet

dev:
	./scripts/dev.sh

run: build
	$(BIN)/lattice ui

up: build
	$(BIN)/lattice up

clean-dev:
	tmux -L lattice-dev kill-server 2>/dev/null || true

# Code graph of this repo for agents, outside the checkout.
graph: build
	$(BIN)/lattice graph -C .

