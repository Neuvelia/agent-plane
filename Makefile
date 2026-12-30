.PHONY: fmt test vet check roadmap verify-changes lint metrics build clean desktop-check desktop-e2e desktop-stories desktop-package desktop-package-linux release-archives vuln

fmt:
	gofmt -w ./cmd ./internal ./scripts/verifychanges ./scripts/roadmapcheck ./scripts/versionstamp ./scripts/release

test:
	go test ./...

vet:
	go vet ./...

check:
	./scripts/check.sh

# Validates docs/roadmap/features.yaml and phases.yaml and regenerates
# docs/roadmap/STATUS.md (ADR-0038) and the public feed docs/roadmap.json
# (REL2, ADR-0031). `make check` verifies both are up to date.
roadmap:
	go run ./scripts/roadmapcheck -write

# Inventories staged, unstaged and untracked paths; does not run checks.
verify-changes:
	go run ./scripts/verifychanges

# Needs golangci-lint v2 built with Go 1.26 or newer, such as 2.16.0 (an older
# build refuses this module's Go line; development-only, not in go.mod).
# `make check` does not require it. Findings on code that a change touches fail; legacy findings are
# tolerated until stage 6 of the clean-architecture refactor plan.
lint:
	golangci-lint run ./cmd/... ./internal/...

metrics:
	./scripts/metrics.sh

build:
	mkdir -p bin
	go build -o bin/tarmind$(shell go env GOEXE) ./cmd/tarmind

clean:
	rm -rf bin tmp

# The desktop shell is optional and needs Node.js; `make check` stays Go-only.
desktop-check: build
	cd desktop && npm ci && npm run check

# A virtual display is needed (and available) only on Linux; macOS and Windows
# open a real window. Override with `make desktop-e2e XVFB=` to force none.
XVFB ?= $(if $(shell command -v xvfb-run 2>/dev/null),xvfb-run -a,)
# Directory (relative to desktop/) for e2e screenshots; empty saves none.
E2E_SHOTS ?=

# Drives the real Electron app against bin/tarmind under a virtual display.
desktop-e2e: build
	cd desktop && npm ci && npm run build && $(XVFB) node e2e/demo.cjs $(E2E_SHOTS)

# Opens every Storybook story in a real browser: a11y, no network.
desktop-stories:
	cd desktop && npm ci && (npx playwright install chromium || echo 'browser download failed; set AP_CHROMIUM=/path/to/chrome to use an installed one') && npm run build-storybook && npm run stories:test

# The version of the desktop app and of its engine, the only one a packaged app
# accepts (REL1 requirements 2 and 7): the release tag's when TAG is set, checked
# like a release, else the version field of desktop/package.json (0.0.0). TAG
# reaches the shell only through the environment.
DESKTOP_VERSION = if [ -n "$$TAG" ]; then go run ./scripts/release check-tag "$$TAG" >/dev/null && printf '%s' "$${TAG\#v}"; else node -p "require('./desktop/package.json').version"; fi

# An unsigned .dmg in desktop/release/ (REL1-AC17, ADR-0030). Building the
# image needs macOS for hdiutil. Default to the host architecture, or set
# ARCH=amd64 or arm64 for both Electron and the bundled engine.
desktop-package: export TARMIND_ARCH = $(ARCH)
desktop-package:
	@if [ "$$(uname -s)" != Darwin ]; then echo "desktop-package needs macOS for hdiutil" >&2; exit 2; fi
	arch="$${TARMIND_ARCH:-$$(go env GOHOSTARCH)}" && \
	case "$$arch" in \
		amd64) electron=x64 ;; \
		arm64) electron=arm64 ;; \
		*) echo "desktop-package: ARCH is amd64 or arm64" >&2; exit 2 ;; \
	esac && \
	umask 022 && version="$$($(DESKTOP_VERSION))" && \
	ldflags="$$(go run ./scripts/versionstamp "$$version")" && \
	GOOS=darwin GOARCH="$$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$$ldflags" \
		-o desktop/release-sidecar/tarmind ./cmd/tarmind && \
	cd desktop && npm ci --ignore-scripts && npm run build && \
		npx --no-install electron-builder --mac dmg --"$$electron" --publish never -c.extraMetadata.version="$$version"

# Unsigned Linux packages of the desktop app (REL1-AC17, ADR-0098): an AppImage
# and a .deb in desktop/release/ for ARCH=amd64 (default) or arm64. It runs on
# Linux and cross-builds; nothing is published. The first run downloads Electron
# and electron-builder's packaging tools (docs/release.md). Two invocations,
# because only the AppImage gets the launcher of desktop/linux/.
desktop-package-linux: ARCH ?= amd64

desktop-package-linux:
	@if [ "$$(uname -s)" != "Linux" ]; then echo "desktop-package-linux runs on Linux (this is $$(uname -s))" >&2; exit 2; fi
	@case "$(ARCH)" in amd64|arm64) ;; *) echo "desktop-package-linux: ARCH is amd64 or arm64" >&2; exit 2;; esac
	umask 022 && version="$$($(DESKTOP_VERSION))" && \
	ldflags="$$(go run ./scripts/versionstamp "$$version")" && \
	GOOS=linux GOARCH=$(ARCH) CGO_ENABLED=0 go build -trimpath -ldflags "$$ldflags" \
		-o desktop/release-sidecar/tarmind ./cmd/tarmind && \
	cd desktop && npm ci --ignore-scripts && npm run build && \
	node linux/appimageTools.cjs release-appimage-tools && \
	for target in AppImage deb; do \
		APPIMAGE_TOOLS_PATH="$$PWD/release-appimage-tools" TARMIND_ARCH=$(ARCH) npx --no-install electron-builder --linux $$target --$(if $(filter arm64,$(ARCH)),arm64,x64) \
			--publish never -c.extraMetadata.version="$$version" || exit 1; \
	done

# The CLI archives and SHA256SUMS of a release, in dist/ (REL1, docs/release.md).
# The Go version is the one in go.mod, because another one gives other bytes. It
# creates no tag and publishes nothing.
release-archives:
	GOTOOLCHAIN="go$$(sed -n 's/^go //p' go.mod)" go run ./scripts/release build "$$TAG" dist

# Known vulnerabilities (REL1-AC22). It needs the network, so `make check` does
# not run it: govulncheck asks vuln.go.dev about the modules and the Go release
# of go.mod, and npm sends the locked package list to the npm registry.
# govulncheck is pinned here and is not in go.mod; it is installed in bin/ and
# run once for each operating system that a release is built for.
GOVULNCHECK_VERSION = v1.11.0

vuln:
	export GOTOOLCHAIN="go$$(sed -n 's/^go //p' go.mod)" && \
	GOBIN="$(CURDIR)/bin" go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) && \
	for os in linux darwin; do echo "govulncheck: $$os" && GOOS=$$os CGO_ENABLED=0 bin/govulncheck ./... || exit 1; done
	cd desktop && npm audit --audit-level=high
