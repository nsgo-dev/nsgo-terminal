.PHONY: build-cli install-cli build-macos build-windows build-linux build-android build-ios build-web doctor test test-headless test-macos test-all vet-all website clean

INSTALL_DIR ?= $(HOME)/.local/bin

build-cli:
	CGO_ENABLED=0 go build -trimpath -o bin/weft ./cmd/weft

install-cli: build-cli
	mkdir -p "$(INSTALL_DIR)"
	install -m 0755 bin/weft "$(INSTALL_DIR)/weft"
	@echo "Installed weft to $(INSTALL_DIR)/weft"

build-macos:
	cd apps/terminal && go tool nsgo build -target macos_arm64 -installers=false

build-windows:
	cd apps/terminal && go tool nsgo build -target windows_x64 -installers=false

build-linux:
	cd apps/terminal && go tool nsgo build -target linux_x64 -installers=false

build-ios:
	cd apps/terminal && go tool nsgo build -target ios

build-web:
	cd apps/terminal && go tool nsgo build -target web

build-android:
	cd apps/terminal && go tool nsgo build -target android_arm64

doctor: build-cli
	./bin/weft config doctor

test:
	go test -race ./pkg/... ./internal/... ./cmd/...

test-headless:
	go tool nsgo test ./apps/terminal/... ./examples/...

test-macos:
	go tool nsgo test -target macos -activate -run TestVisualAcceptanceDesktop ./apps/terminal/...

test-all: vet-all test test-headless

vet-all:
	go vet ./pkg/... ./internal/... ./cmd/... ./apps/terminal/... ./examples/...
	GOOS=linux CGO_ENABLED=0 go vet ./pkg/... ./internal/... ./cmd/... ./apps/terminal/... ./examples/...
	GOOS=windows CGO_ENABLED=0 go vet ./pkg/... ./internal/... ./cmd/... ./apps/terminal/... ./examples/...
	GOOS=js GOARCH=wasm go vet ./pkg/protocol/... ./pkg/layout/... ./pkg/osc/... ./pkg/config/... ./pkg/client/... ./pkg/workspace/... ./pkg/app/... ./internal/... ./apps/terminal/... ./examples/...

website:
	cd apps/website && bun install && bun run check && bun run build

clean:
	rm -rf bin dist dist-desktop apps/terminal/dist apps/website/dist
