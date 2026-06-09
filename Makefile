GO ?= go
PREPROD_BINARY := /tmp/csvql-preprod/csvql

.PHONY: fmt fmt-check tidy tidy-check test vet race cover build validate

fmt:
	gofmt -w cmd internal

fmt-check:
	@bad=$$(gofmt -l cmd internal); \
	if [ -n "$$bad" ]; then \
		echo "gofmt needed in:"; \
		echo "$$bad"; \
		exit 1; \
	fi

tidy:
	$(GO) mod tidy

tidy-check:
	@$(GO) mod tidy
	@if [ -n "$$(git status --porcelain -- go.mod go.sum)" ]; then \
		echo "go mod tidy changed go.mod or go.sum"; \
		git status --porcelain -- go.mod go.sum; \
		exit 1; \
	fi

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

race:
	$(GO) test -race ./...

cover:
	$(GO) test -cover ./...

build:
	mkdir -p $$(dirname $(PREPROD_BINARY))
	$(GO) build -o $(PREPROD_BINARY) ./cmd/csvql

validate: tidy-check fmt-check test vet race cover build
