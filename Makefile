export HOST_UID := $(shell id -u)
export HOST_GID := $(shell id -g)
export TEST_DATABASE_URL := postgres://sitka:sitka@127.0.0.1:55432/sitka
DEV := docker compose -f compose.dev.yaml

.PHONY: dev test test-api test-core cli

dev:
	mkdir -p .cache
	$(DEV) up -d --wait

# make -j2 test запускає обидві частини паралельно
test: test-api test-core

test-api: dev
	pnpm test

test-core: dev
	$(DEV) exec -T go sh -c 'test -z "$$(gofmt -l .)" && go vet ./... && go test -race ./...'

cli: dev
	$(DEV) exec -T -e CGO_ENABLED=0 go go build -trimpath -o ../bin/sitka ./cmd/sitka
