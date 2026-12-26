GO ?= go
BINARY ?= agent-session-clean
CMD_PACKAGE ?= ./cmd/agent-session-clean

.DEFAULT_GOAL := build

.PHONY: build clean

build:
	@mkdir -p $(dir $(BINARY))
	$(GO) build -buildvcs=false -o $(BINARY) $(CMD_PACKAGE)

clean:
	$(RM) $(BINARY)
