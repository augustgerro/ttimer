BIN_NAME := ttimer
PREFIX ?= $(HOME)/.local
DIST_DIR := dist

.PHONY: all build build-all build-universal test lint install clean

all: build

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN_NAME) ./cmd/ttimer

build-all:
	mkdir -p $(DIST_DIR)
	# Darwin ARM64 (Apple Silicon) & AMD64 (Intel)
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BIN_NAME)_darwin_arm64 ./cmd/ttimer
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BIN_NAME)_darwin_amd64 ./cmd/ttimer
	# Linux ARM64 & AMD64
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BIN_NAME)_linux_arm64 ./cmd/ttimer
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(DIST_DIR)/$(BIN_NAME)_linux_amd64 ./cmd/ttimer
	@echo "All binaries built in $(DIST_DIR)/"

build-universal: build-all
	lipo -create -output $(BIN_NAME) $(DIST_DIR)/$(BIN_NAME)_darwin_arm64 $(DIST_DIR)/$(BIN_NAME)_darwin_amd64
	@echo "Created macOS Universal binary: $(BIN_NAME) (arm64 + x86_64)"

test:
	go test -v -race -timeout=30s ./...

install: build-universal
	mkdir -p $(PREFIX)/bin
	cp $(BIN_NAME) $(PREFIX)/bin/$(BIN_NAME)
	ln -sf $(PREFIX)/bin/$(BIN_NAME) $(PREFIX)/bin/t
	@echo "Installed Universal binary $(BIN_NAME) and alias 't' to $(PREFIX)/bin"

clean:
	rm -rf $(BIN_NAME) $(DIST_DIR)
