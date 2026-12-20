# Root tasks for the Go services, the API gateway and the web app.
# Run `make help` to list them.

SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

# The steps of `start` must run in order, even under `make -j`.
.NOTPARALLEL:

MODULE := github.com/benjsicam/react-golang-graphql-microservices

# The shared .proto files, and the Go packages generated from them (gen/proto/<name>pb)
PROTOS := commons.proto user.proto post.proto comment.proto mailer.proto search.proto

# The commands: the gateway and the microservices
COMMANDS := \
	api-gateway \
	microservices/comments-svc \
	microservices/mailer-svc \
	microservices/posts-svc \
	microservices/users-svc

PROTOC_GEN_GO_VERSION ?= v1.36.12
PROTOC_GEN_GO_GRPC_VERSION ?= v1.6.2
GOLANGCI_LINT_VERSION ?= v2.16.0
GOVULNCHECK_VERSION ?= latest
PROTOC_GEN_DOC_IMAGE ?= pseudomuto/protoc-gen-doc
GATEWAY_URL ?= http://localhost:3000
# Where the e2e tests look for the stack's traces (Jaeger, in Docker Compose); empty skips the tracing tests
JAEGER_URL ?= http://localhost:16686

.PHONY: help
help: ## List the available targets
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2}'

.PHONY: tools
tools: ## Install the protoc plugins for Go, golangci-lint and govulncheck (protoc comes from your package manager)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	go install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)

.PHONY: install
install: ## Download the Go modules and install the web app's npm dependencies
	go mod download
	cd web-app && npm ci

.PHONY: proto
proto: ## Generate the gRPC code in gen/proto from the .proto files in _proto
	protoc -I _proto \
		--go_out=gen/proto --go_opt=module=$(MODULE)/gen/proto \
		--go-grpc_out=gen/proto --go-grpc_opt=module=$(MODULE)/gen/proto \
		$(PROTOS)

.PHONY: gqlgen
gqlgen: ## Generate the gateway's GraphQL code from api-gateway/schema.graphql
	cd api-gateway && go tool gqlgen generate

.PHONY: generate
generate: proto gqlgen ## Generate the gRPC and GraphQL code

.PHONY: schema
schema: gqlgen ## After changing api-gateway/schema.graphql: regenerate the gateway's code and the web app's GraphQL types
	cd web-app && npm run codegen

.PHONY: fmt
fmt: ## Format the Go code
	gofmt -w api-gateway internal microservices

.PHONY: lint
lint: ## Vet, lint (.golangci.yml) and check the formatting of the Go code, and lint the web app
	go vet ./...
	go vet -tags e2e ./api-gateway/e2e
	go vet -tags integration ./microservices/search-svc
	@unformatted="$$(gofmt -l api-gateway internal microservices)"; \
		if [ -n "$$unformatted" ]; then echo "Not gofmt-ed:"; echo "$$unformatted"; exit 1; fi
	golangci-lint run ./...
	cd web-app && npm run lint

.PHONY: vuln
vuln: ## Check the Go and the web app's dependencies for known vulnerabilities
	govulncheck ./...
	cd web-app && npm audit --omit=dev --audit-level=high

.PHONY: build
build: ## Compile the gateway and the microservices into bin/, and build the web app
	@mkdir -p bin
	@for cmd in $(COMMANDS); do \
		echo "==> $$cmd"; \
		CGO_ENABLED=0 go build -trimpath -o bin/ "./$$cmd"; \
	done
	cd web-app && npm run build

.PHONY: test
test: ## Run the Go unit tests and the web app's tests
	go test -race ./...
	cd web-app && npm test

.PHONY: test-integration
test-integration: ## Run search-svc against a real OpenSearch at TEST_OPENSEARCH_URL (such as http://localhost:9200)
	@test -n "$(TEST_OPENSEARCH_URL)" || (echo "Set TEST_OPENSEARCH_URL, such as http://localhost:9200" && exit 1)
	TEST_OPENSEARCH_URL=$(TEST_OPENSEARCH_URL) go test -race -tags integration -count=1 ./microservices/search-svc

.PHONY: e2e
e2e: ## Run the end-to-end tests against a running stack at GATEWAY_URL (default http://localhost:3000), and check its traces in Jaeger at JAEGER_URL
	GATEWAY_URL=$(GATEWAY_URL) JAEGER_URL=$(JAEGER_URL) go test -tags e2e -count=1 ./api-gateway/e2e

.PHONY: web-dev
web-dev: ## Run the web app's dev server on http://localhost:5173, with /graphql forwarded to the gateway on :3000
	cd web-app && npm run dev

.PHONY: docker-build
docker-build: ## Build the Docker images
	docker compose build

.PHONY: docker-start
docker-start: ## Start all containers with Docker Compose (the web app on http://localhost:8080)
	docker compose up

.PHONY: docker-teardown
docker-teardown: ## Stop and remove the containers
	docker compose down

.PHONY: start
start: install lint test docker-build docker-start ## Install, lint, test, then run everything in Docker

.PHONY: proto-docs
proto-docs: ## Generate docs/proto/docs.md from the .proto files
	docker run --rm \
		-v "$(CURDIR)/docs/proto:/out" \
		-v "$(CURDIR)/_proto:/protos" \
		$(PROTOC_GEN_DOC_IMAGE) --doc_opt=markdown,docs.md

.PHONY: jwt-secret
jwt-secret: ## Print a random secret for the JWT_*_SECRET variables
	@openssl rand -base64 32
