.PHONY: test build build-all release-assets install-plugin reinstall-plugin setup uninstall-plugin dump-command-usage clean

BIN_DIR := plugin/bin
LDFLAGS := -s -w
PLUGIN_NAME := antigravity-token-watcher

test:
	go test -race -v ./...

build:
	@GOOS=$$(go env GOOS) GOARCH=$$(go env GOARCH); \
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/agy-token-watcher-$${GOOS}-$${GOARCH}" ./cmd/agy-token-watcher
	chmod +x "$(BIN_DIR)/agy-token-watcher"

build-all:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/agy-token-watcher-linux-amd64" ./cmd/agy-token-watcher
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/agy-token-watcher-linux-arm64" ./cmd/agy-token-watcher
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/agy-token-watcher-darwin-amd64" ./cmd/agy-token-watcher
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/agy-token-watcher-darwin-arm64" ./cmd/agy-token-watcher
	chmod +x "$(BIN_DIR)/agy-token-watcher"

release-assets: build-all
	mkdir -p dist
	cp "$(BIN_DIR)/agy-token-watcher-linux-amd64" \
	   "$(BIN_DIR)/agy-token-watcher-linux-arm64" \
	   "$(BIN_DIR)/agy-token-watcher-darwin-amd64" \
	   "$(BIN_DIR)/agy-token-watcher-darwin-arm64" \
	   dist/
	cd dist && (sha256sum agy-token-watcher-* 2>/dev/null || shasum -a 256 agy-token-watcher-*) > checksums.txt

install-plugin:
	chmod +x "$(BIN_DIR)/agy-token-watcher"
	agy plugin validate --strict ./plugin
	agy plugin install ./plugin

reinstall-plugin:
	agy plugin uninstall $(PLUGIN_NAME) || true
	$(MAKE) install-plugin
	agy plugin enable $(PLUGIN_NAME)
	"$(BIN_DIR)/agy-token-watcher" restart || true

setup:
	$(MAKE) build-all
	$(MAKE) install-plugin
	agy plugin enable $(PLUGIN_NAME)

uninstall-plugin:
	agy plugin disable $(PLUGIN_NAME) || true
	agy plugin uninstall $(PLUGIN_NAME) || true

dump-command-usage:
	"$(BIN_DIR)/agy-token-watcher" dump-command-usage

clean:
	rm -f "$(BIN_DIR)"/agy-token-watcher-*
	rm -rf dist
