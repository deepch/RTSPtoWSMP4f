# Build, test, package and release RTSPtoWSMP4f. Run `make help` for the targets.

NAME      := rtsptowsmp4f
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS   := -s -w -X main.version=$(VERSION)
DIST      := dist
IMAGE     ?= ghcr.io/deepch/$(NAME)
TAILWIND  ?= tailwindcss

# Release targets: GOOS/GOARCH[/GOARM or GOMIPS].
PLATFORMS ?= \
	linux/amd64 linux/386 linux/arm64 linux/arm/6 linux/arm/7 \
	linux/riscv64 linux/loong64 linux/ppc64le linux/s390x \
	linux/mips/softfloat linux/mipsle/softfloat linux/mips64 linux/mips64le \
	windows/amd64 windows/386 windows/arm64 \
	darwin/amd64 darwin/arm64 \
	freebsd/amd64 freebsd/386 freebsd/arm64 freebsd/arm/7 \
	openbsd/amd64 openbsd/arm64 netbsd/amd64 netbsd/arm64
DOCKER_PLATFORMS ?= linux/amd64,linux/arm64,linux/arm/v7

.DEFAULT_GOAL := build
.PHONY: help build run test race lint check css dist docker docker-push clean

help: ## show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## build the binary for this machine
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(NAME) .

run: build ## build and run with config.json
	./$(NAME) -config config.json

test: ## run the tests
	go test ./...

race: ## run the tests with the race detector
	go test -race ./...

lint: ## gofmt and go vet
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...

check: lint race ## everything CI runs

css: ## rebuild web/static/css/app.css (needs the Tailwind CLI v4)
	$(TAILWIND) -i tools/tailwind/input.css -o web/static/css/app.css --minify

dist: ## release archives for every platform and SHA256SUMS in dist/
	@rm -rf $(DIST) && mkdir -p $(DIST)
	@set -e; for p in $(PLATFORMS); do \
		os=$${p%%/*}; rest=$${p#*/}; arch=$${rest%%/*}; opt=; \
		case $$rest in */*) opt=$${rest#*/};; esac; \
		goarm=; gomips=; suffix=; \
		case $$arch in arm) goarm=$$opt; suffix=v$$opt;; mips|mipsle) gomips=$$opt;; esac; \
		ext=; [ $$os = windows ] && ext=.exe; \
		dir=$(NAME)_$(VERSION)_$${os}_$${arch}$${suffix}; \
		echo "  $$dir"; \
		mkdir -p $(DIST)/$$dir; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch GOARM=$$goarm GOMIPS=$$gomips \
			go build -trimpath -ldflags '$(LDFLAGS)' -o $(DIST)/$$dir/$(NAME)$$ext .; \
		cp config.json README.md LICENSE $(DIST)/$$dir/; \
		if [ $$os = windows ]; then (cd $(DIST) && zip -qr $$dir.zip $$dir); \
		else tar -C $(DIST) -czf $(DIST)/$$dir.tar.gz $$dir; fi; \
		rm -rf $(DIST)/$$dir; \
	done
	@cd $(DIST) && if command -v sha256sum >/dev/null; then sha256sum *.tar.gz *.zip; else shasum -a 256 *.tar.gz *.zip; fi > SHA256SUMS
	@echo "$(DIST)/: $$(ls $(DIST) | wc -l | tr -d ' ') files"

docker: ## build the Docker image for this machine
	docker build --build-arg VERSION=$(VERSION) -t $(NAME):$(VERSION) -t $(NAME):latest .

docker-push: ## build and push a multi-arch image to IMAGE (docker buildx)
	docker buildx build --platform $(DOCKER_PLATFORMS) --build-arg VERSION=$(VERSION) \
		-t $(IMAGE):$(VERSION) -t $(IMAGE):latest --push .

clean: ## remove build output
	rm -rf $(NAME) $(NAME).exe $(DIST)
