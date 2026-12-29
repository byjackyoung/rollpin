.PHONY: ui build build-docker-bin test vet clean docker

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)

ui:
	cd web && npm ci && npm run build

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildVersion=$(VERSION) -X main.buildCommit=$(COMMIT)" -o bin/rollpin ./cmd/rollpin

test:
	go test -race -v ./...

vet:
	go vet ./...

clean:
	rm -rf bin web/dist/*

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) -t rollpin:$(VERSION) .

build-docker-bin:
	DOCKER_BUILDKIT=1 docker build --build-arg VERSION=$(VERSION) --build-arg COMMIT=$(COMMIT) --target binary --output type=local,dest=bin .
