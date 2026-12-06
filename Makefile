# Build, test, package and release RTSPtoImage. Run `make help` for the targets.
#
# RTSPtoImage decodes video with FFmpeg's libavcodec (cgo). `make build`
# links the FFmpeg installed on this machine; `make static` and `make dist`
# link a minimal FFmpeg built by tools/ffmpeg/build.sh into a binary that
# needs nothing else.

NAME        := rtsptoimage
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
DIST        := dist
IMAGE       ?= ghcr.io/deepch/$(NAME)
TAILWIND    ?= tailwindcss

# The platform of `make static` and `make dist`; cross targets:
# TARGET_OS=windows TARGET_ARCH=amd64|386 (mingw-w64), TARGET_OS=darwin
# TARGET_ARCH=amd64|arm64 (clang). Linux binaries are fully static when
# built on musl (Alpine), see the Dockerfile and the Release workflow.
TARGET_OS   ?= $(shell go env GOOS)
TARGET_ARCH ?= $(shell go env GOARCH)
GOARM       ?= 7
TARGET      := $(TARGET_OS)_$(TARGET_ARCH)
FFMPEG      ?= $(CURDIR)/.ffmpeg/$(TARGET)
OUT         ?= $(NAME)$(if $(filter windows,$(TARGET_OS)),.exe)

CC_windows_amd64 := x86_64-w64-mingw32-gcc
CC_windows_386   := i686-w64-mingw32-gcc
CC_darwin_amd64  := clang -arch x86_64
CC_darwin_arm64  := clang -arch arm64
TARGET_CC        := $(or $(CC_$(TARGET)),$(CC))
FFMPEG_TARGET    := $(if $(CC_$(TARGET)),$(TARGET))
STATIC_linux     := -linkmode external -extldflags "-static"
STATIC_windows   := -extldflags "-static"
SUFFIX           := $(if $(filter arm,$(TARGET_ARCH)),v$(GOARM))

STATIC_ENV = PKG_CONFIG=$(CURDIR)/tools/ffmpeg/pkg-config-static \
	PKG_CONFIG_PATH=$(FFMPEG)/lib/pkgconfig CGO_ENABLED=1

.DEFAULT_GOAL := build
.PHONY: help build run test race lint check css ffmpeg static test-static dist docker docker-push clean

help: ## show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## build the binary against this machine's FFmpeg (pkg-config)
	CGO_ENABLED=1 go build -trimpath -ldflags '$(LDFLAGS)' -o $(NAME) .

run: build ## build and run with config.json
	./$(NAME) -config config.json

test: ## run the tests against this machine's FFmpeg
	go test ./...

race: ## run the tests with the race detector
	go test -race ./...

lint: ## gofmt and go vet
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...

check: lint race ## everything CI runs

css: ## rebuild web/static/css/app.css (needs the Tailwind CLI v4)
	$(TAILWIND) -i tools/tailwind/input.css -o web/static/css/app.css --minify

ffmpeg: ## build the minimal static FFmpeg for TARGET_OS/TARGET_ARCH into .ffmpeg/
	tools/ffmpeg/build.sh $(FFMPEG) $(FFMPEG_TARGET)

static: ffmpeg ## self-contained binary with the minimal FFmpeg linked in
	$(STATIC_ENV) CC='$(TARGET_CC)' GOOS=$(TARGET_OS) GOARCH=$(TARGET_ARCH) GOARM=$(GOARM) \
		go build -trimpath -tags netgo,osusergo -ldflags '$(LDFLAGS) $(STATIC_$(TARGET_OS))' -o $(OUT) .

test-static: ffmpeg ## run the tests against the minimal FFmpeg
	$(STATIC_ENV) go test ./...

dist: ## release archive for TARGET_OS/TARGET_ARCH in dist/
	@mkdir -p $(DIST)
	$(eval DIR := $(NAME)_$(VERSION)_$(TARGET)$(SUFFIX))
	rm -rf $(DIST)/$(DIR) && mkdir -p $(DIST)/$(DIR)
	$(MAKE) static OUT=$(DIST)/$(DIR)/$(OUT)
	cp config.json README.md LICENSE $(FFMPEG)/share/licenses/FFmpeg-COPYING.LGPLv2.1 $(DIST)/$(DIR)/
	@if [ $(TARGET_OS) = windows ]; then cd $(DIST) && zip -qr $(DIR).zip $(DIR); \
	else tar -C $(DIST) -czf $(DIST)/$(DIR).tar.gz $(DIR); fi
	rm -rf $(DIST)/$(DIR)

docker: ## build the Docker image for this machine
	docker build --build-arg VERSION=$(VERSION) -t $(NAME):$(VERSION) -t $(NAME):latest .

docker-push: ## build and push a multi-arch image to IMAGE (docker buildx, emulated)
	docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=$(VERSION) \
		-t $(IMAGE):$(VERSION) -t $(IMAGE):latest --push .

clean: ## remove build output (keeps .ffmpeg)
	rm -rf $(NAME) $(NAME).exe $(DIST)
