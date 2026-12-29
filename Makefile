.PHONY: fmt test vet check roadmap verify-changes lint metrics build clean desktop-check desktop-e2e desktop-stories desktop-package release-archives vuln

fmt:
	gofmt -w ./cmd ./internal ./scripts/verifychanges ./scripts/roadmapcheck ./scripts/versionstamp ./scripts/release

test:
	go test ./...

vet:
	go vet ./...

check:
	./scripts/check.sh

# Validates docs/roadmap/features.yaml and phases.yaml and regenerates
# docs/roadmap/STATUS.md (ADR-0038). `make check` verifies it is up to date.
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

# An unsigned macOS arm64 .dmg of the desktop app (REL1 first step, #384,
# ADR-0030), written to desktop/release/. It needs an Apple silicon Mac: the
# image is made by hdiutil. The sidecar is built for the same target and
# stamped with the app's version (desktop/package.json), the only version the
# packaged app accepts (REL1 requirement 7), and with the commit and its date.
# No publish, no Developer ID.
DESKTOP_VERSION = $(shell node -p "require('./desktop/package.json').version")

desktop-package:
	@if [ "$$(uname -s)/$$(uname -m)" != "Darwin/arm64" ]; then \
		echo "desktop-package builds a macOS arm64 .dmg and needs an Apple silicon Mac (this is $$(uname -s)/$$(uname -m))" >&2; exit 2; fi
	ldflags="$$(go run ./scripts/versionstamp "$(DESKTOP_VERSION)")" && \
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$$ldflags" \
		-o desktop/release-sidecar/tarmind ./cmd/tarmind
	cd desktop && npm ci --ignore-scripts && npm run build && \
		npx --no-install electron-builder --mac dmg --arm64 --publish never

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
