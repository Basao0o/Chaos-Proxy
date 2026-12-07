GO ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
NPM ?= $(shell command -v npm 2>/dev/null || echo /usr/local/bin/npm)
BINARY := bin/chaos-proxy
APP_BUNDLE := dist/Chaos Proxy.app
VERSION ?= 0.1.0

.PHONY: all ui-install ui-build ui-dev build app open-app desktop run validate test race clean

all: test build

ui-install:
	@if [ ! -d web/node_modules ]; then cd web && PATH="/usr/local/bin:/opt/homebrew/bin:$$PATH" $(NPM) install; fi

ui-build: ui-install
	cd web && PATH="/usr/local/bin:/opt/homebrew/bin:$$PATH" $(NPM) run build

ui-dev: ui-install
	cd web && PATH="/usr/local/bin:/opt/homebrew/bin:$$PATH" $(NPM) run dev

build: ui-build
	@mkdir -p bin
	CGO_ENABLED=1 $(GO) build -ldflags "-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/chaos-proxy

desktop: build
	./$(BINARY) desktop -c configs/chaos.example.yaml

app: build
	chmod +x scripts/package_macos_app.sh
	VERSION=$(VERSION) ./scripts/package_macos_app.sh

open-app: app
	open "$(APP_BUNDLE)"

run: build
	./$(BINARY) run -c configs/chaos.example.yaml

validate: build
	./$(BINARY) validate -c configs/chaos.example.yaml

test:
	$(GO) test -v ./...

race:
	$(GO) test -race -count=1 ./...

clean:
	rm -rf bin/ dist/ coverage.out

.PHONY: dmg
dmg: app
	rm -rf dist/dmg && mkdir -p dist/dmg
	cp -R "dist/Chaos Proxy.app" dist/dmg/
	ln -s /Applications dist/dmg/Applications
	hdiutil create -volname "Chaos Proxy" -srcfolder dist/dmg -ov -format UDZO dist/ChaosProxy-$(VERSION).dmg
