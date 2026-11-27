BIN_NAME := ttimer
PREFIX ?= $(HOME)/.local

.PHONY: all build test lint install clean

all: build

build:
	CGO_ENABLED=0 go build -ldflags="-s -w" -o $(BIN_NAME) ./cmd/ttimer

test:
	go test -v -race -timeout=30s ./...

install: build
	mkdir -p $(PREFIX)/bin
	cp $(BIN_NAME) $(PREFIX)/bin/$(BIN_NAME)
	ln -sf $(PREFIX)/bin/$(BIN_NAME) $(PREFIX)/bin/t
	@echo "Installed $(BIN_NAME) and alias 't' to $(PREFIX)/bin"

clean:
	rm -f $(BIN_NAME)
