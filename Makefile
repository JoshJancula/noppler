VERSION ?= dev-$(shell date +%s)
BUILD_VERSION := $(VERSION)
INSTALL_DIR ?= $(HOME)/.local/bin
export CGO_ENABLED := 0

.PHONY: build test lint install \
	sync-agent-assets sync-agent-assets-check sync-locales \
	frontend frontend-deps desktop doctor docker-image \
	build-with-docker

build:
	mkdir -p bin
	go build -buildvcs=false -trimpath -ldflags "-X main.version=$(BUILD_VERSION)" -o bin/noppler ./cmd/noppler

test:
	go test ./...

lint:
	golangci-lint run ./cmd/... ./internal/...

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
