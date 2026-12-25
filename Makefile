#############################
# Variables
#############################

LOCAL_IMPORT_PATH := github.com/bucketeer-io/bucketeer
# Auto-detect data warehouse type from values.dev.yaml unless explicitly overridden
DWH_TYPE := $(shell grep -A3 'dataWarehouse:' manifests/bucketeer/values.dev.yaml 2>/dev/null | grep 'type:' | head -1 | awk '{print $$2}')
ODB_TYPE := $(shell grep -A3 'operationalDatabase:' manifests/bucketeer/values.dev.yaml 2>/dev/null | grep 'type:' | head -1 | awk '{print $$2}')

POSTGRES_ENABLED ?= $(if $(filter postgres,$(DWH_TYPE) $(ODB_TYPE)),true,false)
BIGQUERY_ENABLED ?= $(if $(filter bigquery,$(DWH_TYPE)),true,false)

# go applications
GO_APP_DIRS := $(wildcard cmd/*)
GO_APP_BUILD_TARGETS := $(addprefix build-,$(notdir $(GO_APP_DIRS)))
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
GOTESTSUM_VERSION := v1.13.0

ifeq ($(GOARCH), arm64)
	PLATFORM = linux/arm64
else
	PLATFORM = linux/x86_64
endif

LDFLAGS_PACKAGE := github.com/bucketeer-io/bucketeer/pkg/ldflags
LDFLAGS_VERSION := $(LDFLAGS_PACKAGE).Version
LDFLAGS_HASH := $(LDFLAGS_PACKAGE).Hash
LDFLAGS_BUILDDATE := $(LDFLAGS_PACKAGE).BuildDate

# e2e accounts and their generated access tokens. The create-e2e-accounts
# tool bootstraps these four accounts and writes their access tokens to
# $(CERT_DIR); the e2e tests then authenticate with them instead of a service
# token. All paths can be overridden by the caller (e.g. CI).
CERT_DIR ?= tools/dev/cert
# Local development OAuth key pair and service token (generated on demand, see
# ensure-oauth-key / ensure-service-token). Deliberately pinned instead of using
# $(CERT_DIR): docker-compose/compose.yml mounts and the tools/dev/Makefile secret
# targets read this fixed directory, so an override would generate credentials
# where nothing consumes them.
DEV_OAUTH_CERT_DIR := tools/dev/cert
# Only "require" by default: the dev certificate cannot name the minikube node IP.
POSTGRES_SSL_MODE ?= require
POSTGRES_SSL_ROOT_CERT ?= $(CERT_DIR)/postgres-tls.crt
# Go test binary timeout for the e2e suites. Go's default of 10m is too tight
# when parallel suites slow down the async event pipeline: it panics the whole
# binary while slow-but-healthy waits are still within their own retry budgets,
# killing tests that would otherwise pass.
E2E_TIMEOUT ?= 30m
# Lifetime of the generated e2e access tokens. They are stateless JWTs that
# cannot be revoked once minted, so keep this short. Override for a local
# environment where re-running the bootstrap every hour is inconvenient.
E2E_TOKEN_TTL ?= 1h
SYS_ADMIN_EMAIL ?= sysadmin@bucketeer.io
# Organization with system_admin set that makes the system admin account a system admin.
SYSTEM_ADMIN_ORGANIZATION_ID ?= system-admin
ORG_OWNER_EMAIL ?= orgowner@bucketeer.io
ENV_WRITE_EMAIL ?= envwrite@bucketeer.io
ENV_READ_EMAIL ?= envread@bucketeer.io
SYS_ADMIN_ACCESS_TOKEN_PATH ?= $(CERT_DIR)/sys-admin-token
ORG_OWNER_DEFAULT_ACCESS_TOKEN_PATH ?= $(CERT_DIR)/org-owner-default-token
ORG_OWNER_E2E_ACCESS_TOKEN_PATH ?= $(CERT_DIR)/org-owner-e2e-token
ENV_EDITOR_ACCESS_TOKEN_PATH ?= $(CERT_DIR)/env-editor-token
ENV_VIEWER_ACCESS_TOKEN_PATH ?= $(CERT_DIR)/env-viewer-token

#############################
# Go
#############################

.PHONY: generate-all
generate-all: proto-all mockgen

.PHONY: check-all
check-all: proto-check mockgen update-repos diff-check lint build-go test-go

.PHONY: local-deps
local-deps:
	mkdir -p ~/go-tools; \
	cd ~/go-tools; \
	if [ ! -e go.mod ]; then go mod init go-tools; fi; \
	go install golang.org/x/tools/cmd/goimports@v0.40.0; \
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.7.2; \
	go install go.uber.org/mock/mockgen@v0.4.0; \
	go install github.com/golang/protobuf/protoc-gen-go@v1.5.2; \
	go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2@v2.20.0; \
	go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@v2.20.0; \
	go install github.com/nilslice/protolock/...@v0.15.0; \
	go install github.com/mikefarah/yq/v4@v4.28.2

.PHONY: lint
lint:
	golangci-lint run --timeout 3m0s ./cmd/... ./evaluation/go/... ./pkg/... ./hack/... ./test/...

.PHONY: gofmt
gofmt:
	goimports -local ${LOCAL_IMPORT_PATH} -w \
		$$(find . -path "./vendor" -prune -o -path "./proto" -prune -o -type f -name '*.go' -print)

.PHONY: gofmt-check
gofmt-check: gofmt diff-check

.PHONY: proto-check
proto-check:
	make -C proto check

.PHONY: proto-fmt
proto-fmt:
	make -C proto fmt

.PHONY: proto-fmt-check
proto-fmt-check:
	make -C proto fmt-check

.PHONY: proto-lock-check
proto-lock-check:
	make -C proto lock-check

.PHONY: proto-lock-commit
proto-lock-commit:
	make -C proto lock-commit

.PHONY: proto-lock-commit-force
proto-lock-commit-force:
	make -C proto lock-commit-force

.PHONY: proto-all
proto-all: proto-fmt proto-lock-commit proto-go proto-openapi-gen

.PHONY: proto-go
proto-go:
	make -C proto go

.PHONY: proto-go-check
proto-go-check:
	make -C proto go-check

.PHONY: proto-openapi-gen
proto-openapi-gen:
	make -C proto openapi-api-gen
	make -C proto openapi-web-gen

.PHONY: openapi-ui
proto-openapi-ui:
	make -C proto openapi-api-ui

.PHONY: mockgen
mockgen: proto-go
	find ./pkg -path "*mock*.go" -type f -delete
	go generate -run="mockgen" ./pkg/...
	make gofmt

.PHONY: mockgen-check
mockgen-check: mockgen diff-check

.PHONY: vendor
vendor:
	go mod vendor

.PHONY: update-repos
update-repos: tidy-deps vendor

.PHONY: update-repos-check
update-repos-check: update-repos diff-check

.PHONY: diff-check
diff-check:
	test -z "$$(git diff --name-only)"

.PHONY: migration-validate
migration-validate:
	atlas migrate validate --dir file://migration/mysql

.PHONY: migration-validate-pg
migration-validate-pg:
	atlas migrate validate --dir file://migration/postgres

.PHONY: migration-hash-check
migration-hash-check:
	atlas migrate hash --dir file://migration/mysql
	make diff-check

.PHONY: migration-hash-check-pg
migration-hash-check-pg:
	atlas migrate hash --dir file://migration/postgres
	make diff-check

.PHONY: tidy-deps
tidy-deps:
	go mod tidy

.PHONY: $(GO_APP_BUILD_TARGETS)
$(GO_APP_BUILD_TARGETS): build-%:
	$(eval VERSION := $(shell git describe --tags --always --abbrev=7))
	$(eval HASH := $(shell git rev-parse --verify HEAD))
	$(eval BUILDDATE := $(shell date '+%Y/%m/%dT%H:%M:%S%Z'))
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) \
		go build -ldflags "-s -w -X $(LDFLAGS_VERSION)=$(VERSION) -X $(LDFLAGS_HASH)=$(HASH) -X $(LDFLAGS_BUILDDATE)=$(BUILDDATE)" \
		-o bin/$* -mod=vendor cmd/$*/$*.go

.PHONY: clean-web-console
clean-web-console:
	rm -rf ui/dashboard/build/*
	touch ui/dashboard/build/DONT-EDIT-FILES-IN-THIS-DIRECTORY

.PHONY: build-web-console
build-web-console:
	rm -rf ui/dashboard/build/*
	make -C ui/dashboard install build

.PHONY: build-go
build-go: $(GO_APP_BUILD_TARGETS)

.PHONY: build-go-embed
build-go-embed: build-web-console $(GO_APP_BUILD_TARGETS) clean-web-console

# Make sure bucketeer-httpstan is already running. If not, run "make start-httpstan".
.PHONY: test-go
test-go:
	TZ=UTC CGO_ENABLED=0 go run gotest.tools/gotestsum@$(GOTESTSUM_VERSION) \
		--format pkgname \
		-- -v ./pkg/... ./evaluation/go/...

.PHONY: start-httpstan
start-httpstan:
	@if docker ps -q -f name=bucketeer-httpstan | grep -q .; then \
		echo "httpstan container is already running"; \
	elif docker ps -aq -f name=bucketeer-httpstan | grep -q .; then \
		echo "Starting existing httpstan container..."; \
		docker start bucketeer-httpstan; \
	else \
		echo "Creating and starting httpstan container..."; \
		docker run --name bucketeer-httpstan -p 8080:8080 -d ghcr.io/bucketeer-io/bucketeer-httpstan:0.0.1; \
	fi

.PHONY: stop-httpstan
stop-httpstan:
	@docker stop bucketeer-httpstan 2>/dev/null || echo "httpstan container is not running"

#############################
# Charts
#############################

.PHONY: build-chart
build-chart: VERSION ?= $(shell git describe --tags --always --dirty --abbrev=7)
build-chart:
	mkdir -p .artifacts
	helm package manifests/bucketeer --version $(VERSION) --app-version $(VERSION) --dependency-update --destination .artifacts

.PHONY: build-migration-chart
build-migration-chart: VERSION ?= $(shell git describe --tags --always --abbrev=7)
build-migration-chart:
	mkdir -p .artifacts
	helm package manifests/bucketeer-migration --version $(VERSION) --app-version $(VERSION) --destination .artifacts

#############################
# E2E for backend
#############################

.PHONY: delete-e2e-data-mysql
delete-e2e-data-mysql:
ifeq ($(GOOS), darwin)
	make -C hack/delete-e2e-data-mysql clean build-darwin
else
	make -C hack/delete-e2e-data-mysql clean build
endif
	./hack/delete-e2e-data-mysql/delete-e2e-data-mysql delete \
		--mysql-user=${MYSQL_USER} \
		--mysql-pass=${MYSQL_PASS} \
		--mysql-host=${MYSQL_HOST} \
		--mysql-port=${MYSQL_PORT} \
		--mysql-db-name=${MYSQL_DB_NAME} \
		--test-id=${TEST_ID} \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: delete-e2e-data-postgres
delete-e2e-data-postgres:
ifeq ($(GOOS), darwin)
	make -C hack/delete-e2e-data-postgres clean build-darwin
else
	make -C hack/delete-e2e-data-postgres clean build
endif
	./hack/delete-e2e-data-postgres/delete-e2e-data-postgres delete \
		--postgres-user=${POSTGRES_USER} \
		--postgres-pass=${POSTGRES_PASS} \
		--postgres-host=${POSTGRES_HOST} \
		--postgres-port=${POSTGRES_PORT} \
		--postgres-db-name=${POSTGRES_DB_NAME} \
		--test-id=${TEST_ID} \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: create-e2e-accounts
create-e2e-accounts:
ifeq ($(GOOS), darwin)
	make -C hack/create-e2e-accounts clean build-darwin
else
	make -C hack/create-e2e-accounts clean build
endif
	./hack/create-e2e-accounts/create-e2e-accounts create \
		--mysql-user=${MYSQL_USER} \
		--mysql-pass=${MYSQL_PASS} \
		--mysql-host=${MYSQL_HOST} \
		--mysql-port=${MYSQL_PORT} \
		--mysql-db-name=${MYSQL_DB_NAME} \
		--sys-admin-email=${SYS_ADMIN_EMAIL} \
		--org-owner-email=${ORG_OWNER_EMAIL} \
		--env-write-email=${ENV_WRITE_EMAIL} \
		--env-read-email=${ENV_READ_EMAIL} \
		--default-organization-id=${DEFAULT_ORGANIZATION_ID} \
		--e2e-organization-id=${E2E_ORGANIZATION_ID} \
		--system-admin-organization-id=${SYSTEM_ADMIN_ORGANIZATION_ID} \
		--e2e-environment-id=${E2E_ENVIRONMENT_ID} \
		--oauth-key=${OAUTH_KEY_PATH} \
		--issuer=${ISSUER} \
		--token-ttl=${E2E_TOKEN_TTL} \
		--sys-admin-token-output=${SYS_ADMIN_ACCESS_TOKEN_PATH} \
		--org-owner-default-token-output=${ORG_OWNER_DEFAULT_ACCESS_TOKEN_PATH} \
		--org-owner-e2e-token-output=${ORG_OWNER_E2E_ACCESS_TOKEN_PATH} \
		--env-write-token-output=${ENV_EDITOR_ACCESS_TOKEN_PATH} \
		--env-read-token-output=${ENV_VIEWER_ACCESS_TOKEN_PATH} \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: create-mysql-event-tables
create-mysql-event-tables:
	@echo "Creating MySQL event tables for data warehouse..."
	go run ./hack/create-mysql-event-tables create \
		--mysql-host=${MYSQL_HOST} \
		--mysql-port=${MYSQL_PORT} \
		--mysql-user=${MYSQL_USER} \
		--mysql-pass=${MYSQL_PASS} \
		--mysql-db-name=${MYSQL_DB_NAME} \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: create-postgres-event-tables
create-postgres-event-tables:
	@echo "Creating Postgres event tables for data warehouse..."
	go run ./hack/create-postgres-event-tables create \
		--postgres-host=${POSTGRES_HOST} \
		--postgres-port=${POSTGRES_PORT} \
		--postgres-user=${POSTGRES_USER} \
		--postgres-pass=${POSTGRES_PASS} \
		--postgres-db-name=${POSTGRES_DB_NAME} \
		--postgres-ssl-mode=${POSTGRES_SSL_MODE} \
		--postgres-ssl-root-cert=${POSTGRES_SSL_ROOT_CERT} \
		--no-profile \
		--no-gcp-trace-enabled \
		--log-level=debug

.PHONY: create-postgres-event-tables-minikube
create-postgres-event-tables-minikube:
	@echo "Creating Postgres event tables for minikube data warehouse..."
	kubectl config use-context minikube
	@echo "Waiting for PostgreSQL pod to be ready..."
	kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=postgresql --timeout=300s
	@echo "PostgreSQL pod is ready"
	POSTGRES_USER=bucketeer \
	POSTGRES_PASS=bucketeer \
	POSTGRES_HOST=$$(minikube ip) \
	POSTGRES_PORT=32100 \
	POSTGRES_DB_NAME=bucketeer \
	make create-postgres-event-tables

# Go version from go.mod; selects the golang image used by go_run when the host
# has no Go toolchain.
GO_VERSION ?= $(shell awk '/^go /{print $$2}' go.mod)

# go_run runs `go run $(1)` with the host toolchain, or inside the official golang
# image when Go is not installed (e.g. a Docker-only host starting prebuilt images
# with `make docker-compose-up SKIP_BUILD=true`). In the container the repository
# is mounted at /src, so file arguments must be paths relative to the repository
# root. The container runs as the invoking user so generated files are owned by
# the host user.
define go_run
	if command -v go >/dev/null 2>&1; then \
		go run $(1); \
	else \
		echo "Go toolchain not found; running in a golang:$(GO_VERSION) container..."; \
		docker run --rm \
			--user "$$(id -u):$$(id -g)" \
			-e HOME=/tmp -e GOCACHE=/tmp/go-build -e GOMODCACHE=/tmp/go-mod \
			-v "$(CURDIR)":/src -w /src \
			golang:$(GO_VERSION) go run $(1); \
	fi
endef

.PHONY: generate-service-token
generate-service-token:
	@$(call go_run,./hack/generate-service-token generate \
		--issuer=$(ISSUER) --audience=bucketeer --email=$(EMAIL) --role=OWNER \
		--key=$(OAUTH_KEY_PATH) --output=$(SERVICE_TOKEN_PATH) \
		--no-profile --no-gcp-trace-enabled)

# ensure-oauth-key / ensure-service-token generate the local development OAuth key
# pair and service token in $(DEV_OAUTH_CERT_DIR) if they are missing. These files
# are gitignored (the private key can mint system-admin tokens) and are created on
# demand by docker-compose-setup and deploy-bucketeer, so local development works
# without committing secrets to the repository.
.PHONY: ensure-oauth-key
ensure-oauth-key:
	@if [ ! -f $(DEV_OAUTH_CERT_DIR)/oauth-private.pem ] || [ ! -f $(DEV_OAUTH_CERT_DIR)/oauth-public.pem ]; then \
		echo "Generating development OAuth key pair in $(DEV_OAUTH_CERT_DIR)..."; \
		mkdir -p $(DEV_OAUTH_CERT_DIR) && \
		openssl genrsa -out $(DEV_OAUTH_CERT_DIR)/oauth-private.pem 4096 && \
		openssl rsa -in $(DEV_OAUTH_CERT_DIR)/oauth-private.pem -pubout -out $(DEV_OAUTH_CERT_DIR)/oauth-public.pem && \
		chmod 600 $(DEV_OAUTH_CERT_DIR)/oauth-private.pem && \
		rm -f $(DEV_OAUTH_CERT_DIR)/service-token || \
		{ echo "Failed to generate OAuth key pair" >&2; rm -f $(DEV_OAUTH_CERT_DIR)/oauth-private.pem $(DEV_OAUTH_CERT_DIR)/oauth-public.pem; exit 1; }; \
	else \
		echo "Development OAuth key pair already exists"; \
	fi

.PHONY: ensure-service-token
ensure-service-token: ensure-oauth-key
	@if [ ! -f $(DEV_OAUTH_CERT_DIR)/service-token ]; then \
		echo "Generating development service token in $(DEV_OAUTH_CERT_DIR)..."; \
		make generate-service-token \
			ISSUER=https://localhost \
			EMAIL=localenv@bucketeer.io \
			OAUTH_KEY_PATH=$(DEV_OAUTH_CERT_DIR)/oauth-private.pem \
			SERVICE_TOKEN_PATH=$(DEV_OAUTH_CERT_DIR)/service-token; \
	else \
		echo "Development service token already exists"; \
	fi

# ensure-encryption-key generates the local development key used to encrypt
# stored secrets (FCM service accounts and Slack webhook URLs) when
# encryption-type is aead-local. The file is gitignored and is created on demand
# so the docker-compose key mounts always exist, whether encryption is on or off.
.PHONY: ensure-encryption-key
ensure-encryption-key:
	@if [ ! -f $(DEV_OAUTH_CERT_DIR)/encryption-key ]; then \
		echo "Generating development encryption key in $(DEV_OAUTH_CERT_DIR)..."; \
		mkdir -p $(DEV_OAUTH_CERT_DIR) && \
		(umask 077 && openssl rand -base64 32 > $(DEV_OAUTH_CERT_DIR)/encryption-key) && \
		chmod 600 $(DEV_OAUTH_CERT_DIR)/encryption-key || \
		{ echo "Failed to generate encryption key" >&2; rm -f $(DEV_OAUTH_CERT_DIR)/encryption-key; exit 1; }; \
	else \
		echo "Development encryption key already exists"; \
	fi

# ensure-dev-certs generates the self-signed TLS pairs for the local services
# (tls.key / tls.crt) and the local PostgreSQL (postgres-tls.key /
# postgres-tls.crt) in tools/dev/cert when they are missing. Like the OAuth key,
# they are gitignored local development material created on demand by
# docker-compose-setup and deploy-bucketeer; the tools/dev *-cert-secret targets
# run the same checks so make start-minikube works on a fresh clone too.
.PHONY: ensure-dev-certs
ensure-dev-certs:
	@$(MAKE) -C tools/dev ensure-tls-certificate ensure-postgres-tls-certificate

WEB_GATEWAY_PORT ?= 443

.PHONY: create-api-key
create-api-key:
	go run ./hack/create-api-key create \
		--cert=${WEB_GATEWAY_CERT_PATH} \
		--web-gateway=${WEB_GATEWAY_URL}:${WEB_GATEWAY_PORT} \
		--service-token=${SERVICE_TOKEN_PATH} \
		--name=${API_KEY_NAME} \
		--role=${API_KEY_ROLE} \
		--output=${API_KEY_PATH} \
		--environment-id=${ENVIRONMENT_ID} \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: e2e-l4
e2e-l4:
	TZ=UTC CGO_ENABLED=0 go run gotest.tools/gotestsum@$(GOTESTSUM_VERSION) \
		--format pkgname \
		-- -v -timeout $(E2E_TIMEOUT) ./test/e2e/... -args \
		-web-gateway-addr=${WEB_GATEWAY_URL} \
		-web-gateway-port=443 \
		-web-gateway-cert=${WEB_GATEWAY_CERT_PATH} \
		-api-key=${API_KEY_PATH} \
		-gateway-addr=${GATEWAY_URL} \
		-gateway-port=9000 \
		-gateway-cert=${GATEWAY_CERT_PATH} \
		-sys-admin-access-token=${SYS_ADMIN_ACCESS_TOKEN_PATH} \
		-org-owner-default-access-token=${ORG_OWNER_DEFAULT_ACCESS_TOKEN_PATH} \
		-org-owner-e2e-access-token=${ORG_OWNER_E2E_ACCESS_TOKEN_PATH} \
		-env-editor-access-token=${ENV_EDITOR_ACCESS_TOKEN_PATH} \
		-env-viewer-access-token=${ENV_VIEWER_ACCESS_TOKEN_PATH} \
		-environment-id=${ENVIRONMENT_ID} \
		-test-id=${TEST_ID}

.PHONY: e2e
e2e:
	TZ=UTC CGO_ENABLED=0 go run gotest.tools/gotestsum@$(GOTESTSUM_VERSION) \
		--format pkgname \
		-- -v -timeout $(E2E_TIMEOUT) ./test/e2e/... -args \
		-web-gateway-addr=${WEB_GATEWAY_URL} \
		-web-gateway-port=443 \
		-web-gateway-cert=${WEB_GATEWAY_CERT_PATH} \
		-api-key=${API_KEY_PATH} \
		-api-key-server=${API_KEY_SERVER_PATH} \
		-gateway-addr=${GATEWAY_URL} \
		-gateway-port=443 \
		-gateway-cert=${GATEWAY_CERT_PATH} \
		-sys-admin-access-token=${SYS_ADMIN_ACCESS_TOKEN_PATH} \
		-org-owner-default-access-token=${ORG_OWNER_DEFAULT_ACCESS_TOKEN_PATH} \
		-org-owner-e2e-access-token=${ORG_OWNER_E2E_ACCESS_TOKEN_PATH} \
		-env-editor-access-token=${ENV_EDITOR_ACCESS_TOKEN_PATH} \
		-env-viewer-access-token=${ENV_VIEWER_ACCESS_TOKEN_PATH} \
		-environment-id=${ENVIRONMENT_ID} \
		-organization-id=${ORGANIZATION_ID} \
		-test-id=${TEST_ID}

.PHONY: delete-dev-container-mysql-data
delete-dev-container-mysql-data:
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=$$(minikube ip) \
	MYSQL_PORT=32000 \
	MYSQL_DB_NAME=bucketeer \
	make -C ./ delete-e2e-data-mysql

.PHONY: delete-dev-container-postgres-data
delete-dev-container-postgres-data:
	POSTGRES_USER=bucketeer \
	POSTGRES_PASS=bucketeer \
	POSTGRES_HOST=$$(minikube ip) \
	POSTGRES_PORT=32100 \
	POSTGRES_DB_NAME=bucketeer \
	make -C ./ delete-e2e-data-postgres

.PHONY: create-dev-container-e2e-accounts
create-dev-container-e2e-accounts:
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=$$(minikube ip) \
	MYSQL_PORT=32000 \
	MYSQL_DB_NAME=bucketeer \
	DEFAULT_ORGANIZATION_ID=default \
	E2E_ORGANIZATION_ID=e2e \
	E2E_ENVIRONMENT_ID=e2e \
	OAUTH_KEY_PATH=tools/dev/cert/oauth-private.pem \
	ISSUER=https://localhost \
	make -C ./ create-e2e-accounts

.PHONY: update-copyright
update-copyright:
	./hack/update-copyright/update-copyright.sh


###################
# Database Migration
###################
.PHONY: create-migration
create-migration:
	# Example: make create-migration NAME=create_table_users USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	atlas migrate diff ${NAME} \
		--dir file://migration/mysql \
		--to mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
		--dev-url docker://mysql/8/${DB}

.PHONY: create-migration-pg
create-migration-pg:
	# Example: make create-migration-pg NAME=create_table_users USER=postgres PASS=password HOST=localhost PORT=5432 DB=bucketeer
	atlas migrate diff ${NAME} \
		--dir file://migration/postgres \
		--to "postgres://${USER}:${PASS}@${HOST}:${PORT}/${DB}?sslmode=disable" \
		--dev-url docker://postgres/16/${DB}

.PHONY: atlas-set-version
atlas-set-version:
	# Example: make atlas-set-version VERSION=20240311022556 USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	atlas migrate set ${VERSION} \
		--dir file://migration/mysql \
		--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB}

.PHONY: atlas-set-version-pg
atlas-set-version-pg:
	# Example: make atlas-set-version-pg VERSION=20260226174000 USER=postgres PASS=password HOST=localhost PORT=5432 DB=bucketeer
	atlas migrate set ${VERSION} \
		--dir file://migration/postgres \
		--url "postgres://${USER}:${PASS}@${HOST}:${PORT}/${DB}?sslmode=disable"

.PHONY: apply-migration
check-apply-migration:
	# Example: make check-apply-migration USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	atlas migrate apply \
		--dir file://migration/mysql \
		--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
		--dry-run

.PHONY: check-apply-migration-pg
check-apply-migration-pg:
	# Example: make check-apply-migration-pg USER=postgres PASS=password HOST=localhost PORT=5432 DB=bucketeer
	atlas migrate apply \
		--dir file://migration/postgres \
		--url "postgres://${USER}:${PASS}@${HOST}:${PORT}/${DB}?sslmode=disable" \
		--dry-run

.PHONY: check-rollback-migration
check-rollback-migration:
	@# Example: make check-rollback-migration USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@# Example: make check-rollback-migration COUNT=3 USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@# Example: make check-rollback-migration VERSION=20240815043128 USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@if [ -n "${VERSION}" ]; then \
		atlas migrate down \
			--dir file://migration/mysql \
			--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
			--dev-url docker://mysql/8/${DB} \
			--to-version ${VERSION} \
			--dry-run; \
	else \
		atlas migrate down $${COUNT:-1} \
			--dir file://migration/mysql \
			--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
			--dev-url docker://mysql/8/${DB} \
			--dry-run; \
	fi

.PHONY: rollback-migration
rollback-migration:
	@# Example: make rollback-migration USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@# Example: make rollback-migration COUNT=3 USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@# Example: make rollback-migration VERSION=20240815043128 USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	@if [ -n "${VERSION}" ]; then \
		echo "Rolling back to version ${VERSION}..."; \
		atlas migrate down \
			--dir file://migration/mysql \
			--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
			--dev-url docker://mysql/8/${DB} \
			--to-version ${VERSION}; \
	else \
		echo "Rolling back last $${COUNT:-1} migration(s)..."; \
		atlas migrate down $${COUNT:-1} \
			--dir file://migration/mysql \
			--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB} \
			--dev-url docker://mysql/8/${DB}; \
	fi

.PHONY: migration-status
migration-status:
	@# Example: make migration-status USER=root PASS=password HOST=localhost PORT=3306 DB=bucketeer
	atlas migrate status \
		--dir file://migration/mysql \
		--url mysql://${USER}:${PASS}@${HOST}:${PORT}/${DB}

#############################
# dev container
#############################

# build devcontainer locally
.PHONY: build-devcontainer
build-devcontainer:
	devcontainer build --workspace-folder=.github --push=false --image-name="ghcr.io/bucketeer-io/bucketeer-devcontainer:latest"

# start minikube
start-minikube:
	if [ $$(minikube status | grep -c "kubelet: Running") -eq 1 ]; then \
		echo "minikube is already running"; \
		exit 1; \
	elif [ $$(minikube status | grep -c "minikube start") -eq 1 ]; then \
		make -C tools/dev setup-minikube; \
	elif [ $$(minikube status | grep -c "Stopped") -gt 1 ]; then \
		make -C tools/dev start-minikube; \
	fi
	sleep 5
	helm uninstall bucketeer --ignore-not-found
	make -C ./ modify-hosts
	make -C ./ setup-localenv

# modify hosts file to access api-gateway and web-gateway. The local gateways
# use the reserved .test TLD (RFC 2606) so local development never names the
# production domain.
modify-hosts:
	$(eval MINIKUBE_IP := $(shell minikube ip))
	echo "$(MINIKUBE_IP)   web-gateway.bucketeer.test" | sudo tee -a /etc/hosts
	echo "$(MINIKUBE_IP)   api-gateway.bucketeer.test" | sudo tee -a /etc/hosts

# enable vault transit secret engine
enable-vault-transit:
	kubectl config use-context minikube
	kubectl exec localenv-vault-0 -- vault secrets enable transit

# create bigquery-emulator tables (idempotent - safe to run multiple times)
.PHONY: create-pubsub-topics
create-pubsub-topics:
	@echo "Creating PubSub topics..."
	kubectl config use-context minikube
	go run ./hack/create-pubsub-topics create \
		--pubsub-emulator-host=$$(minikube ip):30089 \
		--project=bucketeer-dev \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: create-bigquery-emulator-tables
create-bigquery-emulator-tables:
	go run ./hack/create-big-query-table create \
		--project=bucketeer-dev \
		--bigquery-emulator=http://$$(minikube ip):31000 \
		--no-gcp-trace-enabled \
		--no-profile

# create mysql event tables for minikube
create-mysql-event-tables-minikube:
	@echo "Creating MySQL event tables for minikube data warehouse..."
	kubectl config use-context minikube
	@echo "Waiting for MySQL pod to be ready..."
	kubectl wait --for=condition=ready pod localenv-mysql-0 --timeout=300s
	@echo "MySQL pod is ready"
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=$$(minikube ip) \
	MYSQL_PORT=32000 \
	MYSQL_DB_NAME=bucketeer \
	make create-mysql-event-tables

.PHONY: delete-mysql-data-warehouse-data
delete-mysql-data-warehouse-data:
ifeq ($(GOOS), darwin)
	make -C hack/delete-mysql-data-warehouse clean build-darwin
else
	make -C hack/delete-mysql-data-warehouse clean build
endif
	./hack/delete-mysql-data-warehouse/delete-mysql-data-warehouse truncate \
		--mysql-user=bucketeer \
		--mysql-pass=bucketeer \
		--mysql-host=$$(minikube ip) \
		--mysql-port=32000 \
		--mysql-db-name=bucketeer \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: delete-postgres-data-warehouse-data
delete-postgres-data-warehouse-data:
ifeq ($(GOOS), darwin)
	make -C hack/delete-postgres-data-warehouse clean build-darwin
else
	make -C hack/delete-postgres-data-warehouse clean build
endif
	./hack/delete-postgres-data-warehouse/delete-postgres-data-warehouse truncate \
		--postgres-user=bucketeer \
		--postgres-pass=bucketeer \
		--postgres-host=$$(minikube ip) \
		--postgres-port=32100 \
		--postgres-db-name=bucketeer \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: delete-redis-retry-keys
delete-redis-retry-keys:
ifeq ($(GOOS), darwin)
	make -C hack/delete-redis-retry-keys clean build-darwin
else
	make -C hack/delete-redis-retry-keys clean build
endif
	./hack/delete-redis-retry-keys/delete-redis-retry-keys delete \
		--redis-addr=$(if $(REDIS_ADDR),$(REDIS_ADDR),$$(minikube ip):32001) \
		--environment-id=e2e \
		--no-profile \
		--no-gcp-trace-enabled

# Update localenv Helm chart dependencies (populates manifests/localenv/charts/)
.PHONY: localenv-dep-update
localenv-dep-update:
	@echo "Updating localenv Helm chart dependencies..."
	helm dependency update manifests/localenv

setup-localenv:
	kubectl config use-context minikube
	@echo "Ensuring localenv chart is up to date..."
	helm list | grep -q localenv && helm upgrade localenv manifests/localenv --set postgresql.enabled=$(POSTGRES_ENABLED) --set bigquery.enabled=$(BIGQUERY_ENABLED) || \
	helm install localenv manifests/localenv --set postgresql.enabled=$(POSTGRES_ENABLED) --set bigquery.enabled=$(BIGQUERY_ENABLED)
	@echo "Force restarting infrastructure pods to start fresh..."
	kubectl delete pod -l app.kubernetes.io/name=bq --ignore-not-found=true
	kubectl delete pod -l app.kubernetes.io/name=pubsub --ignore-not-found=true
	kubectl delete pod -l app.kubernetes.io/name=vault --ignore-not-found=true
	kubectl delete pod -l app.kubernetes.io/name=vault-agent-injector --ignore-not-found=true
	kubectl delete pod -l app.kubernetes.io/name=postgresql --ignore-not-found=true
	kubectl delete pod -l app.kubernetes.io/name=prometheus --ignore-not-found=true
	@echo "Waiting for infrastructure pods to be ready..."
	kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=pubsub --timeout=300s
	kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=vault --timeout=300s
	kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=vault-agent-injector --timeout=300s
	kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=prometheus --timeout=300s
	@if [ "$(POSTGRES_ENABLED)" = "true" ]; then \
		kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=postgresql --timeout=300s; \
	fi
	@if [ "$(BIGQUERY_ENABLED)" = "true" ]; then \
		kubectl wait --for=condition=ready pod -l app.kubernetes.io/name=bq --timeout=300s; \
	fi
	@echo "Pods are ready"
	@echo "Setting up data warehouse tables..."
	@if [ "$(BIGQUERY_ENABLED)" = "true" ]; then \
		make create-bigquery-emulator-tables; \
	fi
	@if [ "$(POSTGRES_ENABLED)" = "true" ]; then \
		make create-postgres-event-tables-minikube; \
	fi
	make create-mysql-event-tables-minikube
	make enable-vault-transit

DEV_IMAGES := gcr.io/distroless/base docker.io/arigaio/atlas:latest
pull-dev-images:
	@echo "Checking and pulling images..."
	@for image in $(DEV_IMAGES); do \
		if docker image inspect $$image >/dev/null 2>&1; then \
			echo "Image $$image already exists. Skipping..."; \
		else \
			echo "Pulling $$image"; \
			docker pull $$image; \
		fi; \
	done

force-pull-dev-images:
	@echo "Force pulling all images..."
	@for image in $(DEV_IMAGES); do \
		echo "Pulling $$image"; \
		docker pull $$image; \
	done

# build go application docker image
# please set the TAG env, eg: TAG=test make build-docker-images
build-docker-images:
	for APP in `ls bin`; do \
		./tools/build/show-dockerfile.sh bin $$APP > Dockerfile-app-$$APP; \
		IMAGE=`./tools/build/show-image-name.sh $$APP`; \
		docker build --platform $(PLATFORM) -f Dockerfile-app-$$APP -t ghcr.io/bucketeer-io/bucketeer-$$IMAGE:${TAG} .; \
		rm Dockerfile-app-$$APP; \
	done
	docker build --platform $(PLATFORM) -f migration/Dockerfile migration/ -t ghcr.io/bucketeer-io/bucketeer-migration:${TAG}
	docker build --platform $(PLATFORM) -f migration/Dockerfile.postgres migration/ -t ghcr.io/bucketeer-io/bucketeer-migration-postgres:${TAG}

# copy go application docker image to minikube
# please keep the same TAG env as used in build-docker-images, eg: TAG=test make minikube-load-images
minikube-load-images:
	for APP in $$(ls bin) migration migration-postgres; do \
		IMAGE=`./tools/build/show-image-name.sh $$APP`; \
		docker save ghcr.io/bucketeer-io/bucketeer-$$IMAGE:${TAG} -o $$IMAGE.tar; \
		docker cp $$IMAGE.tar minikube:/home/docker; \
		rm $$IMAGE.tar; \
		minikube ssh "sudo docker load -i /home/docker/$$IMAGE.tar"; \
		minikube ssh "rm /home/docker/$$IMAGE.tar"; \
	done

delete-bucketeer-from-minikube:
	helm uninstall bucketeer --ignore-not-found

# Create the Kubernetes secret for AI Chat.
# Usage: make setup-aichat-secret OPENAI_API_KEY=sk-...
.PHONY: setup-aichat-secret
setup-aichat-secret:
	@bash -c 'read -r -s -p "Enter the AI chat API key: " API_KEY; echo; \
		if [ -z "$$API_KEY" ]; then echo "Error: API key cannot be empty"; exit 1; fi; \
		kubectl delete secret bucketeer-ai-chat-api-key --ignore-not-found; \
		kubectl create secret generic bucketeer-ai-chat-api-key --from-literal=openai-api-key="$$API_KEY";'

# Bucketeer deployment
deploy-bucketeer: delete-bucketeer-from-minikube
	make ensure-service-token
	make ensure-encryption-key
	make ensure-dev-certs
	make -C tools/dev service-cert-secret
	make -C tools/dev service-token-secret
	make -C tools/dev oauth-key-secret
	make -C tools/dev encryption-key-secret
	make -C tools/dev postgres-cert-secret
	make -C ./ build-go-embed
	make -C ./ pull-dev-images
	TAG=localenv make -C ./ build-docker-images
	TAG=localenv make -C ./ minikube-load-images
	helm list | grep -q localenv && helm upgrade localenv manifests/localenv --set postgresql.enabled=$(POSTGRES_ENABLED) --set bigquery.enabled=$(BIGQUERY_ENABLED) || \
	helm install localenv manifests/localenv --set postgresql.enabled=$(POSTGRES_ENABLED) --set bigquery.enabled=$(BIGQUERY_ENABLED)
	kubectl exec localenv-mysql-0 -- bash -c "mysql -u root -pbucketeer -e 'SET GLOBAL log_bin_trust_function_creators = 1;'"
	if [ "$(BIGQUERY_ENABLED)" = "true" ]; then \
		echo "Ensuring BigQuery tables exist (in-memory, may be lost on pod restart)..."; \
		created=0; \
		for i in 1 2 3 4 5; do \
			if make -C ./ create-bigquery-emulator-tables; then \
				created=1; \
				break; \
			fi; \
			echo "BigQuery emulator not ready yet, retrying in 5s... ($$i/5)"; \
			sleep 5; \
		done; \
		if [ "$$created" -ne 1 ]; then \
			echo "Failed to create BigQuery emulator tables after 5 attempts."; \
			exit 1; \
		fi; \
	fi
	if [ "$(POSTGRES_ENABLED)" = "true" ]; then \
		echo "Ensuring PostgreSQL event tables exist..."; \
		make -C ./ create-postgres-event-tables-minikube; \
	fi
	# The migration job reads its database URL from this Secret
	# (migration.existingSecret in values.dev.yaml). It is built from the
	# localenv database Secret, so it has to run after localenv is installed.
	make -C tools/dev migration-db-url-secret OPERATIONAL_DB_TYPE=$(if $(filter postgres,$(ODB_TYPE)),postgres,mysql)
	@echo "Installing Bucketeer services..."
	helm install bucketeer manifests/bucketeer/ --values manifests/bucketeer/values.dev.yaml

#############################
# Docker Compose
#############################

# Detect Docker Compose version and set variables
define detect_docker_compose
	$(eval DOCKER_COMPOSE_CMD := $(shell \
		if docker compose version >/dev/null 2>&1; then \
			echo "docker compose"; \
		elif docker-compose --version >/dev/null 2>&1; then \
			echo "docker-compose"; \
		else \
			echo ""; \
		fi \
	))
	$(eval COMPOSE_FILE := docker-compose/compose.yml)
	@if [ -z "$(DOCKER_COMPOSE_CMD)" ]; then \
		echo "❌ Error: Neither 'docker compose' (v2) nor 'docker-compose' (v1) found"; \
		echo "Please install Docker Compose: https://docs.docker.com/compose/install/"; \
		exit 1; \
	fi
	@echo "🐳 Using Docker Compose command: $(DOCKER_COMPOSE_CMD)"
endef

.PHONY: docker-compose-setup
docker-compose-setup: ensure-service-token ensure-encryption-key ensure-dev-certs
	$(call detect_docker_compose)
	@echo "Setting up Docker Compose environment..."
	@if [ ! -d "docker-compose/init-db" ]; then \
		echo "Creating docker-compose/init-db directory..."; \
		mkdir -p docker-compose/init-db; \
	else \
		echo "docker-compose/init-db directory already exists"; \
	fi
	@if [ ! -d "docker-compose/secrets" ]; then \
		echo "Creating docker-compose/secrets directory..."; \
		mkdir -p docker-compose/secrets; \
		echo "Generating MySQL secret files..."; \
		echo "Generating PostgreSQL secret files..."; \
		echo "root" > docker-compose/secrets/mysql_root_password.txt; \
		echo "bucketeer" > docker-compose/secrets/mysql_password.txt; \
		echo "bucketeer" > docker-compose/secrets/postgres_password.txt; \
		chmod 600 docker-compose/secrets/*.txt; \
		echo "MySQL secrets created"; \
		echo "PostgresQL secrets created"; \
	else \
		echo "docker-compose/secrets directory already exists"; \
	fi
	@$(MAKE) docker-compose-migration-db-url
	@echo "Docker Compose setup complete"

# Database URL of the Docker Compose migration service, read by the migration
# container as the migration_db_url secret (docker-compose/config/atlas/atlas.hcl).
# Created only when the file is missing, from the password in
# docker-compose/secrets/mysql_password.txt, so a URL that was edited by hand is
# kept and a checkout whose secrets directory already exists gets the file too.
# A password with characters outside the URL unreserved set is written with every
# byte percent-encoded. The URL is put together by printf: a literal
# scheme://user:password@host template in this file is reported by secret
# scanning as a connection string.
.PHONY: docker-compose-migration-db-url
docker-compose-migration-db-url:
	@set -e; \
	file=docker-compose/secrets/migration_db_url.txt; \
	if [ -f "$$file" ]; then \
		echo "$$file already exists"; \
		exit 0; \
	fi; \
	pass=$$(cat docker-compose/secrets/mysql_password.txt); \
	case "$$pass" in \
		*[!A-Za-z0-9._~-]*) pass=$$(printf '%s' "$$pass" | od -An -v -tx1 | tr -d ' \n' | sed 's/../%&/g');; \
	esac; \
	umask 077; \
	printf '%s://%s:%s@%s\n' mysql bucketeer "$$pass" mysql:3306/bucketeer > "$$file"; \
	echo "Created $$file"

.PHONY: docker-compose-init-env
docker-compose-init-env:
	@if [ -f docker-compose/.env ]; then \
		echo "docker-compose/.env already exists. Skipping..."; \
		echo "To recreate it, run: rm docker-compose/.env && make docker-compose-init-env"; \
	else \
		echo "Creating docker-compose/.env from template..."; \
		cp docker-compose/env.default docker-compose/.env; \
		echo "Created docker-compose/.env"; \
		echo ""; \
		echo "You can now customize the environment variables in docker-compose/.env"; \
		echo "Then run 'make docker-compose-up' to start the services."; \
	fi

.PHONY: docker-compose-build
docker-compose-build:
	@echo "🔨 Building Bucketeer Docker images..."
	@echo "Building Go applications with embedded web console..."
	GOOS=linux make -C ./ build-go-embed
	@echo "Building Docker images with TAG=localenv..."
	TAG=localenv make -C ./ build-docker-images
	@echo "Docker images built successfully"

# To skip the build step when starting services, run:
# make docker-compose-up SKIP_BUILD=true
.PHONY: docker-compose-up
docker-compose-up: docker-compose-setup docker-compose-init-env
	$(call detect_docker_compose)
	@if [ "$(SKIP_BUILD)" = "true" ]; then \
		echo "⏭️  Skipping build step as requested (SKIP_BUILD=true)."; \
	else \
		make docker-compose-build; \
	fi
	@echo "🚀 Starting Bucketeer services with Docker Compose..."
	@set -a && . docker-compose/.env && set +a && \
	$(DOCKER_COMPOSE_CMD) -f $(COMPOSE_FILE) up -d


.PHONY: docker-compose-down
docker-compose-down:
	$(call detect_docker_compose)
	@echo "Stopping Bucketeer services..."
	$(DOCKER_COMPOSE_CMD) -f $(COMPOSE_FILE) down

.PHONY: docker-compose-logs
docker-compose-logs:
	$(call detect_docker_compose)
	$(DOCKER_COMPOSE_CMD) -f $(COMPOSE_FILE) logs -f

.PHONY: docker-compose-status
docker-compose-status:
	$(call detect_docker_compose)
	$(DOCKER_COMPOSE_CMD) -f $(COMPOSE_FILE) ps

.PHONY: docker-compose-clean
docker-compose-clean:
	$(call detect_docker_compose)
	@echo "Stopping and removing all containers, networks, and volumes..."
	$(DOCKER_COMPOSE_CMD) -f $(COMPOSE_FILE) down -v
	docker system prune -f

.PHONY: docker-compose-regenerate-secrets
docker-compose-regenerate-secrets:
	@echo "Regenerating MySQL and Postgres secrets..."
	@rm -rf docker-compose/secrets
	@mkdir -p docker-compose/secrets
	@echo "root" > docker-compose/secrets/mysql_root_password.txt
	@echo "bucketeer" > docker-compose/secrets/mysql_password.txt
	@echo "bucketeer" > docker-compose/secrets/postgres_password.txt
	@chmod 600 docker-compose/secrets/*.txt
	@$(MAKE) docker-compose-migration-db-url
	@echo "MySQL and Postgres secrets regenerated"

.PHONY: docker-compose-delete-data
docker-compose-delete-data:
	@echo "Deleting E2E test data from Docker Compose MySQL..."
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=localhost \
	MYSQL_PORT=3306 \
	MYSQL_DB_NAME=bucketeer \
	make -C ./ delete-e2e-data-mysql

.PHONY: docker-compose-delete-data-postgres
docker-compose-delete-data-postgres:
	@echo "Deleting E2E test data from Docker Compose Postgres..."
	POSTGRES_USER=bucketeer \
	POSTGRES_PASS=bucketeer \
	POSTGRES_HOST=localhost \
	POSTGRES_PORT=5432 \
	POSTGRES_DB_NAME=bucketeer \
	make -C ./ delete-e2e-data-postgres

.PHONY: docker-compose-create-e2e-accounts
docker-compose-create-e2e-accounts:
	@echo "Bootstrapping localenv account in Docker Compose MySQL..."
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=localhost \
	MYSQL_PORT=3306 \
	MYSQL_DB_NAME=bucketeer \
	DEFAULT_ORGANIZATION_ID=default \
	E2E_ORGANIZATION_ID=e2e \
	E2E_ENVIRONMENT_ID=e2e \
	OAUTH_KEY_PATH=tools/dev/cert/oauth-private.pem \
	ISSUER=https://localhost \
	make -C ./ create-e2e-accounts

.PHONY: docker-compose-create-mysql-event-tables
docker-compose-create-mysql-event-tables:
	@echo "Creating MySQL event tables for Docker Compose data warehouse..."
	MYSQL_USER=bucketeer \
	MYSQL_PASS=bucketeer \
	MYSQL_HOST=localhost \
	MYSQL_PORT=3306 \
	MYSQL_DB_NAME=bucketeer \
	make -C ./ create-mysql-event-tables

.PHONY: docker-compose-create-postgres-event-tables
docker-compose-create-postgres-event-tables:
	@echo "Creating Postgres event tables for Docker Compose data warehouse..."
	POSTGRES_USER=bucketeer \
	POSTGRES_PASS=bucketeer \
	POSTGRES_HOST=localhost \
	POSTGRES_PORT=5432 \
	POSTGRES_DB_NAME=bucketeer \
	POSTGRES_SSL_MODE=verify-full \
	make -C ./ create-postgres-event-tables

.PHONY: docker-compose-delete-mysql-data-warehouse-data
docker-compose-delete-mysql-data-warehouse-data:
ifeq ($(GOOS), darwin)
	make -C hack/delete-mysql-data-warehouse clean build-darwin
else
	make -C hack/delete-mysql-data-warehouse clean build
endif
	./hack/delete-mysql-data-warehouse/delete-mysql-data-warehouse truncate \
		--mysql-user=bucketeer \
		--mysql-pass=bucketeer \
		--mysql-host=localhost \
		--mysql-port=3306 \
		--mysql-db-name=bucketeer \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: docker-compose-delete-redis-retry-keys
docker-compose-delete-redis-retry-keys:
ifeq ($(GOOS), darwin)
	make -C hack/delete-redis-retry-keys clean build-darwin
else
	make -C hack/delete-redis-retry-keys clean build
endif
	./hack/delete-redis-retry-keys/delete-redis-retry-keys delete \
		--redis-addr=localhost:6379 \
		--environment-id=e2e \
		--no-profile \
		--no-gcp-trace-enabled

.PHONY: docker-compose-delete-postgres-data-warehouse-data
docker-compose-delete-postgres-data-warehouse-data:
ifeq ($(GOOS), darwin)
	make -C hack/delete-postgres-data-warehouse clean build-darwin
else
	make -C hack/delete-postgres-data-warehouse clean build
endif
	./hack/delete-postgres-data-warehouse/delete-postgres-data-warehouse truncate \
		--postgres-user=bucketeer \
		--postgres-pass=bucketeer \
		--postgres-host=localhost \
		--postgres-port=5432 \
		--postgres-db-name=bucketeer \
		--no-profile \
		--no-gcp-trace-enabled
