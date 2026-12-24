GO ?= go

.PHONY: scheme scheme-check
scheme:
	$(GO) run ./cmd/schemegen

scheme-check:
	$(GO) run ./cmd/schemegen -check
	$(GO) test ./cmd/schemegen ./schemelib
