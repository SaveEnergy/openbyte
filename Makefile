.PHONY: build setup dev check test test-js test-ui test-race test-coverage clean run help perf-bench perf-compare ci-lint lint-openapi

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

# Build targets
build:
	@echo "Building openbyte..."
	@GOOS= GOARCH= go run ./scripts/build-web
	@go build -overlay=bin/web/overlay.json -ldflags "$(LDFLAGS)" -o bin/openbyte ./cmd/openbyte
	@echo "✓ Binary built: ./bin/openbyte"

setup:
	@go mod download
	@bun install --frozen-lockfile
	@bunx playwright install chromium --only-shell

dev:
	@node scripts/dev.mjs

# Fast feedback without starting a browser. Use make -j3 check to overlap jobs.
check: ci-lint test-js lint-openapi
	@go test ./...

test:
	@echo "Running tests..."
	@go test ./... -v

test-js:
	@bun test ./test/unit/web

test-ui:
	@echo "Running Playwright UI tests..."
	@env -u NO_COLOR bun run test:ui

ci-lint:
	@echo "Running CI lint..."
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	@go vet ./...

# Requires Bun + `bun install` (same as CI `bun run lint:openapi`)
lint-openapi:
	@bun run lint:openapi

test-race:
	@echo "Running tests with race detector..."
	@go test ./... -race

test-coverage:
	@echo "Generating test coverage..."
	@go test ./... -coverprofile=coverage.out
	@go tool cover -html=coverage.out -o coverage.html
	@echo "✓ Coverage report: coverage.html"

perf-bench:
	@BENCH_COUNT=$${BENCH_COUNT:-1} BENCH_TIME=$${BENCH_TIME:-1s} "$(CURDIR)/scripts/perf/run_benchmarks.sh"

perf-compare:
	@$(MAKE) --no-print-directory build >&2
	@scripts/perf/run_tls_comparison.sh

# Development
run:
	@echo "Starting server..."
	@echo "Port: $${PORT:-8080} (set PORT env var to change)"
	@go run -ldflags "$(LDFLAGS)" ./cmd/openbyte

# Cleanup
clean:
	@echo "Cleaning build artifacts..."
	@rm -f coverage.out coverage.html
	@rm -rf bin/
	@echo "✓ Cleaned"

# Help
help:
	@echo "openByte Makefile"
	@echo ""
	@echo "Targets:"
	@echo "  setup         - Fetch Go modules, locked JS dependencies and headless Chromium"
	@echo "  dev           - Watch Go sources and serve web/ directly on 127.0.0.1:8081"
	@echo "  check         - Run Go and JS unit tests, Go lint and OpenAPI lint"
	@echo "  build         - Build openbyte binary"
	@echo "  test          - Run Go test suite"
	@echo "  test-js       - Test the browser measurement logic without a server"
	@echo "  test-ui       - Run Playwright UI tests"
	@echo "  ci-lint       - Run CI lint checks"
	@echo "  lint-openapi  - Lint api/openapi.yaml (Bun + devDependencies)"
	@echo "  test-race     - Run Go suite with race detector"
	@echo "  test-coverage - Generate Go test coverage report"
	@echo "  perf-bench    - Run perf benchmarks (stdout; quick count)"
	@echo "  perf-compare  - Compare HTTP/1.1 and HTTP/2 over local TLS in Chromium"
	@echo "  run           - Run server (development, port 8080)"
	@echo "  clean         - Remove build artifacts"
	@echo "  help          - Show this help"
