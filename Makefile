export HOST_UID := $(shell id -u)
export HOST_GID := $(shell id -g)
export TEST_DATABASE_URL := postgres://sitka:sitka@127.0.0.1:55432/sitka
DEV := docker compose -f compose.dev.yaml

DESKTOP := docker run --rm --init -u $(HOST_UID):$(HOST_GID) -v $(CURDIR):/src -w /src/apps/desktop \
	-e HOME=/src/.cache -e CARGO_HOME=/src/.cache/cargo -e CARGO_TARGET_DIR=/src/.cache/desktop sitka-desktop-dev

.PHONY: proto dev test test-api test-core test-desktop e2e e2e-servers e2e-desktop helm images cli desktop desktop-image packages

# Installs the packages from a signed repository in Debian, Ubuntu and Fedora; needs make desktop
packages:
	./test/packages/run.sh

dev:
	mkdir -p .cache
	$(DEV) up -d --wait

# make -j3 test runs all parts in parallel
test: test-api test-core test-desktop

test-api: dev
	pnpm test

test-core: dev
	$(DEV) exec -T go sh -c 'test -z "$$(gofmt -l .)" && go vet ./... && go test -race ./...'

test-desktop: desktop-image
	$(DESKTOP) sh -c 'cd src-tauri && cargo fmt --check && cargo clippy --locked -- -D warnings && cargo test --locked'

# Generates code from proto/; the result is kept in git
proto: dev
	$(DEV) exec -T -e CGO_ENABLED=0 -e GOBIN=/src/.cache/bin go go install google.golang.org/protobuf/cmd/protoc-gen-go connectrpc.com/connect/cmd/protoc-gen-connect-go
	cd proto && PATH="$(CURDIR)/.cache/bin:$(CURDIR)/apps/api/node_modules/.bin:$$PATH" sh -c 'buf lint && buf generate'

# Real tunnels between containers
e2e: cli images
	./test/e2e/run.sh

# One device on two independent servers. Has its own addresses, may run next to e2e
e2e-servers: cli images
	./test/servers/run.sh

e2e-desktop: desktop images
	docker compose -f test/e2e/compose.yaml -f test/e2e/desktop.yaml build -q desktop
	./test/e2e/desktop.sh

# The chart in a throwaway Kubernetes. Not together with e2e: they use the same addresses
helm: cli images
	helm lint --strict deploy/helm/sitka --set publicUrl=http://x
	./test/helm/run.sh

images:
	docker build -q -f apps/api/Dockerfile -t sitka-api:dev .
	docker build -q -f core/Dockerfile -t sitka-coordinator:dev .
	docker build -q -f core/Dockerfile --target node -t sitka-node:dev .

cli: dev
	$(DEV) exec -T -e CGO_ENABLED=0 go go build -trimpath -o ../bin/ ./cmd/...

desktop-image:
	docker build -q -t sitka-desktop-dev - < apps/desktop/Dockerfile

# deb and rpm packages of the service and of the app: .cache/packages. VERSION=1.2.3 sets the version
desktop: cli desktop-image
	$(DESKTOP) pnpm tauri build --no-bundle $(if $(VERSION),--config '{"version":"$(VERSION)"}')
	rm -f .cache/packages/*
	deploy/linux/package.sh $(if $(filter aarch64,$(shell uname -m)),arm64,amd64) sitka sitka-desktop

# A stand with data, to try the admin panel and the app
.PHONY: demo demo-app demo-code demo-stop
demo: cli images
	./test/demo/run.sh

demo-app:
	SITKA_SOCKET=$(CURDIR)/.cache/demo/run/sitkad.sock .cache/desktop/release/sitka-desktop

demo-code:
	@python3 test/e2e/totp.py "$$(cat .cache/demo/totp)"

demo-stop:
	docker compose -f test/demo/compose.yaml stop -t 2
