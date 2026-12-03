VERSION ?= dev-$(shell date +%s)
BUILD_VERSION := $(VERSION)
INSTALL_DIR ?= $(HOME)/.local/bin
export CGO_ENABLED := 0

.PHONY: build test test-quick lint install \
	sync-agent-assets sync-agent-assets-check sync-locales \
	frontend frontend-deps desktop doctor docker-image \
	build-with-docker

build:
	mkdir -p bin
	go build -buildvcs=false -trimpath -ldflags "-X main.version=$(BUILD_VERSION)" -o bin/noppler ./cmd/noppler

# The dsp package's scene attacks take about 11 minutes, past go test's
# default 10-minute timeout.
test:
	go test -timeout 30m ./...

# Skips the scene-level attacks (about 2 minutes); run make test before a
# checkpoint.
test-quick:
	go test -short ./...

# PATH, then GOPATH/bin, then the Dockerfile's pinned version through go run.
GOLANGCI_LINT ?= $(or $(shell command -v golangci-lint),$(wildcard $(shell go env GOPATH)/bin/golangci-lint),\
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(shell sed -n 's/.*golangci-lint:\(v[0-9.]*\).*/\1/p' Dockerfile))

lint:
	$(GOLANGCI_LINT) run ./cmd/... ./internal/...

install: build
	mkdir -p "$(INSTALL_DIR)"
	install -m 0755 bin/noppler "$(INSTALL_DIR)/noppler"
	@echo "installed $(INSTALL_DIR)/noppler"

sync-agent-assets:
	bash scripts/util/sync-agent-assets.sh

sync-agent-assets-check:
	bash scripts/util/sync-agent-assets.sh --check

sync-locales:
	bash scripts/util/sync-locales.sh

frontend-deps:
	npm install --prefix web --legacy-peer-deps

frontend: sync-locales frontend-deps
	npm run build --prefix web

desktop: frontend
	VERSION="$(BUILD_VERSION)" bash scripts/build/build-desktop.sh

docker-image:
	VERSION="$(BUILD_VERSION)" bash scripts/build/docker-image.sh

# Docker toolchain build; pass flags after -- e.g. make build-with-docker -- --install
build-with-docker:
	VERSION="$(BUILD_VERSION)" bash scripts/build/build-with-docker.sh $(ARGS)

doctor: build
	./bin/noppler doctor
