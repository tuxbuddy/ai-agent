.PHONY: all build build-release clean test run help \
        install install-agent install-platform \
        uninstall uninstall-agent uninstall-platform \
        package-deb package-rpm

# Project info
BINARY_NAME=tuxai
MAIN_PATH=./cmd/tuxai
BUILD_DIR=./bin

# Platform info (OpenCloudOS)
# PLATFORM 为空 = 运行时按 /etc/os-release 自动识别（多发行版默认）
PLATFORM ?= 
AGENT_NAME = tuxai-agent
AGENT_DESC = TuxAI Agent
CONFIG_DIR = tuxai_agent
PROJECT_CONFIG_DIR = tuxai
SERVICE_NAME = tuxai-agent
BINARY_CMD = tuxai
ENV_PREFIX = TUXAI

# Version info - read from VERSION file, fallback to dev
VERSION ?= $(shell cat VERSION 2>/dev/null | tr -d '\n' || echo "dev")

# Go parameters
GOCMD=go
GOBUILD=$(GOCMD) build
GOCLEAN=$(GOCMD) clean
GOTEST=$(GOCMD) test
GOGET=$(GOCMD) get
GOMOD=$(GOCMD) mod

# Release build flags (strip debug info, static link)
LDFLAGS = -s -w \
    -X main.Version=$(VERSION) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.Name=$(PLATFORM) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.AgentName=$(AGENT_NAME) \
    -X 'github.com/tuxbuddy/tuxai-agent/internal/platform.AgentDescription=$(AGENT_DESC)' \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.ConfigDirName=$(CONFIG_DIR) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.ProjectConfigDirName=$(PROJECT_CONFIG_DIR) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.ServiceName=$(SERVICE_NAME) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.BinaryName=$(BINARY_CMD) \
    -X github.com/tuxbuddy/tuxai-agent/internal/platform.EnvPrefix=$(ENV_PREFIX)

# Default target
all: clean build test

## help: Display this help message
help:
	@echo "TuxAI Agent - Makefile Commands"
	@echo "========================================"
	@echo ""
	@echo "Usage: make [target]"
	@echo ""
	@echo "Available targets:"
	@awk 'BEGIN {FS = ":.*##"; printf "\n"} /^[a-zA-Z_-]+:.*?##/ { printf "  %-15s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)
	@echo ""

## build: Build the terminal binary
build:
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	$(GOBUILD) -o $(BUILD_DIR)/$(BINARY_NAME) $(MAIN_PATH)
	@echo "Build successful: $(BUILD_DIR)/$(BINARY_NAME)"

## build-release: Build optimized release binary for production
build-release:
	@echo "Building release version $(VERSION) for $(PLATFORM)..."
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 $(GOBUILD) -ldflags "$(LDFLAGS)" -trimpath -o $(BUILD_DIR)/$(BINARY_CMD) $(MAIN_PATH)
	@echo "Release build successful: $(BUILD_DIR)/$(BINARY_CMD)"
	@echo "   Platform: $(PLATFORM)"
	@echo "   Agent:    $(AGENT_NAME)"
	@echo "   Binary:   $(BINARY_CMD)"
	@echo "   Version:  $(VERSION)"
	@ls -lh $(BUILD_DIR)/$(BINARY_CMD)

## build-linux: Build for the current platform (alias of build-release)
build-linux: build-release

## clean: Clean build artifacts
clean:
	@echo "🧹 Cleaning..."
	$(GOCLEAN)
	rm -rf $(BUILD_DIR)
	@echo "✅ Clean complete"

## test: Run all tests
test:
	@echo "🧪 Running tests..."
	$(GOTEST) -v ./...
	@echo "✅ Tests complete"

## test-agent: Run agent tests only
test-agent:
	@echo "🧪 Running agent tests..."
	$(GOTEST) -v ./internal/agent/...
	@echo "✅ Agent tests complete"

## test-glm: Run GLM integration tests
test-glm:
	@echo "🧪 Running GLM integration tests..."
	@if [ -z "$$GLM_API_KEY" ]; then \
		echo "⚠️  GLM_API_KEY environment variable is not set"; \
		echo "Please export your GLM API key: export GLM_API_KEY=\"your-api-key-here\""; \
		exit 1; \
	fi
	$(GOTEST) -v -timeout 10m ./internal/agent -run TestSmartOpsGLMIntegration
	@echo "✅ GLM integration tests complete"

## test-glm-short: Run quick GLM integration tests (terminal problem solving only)
test-glm-short:
	@echo "🧪 Running quick GLM integration tests..."
	@if [ -z "$$GLM_API_KEY" ]; then \
		echo "⚠️  GLM_API_KEY environment variable is not set"; \
		exit 1; \
	fi
	$(GOTEST) -v -timeout 5m ./internal/agent -run TestSmartOpsGLMIntegration_TerminalProblemSolving
	@echo "✅ Quick GLM tests complete"


## test-ui: Run UI tests only
test-ui:
	@echo "🧪 Running UI tests..."
	$(GOTEST) -v ./internal/ui/...
	@echo "✅ UI tests complete"

## run: Build and run the terminal (without agent)
run: build
	@echo "🚀 Starting terminal..."
	$(BUILD_DIR)/$(BINARY_NAME)

## run-agent: Build and run the terminal with agent enabled
run-agent: build
	@echo "🚀 Starting terminal with agent..."
	@if [ ! -f $(HOME)/.$(CONFIG_DIR)/config.json ]; then \
		echo "⚠️  Config file not found. Creating from template..."; \
		mkdir -p $(HOME)/.$(CONFIG_DIR); \
		cp configs/$(CONFIG_DIR)/config.json $(HOME)/.$(CONFIG_DIR)/config.json; \
		cp configs/$(CONFIG_DIR)/subagents.json $(HOME)/.$(CONFIG_DIR)/subagents.json; \
		echo "✅ Please edit $(HOME)/.$(CONFIG_DIR)/config.json with your API keys"; \
	fi
	$(BUILD_DIR)/$(BINARY_NAME) -log /tmp/$(SERVICE_NAME).log

## deps: Download dependencies
deps:
	@echo "📦 Downloading dependencies..."
	$(GOMOD) download
	$(GOMOD) tidy
	@echo "✅ Dependencies updated"

## fmt: Format Go code
fmt:
	@echo "🎨 Formatting code..."
	$(GOCMD) fmt ./...
	@echo "✅ Format complete"

## lint: Run linter (requires golangci-lint)
lint:
	@echo "🔍 Running linter..."
	@if command -v golangci-lint > /dev/null; then \
		golangci-lint run ./...; \
	else \
		echo "⚠️  golangci-lint not installed. Run: go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest"; \
	fi

## coverage: Run tests with coverage
coverage:
	@echo "📊 Running tests with coverage..."
	$(GOTEST) -coverprofile=coverage.out ./...
	$(GOCMD) tool cover -html=coverage.out -o coverage.html
	@echo "✅ Coverage report generated: coverage.html"

## bench: Run benchmarks
bench:
	@echo "⚡ Running benchmarks..."
	$(GOTEST) -bench=. -benchmem ./...

## install: Install the binary to $GOPATH/bin (developer convenience)
install: build
	@echo "📦 Installing $(BINARY_NAME)..."
	cp $(BUILD_DIR)/$(BINARY_NAME) $(GOPATH)/bin/
	@echo "✅ Installed to $(GOPATH)/bin/$(BINARY_NAME)"

# ---------------------------------------------------------------------------
# Simulated package install (mirrors what the deb/rpm do on a real system).
#
# Lays the freshly-built binary, config templates and shipped skills into
# $(DESTDIR)$(PREFIX) using the same paths as the packages, then runs a tiny
# post-install snippet to seed the per-user config under $$HOME/.<config_dir>/.
#
# Variables:
#   PREFIX   install prefix on the target system (default: /usr)
#   DESTDIR  optional staging root (e.g. /tmp/stage); useful for dry runs
#   SUDO     command used to elevate when writing under /usr
#            (defaults to `sudo` when DESTDIR is empty and we are not root,
#            otherwise empty)
#
# Examples:
#   make install-agent                     # installs to /usr (uses sudo)
#   make install-agent DESTDIR=/tmp/stage  # dry-run into /tmp/stage/usr/...
#   make install-agent PREFIX=/usr/local
# ---------------------------------------------------------------------------

PREFIX  ?= /usr
DESTDIR ?=

# Pick sudo only when needed: writing to a real prefix as a non-root user.
ifeq ($(DESTDIR),)
ifneq ($(shell id -u),0)
SUDO ?= sudo
else
SUDO ?=
endif
else
SUDO ?=
endif

## package-deb: Build .deb via nfpm (requires nfpm: go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest)
package-deb: build-release
	@command -v nfpm >/dev/null 2>&1 || { echo "nfpm 未安装：go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest"; exit 1; }
	@mkdir -p dist
	ARCH=$$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/') nfpm package -p deb -f nfpm.yaml -t dist/tuxai-agent_$(VERSION)_$$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').deb

## package-rpm: Build .rpm via nfpm
package-rpm: build-release
	@command -v nfpm >/dev/null 2>&1 || { echo "nfpm 未安装：go install github.com/goreleaser/nfpm/v2/cmd/nfpm@latest"; exit 1; }
	@mkdir -p dist
	ARCH=$$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/') nfpm package -p rpm -f nfpm.yaml -t dist/tuxai-agent-$(VERSION).$$(uname -m | sed 's/x86_64/x86_64/;s/aarch64/aarch64/').rpm

## install-agent: Simulate package install of tuxai-agent on this host
install-agent: install-platform

## install-platform: Internal target that performs the actual install
install-platform: build-release
	@echo "📦 Installing $(AGENT_NAME) to $(DESTDIR)$(PREFIX) ..."
	@if [ ! -x "$(BUILD_DIR)/$(BINARY_CMD)" ]; then \
		echo "❌ Release binary $(BUILD_DIR)/$(BINARY_CMD) not found"; \
		exit 1; \
	fi
	@if [ ! -d "configs/$(CONFIG_DIR)" ]; then \
		echo "❌ Config directory configs/$(CONFIG_DIR) not found"; \
		exit 1; \
	fi
	# Layout (mirrors the RPM):
	#   $(PREFIX)/bin/$(BINARY_CMD)
	#   $(PREFIX)/share/$(CONFIG_DIR)/config.json.template
	#   $(PREFIX)/share/$(CONFIG_DIR)/subagents.json.template
	#   $(PREFIX)/share/$(CONFIG_DIR)/skills/...
	$(SUDO) install -d -m 755 "$(DESTDIR)$(PREFIX)/bin"
	$(SUDO) install -d -m 755 "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)"
	$(SUDO) install -d -m 755 "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills"
	$(SUDO) install -m 755 "$(BUILD_DIR)/$(BINARY_CMD)" \
		"$(DESTDIR)$(PREFIX)/bin/$(BINARY_CMD)"
	$(SUDO) install -m 644 "configs/$(CONFIG_DIR)/config.json" \
		"$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/config.json.template"
	$(SUDO) install -m 644 "configs/$(CONFIG_DIR)/subagents.json" \
		"$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/subagents.json.template"
	@if [ -d "configs/$(CONFIG_DIR)/skills" ]; then \
		echo "  • copying shipped skills..."; \
		$(SUDO) cp -rT "configs/$(CONFIG_DIR)/skills" \
			"$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills"; \
		$(SUDO) find "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills" -type d \
			-exec chmod 755 {} +; \
		$(SUDO) find "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills" -type f \
			-exec chmod 644 {} +; \
		$(SUDO) find "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills" -type f \
			\( -name '*.sh' -o -name '*.py' \) -exec chmod 755 {} +; \
		echo "    skills installed under $(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)/skills/"; \
	else \
		echo "  • no shipped skills directory at configs/$(CONFIG_DIR)/skills, skipping"; \
	fi
	# Run the equivalent of the RPM %post script -- only when we are really
	# installing on this host (DESTDIR is empty); otherwise it would seed
	# the home directory from a staging build, which is not what the user wants.
	@if [ -z "$(DESTDIR)" ]; then \
		USER_CONFIG_DIR="$$HOME/.$(CONFIG_DIR)"; \
		mkdir -p "$$USER_CONFIG_DIR" "$$USER_CONFIG_DIR/skills"; \
		if [ ! -f "$$USER_CONFIG_DIR/config.json" ]; then \
			cp "$(PREFIX)/share/$(CONFIG_DIR)/config.json.template" \
				"$$USER_CONFIG_DIR/config.json"; \
			chmod 644 "$$USER_CONFIG_DIR/config.json"; \
		fi; \
		if [ ! -f "$$USER_CONFIG_DIR/subagents.json" ]; then \
			cp "$(PREFIX)/share/$(CONFIG_DIR)/subagents.json.template" \
				"$$USER_CONFIG_DIR/subagents.json"; \
			chmod 644 "$$USER_CONFIG_DIR/subagents.json"; \
		fi; \
		echo ""; \
		echo "✅ $(AGENT_NAME) installed."; \
		echo "   Binary : $(PREFIX)/bin/$(BINARY_CMD)"; \
		echo "   Shared : $(PREFIX)/share/$(CONFIG_DIR)/"; \
		echo "   User   : $$USER_CONFIG_DIR/"; \
		echo ""; \
		echo "Next: edit $$USER_CONFIG_DIR/config.json with your API key, then run \`$(BINARY_CMD)\`."; \
	else \
		echo ""; \
		echo "✅ Staged $(AGENT_NAME) into $(DESTDIR)$(PREFIX) (post-install skipped for staging build)."; \
	fi

## uninstall-agent: Remove tuxai-agent files installed by `make install-agent`
uninstall-agent: uninstall-platform

## uninstall-platform: Internal target — removes binary + shared dir (keeps user config)
uninstall-platform:
	@echo "🗑️  Removing $(AGENT_NAME) from $(DESTDIR)$(PREFIX) ..."
	$(SUDO) rm -f "$(DESTDIR)$(PREFIX)/bin/$(BINARY_CMD)"
	$(SUDO) rm -rf "$(DESTDIR)$(PREFIX)/share/$(CONFIG_DIR)"
	@echo "✅ Removed. (Per-user config under ~/.$(CONFIG_DIR)/ was kept on purpose.)"

## dev: Run in development mode with hot reload (requires air)
dev:
	@echo "🔄 Starting development server..."
	@if command -v air > /dev/null; then \
		air; \
	else \
		echo "⚠️  air not installed. Run: go install github.com/cosmtrek/air@latest"; \
		echo "Running without hot reload..."; \
		make run-agent; \
	fi

## logs: Tail the debug logs
logs:
	@echo "📋 Tailing debug logs..."
	@if [ -f /tmp/$(SERVICE_NAME).log ]; then \
		tail -f /tmp/$(SERVICE_NAME).log; \
	else \
		echo "⚠️  No debug log found at /tmp/$(SERVICE_NAME).log"; \
		echo "Run 'make run-agent' first"; \
	fi
