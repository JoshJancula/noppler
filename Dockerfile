# Contributor toolchain and runtime image (noppler + ffmpeg).
FROM node:24.22.1-bookworm-slim AS node
FROM golangci/golangci-lint:v2.13.2 AS golangci-lint

FROM golang:1.26.8-bookworm AS dev
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
	&& ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
COPY --from=golangci-lint /usr/bin/golangci-lint /usr/local/bin/golangci-lint
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# Compose bind-mounts the repo at /src. Do not COPY . . here — baking the tree
# into a frequently rebuilt tag leaves multi-GB dangling <none> images.
CMD ["make", "test"]

FROM golang:1.26.8-bookworm AS build
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/noppler ./cmd/noppler

# Runtime ships the CLI and ffmpeg together (primary distribution unit).
FROM debian:bookworm-slim AS runtime
RUN apt-get update \
	&& apt-get install -y --no-install-recommends ca-certificates ffmpeg \
	&& rm -rf /var/lib/apt/lists/*
COPY --from=build /out/noppler /usr/local/bin/noppler
ENV NOPPLER_IN_CONTAINER=1
ENTRYPOINT ["noppler"]
CMD ["--help"]
