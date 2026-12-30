GO ?= go

.PHONY: build check test
build:
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/lure ./cmd/lure

check:
	@test -z "$$($(GO) fmt ./...)"
	$(GO) vet ./...
	$(GO) test -race ./...
	$(GO) mod verify

test:
	$(GO) test ./...
