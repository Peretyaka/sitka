export HOST_UID := $(shell id -u)
export HOST_GID := $(shell id -g)
export TEST_DATABASE_URL := postgres://sitka:sitka@127.0.0.1:55432/sitka
DEV := docker compose -f compose.dev.yaml

.PHONY: proto dev test test-api test-core e2e helm images cli

dev:
	mkdir -p .cache
	$(DEV) up -d --wait

# make -j2 test запускає обидві частини паралельно
test: test-api test-core

test-api: dev
	pnpm test

test-core: dev
	$(DEV) exec -T go sh -c 'test -z "$$(gofmt -l .)" && go vet ./... && go test -race ./...'

# Генерує код із proto/; результат зберігається в git
proto: dev
	$(DEV) exec -T -e CGO_ENABLED=0 -e GOBIN=/src/.cache/bin go go install google.golang.org/protobuf/cmd/protoc-gen-go connectrpc.com/connect/cmd/protoc-gen-connect-go
	cd proto && PATH="$(CURDIR)/.cache/bin:$(CURDIR)/apps/api/node_modules/.bin:$$PATH" sh -c 'buf lint && buf generate'

# Справжні тунелі між контейнерами
e2e: cli images
	./test/e2e/run.sh

# Чарт у тимчасовому Kubernetes. Не разом з e2e: стенди мають спільні адреси
helm: cli images
	helm lint --strict deploy/helm/sitka --set publicUrl=http://x --set image.registry=x
	./test/helm/run.sh

images:
	docker build -q -f apps/api/Dockerfile -t sitka-api:dev .
	docker build -q -f core/Dockerfile -t sitka-coordinator:dev .
	docker build -q -f core/Dockerfile --target node -t sitka-node:dev .

cli: dev
	$(DEV) exec -T -e CGO_ENABLED=0 go go build -trimpath -o ../bin/ ./cmd/...
