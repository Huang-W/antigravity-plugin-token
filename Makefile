.PHONY: test build build-all release-assets install-plugin reinstall-plugin setup uninstall-plugin dump-command-usage clean

BIN_DIR := plugin/bin
LDFLAGS := -s -w
PLUGIN_NAME := agy-token

test:
	go test -race -v ./...

build:
	@GOOS=$$(go env GOOS) GOARCH=$$(go env GOARCH); \
	EXT=""; if [ "$${GOOS}" = "windows" ]; then EXT=".exe"; fi; \
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-$${GOOS}-$${GOARCH}$${EXT}" ./cmd/antigravity-plugin-token
	chmod +x "$(BIN_DIR)/antigravity-plugin-token"

build-all:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-linux-amd64" ./cmd/antigravity-plugin-token
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-linux-arm64" ./cmd/antigravity-plugin-token
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-darwin-amd64" ./cmd/antigravity-plugin-token
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-darwin-arm64" ./cmd/antigravity-plugin-token
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-windows-amd64.exe" ./cmd/antigravity-plugin-token
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags="$(LDFLAGS)" -o "$(BIN_DIR)/antigravity-plugin-token-windows-arm64.exe" ./cmd/antigravity-plugin-token
	chmod +x "$(BIN_DIR)/antigravity-plugin-token"

release-assets: build-all
	mkdir -p dist
	cp "$(BIN_DIR)/antigravity-plugin-token-linux-amd64" \
	   "$(BIN_DIR)/antigravity-plugin-token-linux-arm64" \
	   "$(BIN_DIR)/antigravity-plugin-token-darwin-amd64" \
	   "$(BIN_DIR)/antigravity-plugin-token-darwin-arm64" \
	   "$(BIN_DIR)/antigravity-plugin-token-windows-amd64.exe" \
	   "$(BIN_DIR)/antigravity-plugin-token-windows-arm64.exe" \
	   dist/
	cd dist && (sha256sum antigravity-plugin-token-* 2>/dev/null || shasum -a 256 antigravity-plugin-token-*) > checksums.txt

install-plugin:
	chmod +x "$(BIN_DIR)/antigravity-plugin-token"
	agy plugin validate --strict ./plugin
	agy plugin install ./plugin

reinstall-plugin:
	agy plugin uninstall $(PLUGIN_NAME) || true
	$(MAKE) install-plugin
	agy plugin enable $(PLUGIN_NAME)
	"$(BIN_DIR)/antigravity-plugin-token" restart || true

setup:
	$(MAKE) build-all
	$(MAKE) install-plugin
	agy plugin enable $(PLUGIN_NAME)

uninstall-plugin:
	agy plugin disable $(PLUGIN_NAME) || true
	agy plugin uninstall $(PLUGIN_NAME) || true

dump-command-usage:
	"$(BIN_DIR)/antigravity-plugin-token" dump-command-usage

clean:
	rm -f "$(BIN_DIR)"/antigravity-plugin-token-*
	rm dist/*
	rmdir dist
