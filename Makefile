# Variables
DOCKER_COMPOSE = docker compose
# Deployment mode = compose profile: "monolith" (default, single fihub process) or "microservices"
# (make prod MODE=microservices). Other profiles: "infra" (databases only), "dev" (publishes PostgreSQL on 127.0.0.1).
MODE ?= monolith
COMPOSE = $(DOCKER_COMPOSE) --profile $(MODE)
# Development images (Air hot reload) and source mount
DEV_ENV = FIHUB_BUILD_TARGET=development FIHUB_SRC_MOUNT=./:/app
DEV_COMPOSE = $(DEV_ENV) $(DOCKER_COMPOSE) --profile $(MODE) --profile dev

# Local build output
BIN_DIR = bin
SERVICES = api auth broker health portfolio pricing security sync transaction user

# Common commands
UP = up
BUILD = build
DETACHED = -d
BUILD_FLAG = --build

# Swagger variables
SWAGGER_FILE = docs/swagger.yaml
SWAGGER_UI_PORT = 80
SWAG_VERSION = v1.16.4
GO_IMAGE = golang:1.27
OPENAPI_GENERATOR_IMAGE = openapitools/openapi-generator-cli:v7.11.0
# Generated Angular client goes straight into the UI repository
UI_API_DIR ?= ../fihub-ui/src/app/core/api

# Build services
build:
	$(COMPOSE) $(BUILD)

build-plain:
	$(COMPOSE) $(BUILD) --progress=plain

# Run Docker only for databases
db:
	$(DOCKER_COMPOSE) --profile infra up $(DETACHED)

# Run Docker for production
prod:
	$(COMPOSE) $(UP)

prod-d:
	$(COMPOSE) $(UP) $(DETACHED)

prod-b:
	$(COMPOSE) $(UP) $(BUILD_FLAG)

prod-bd:
	$(COMPOSE) $(UP) $(BUILD_FLAG) $(DETACHED)

# Run Docker for development
dev:
	$(DEV_COMPOSE) $(UP)

dev-d:
	$(DEV_COMPOSE) $(UP) $(DETACHED)

dev-b:
	$(DEV_COMPOSE) $(UP) $(BUILD_FLAG)

dev-bd:
	$(DEV_COMPOSE) $(UP) $(BUILD_FLAG) $(DETACHED)

# Run Docker in monolith mode (API + every gRPC service in one process)
monolith:
	$(DOCKER_COMPOSE) --profile monolith $(UP)

monolith-bd:
	$(DOCKER_COMPOSE) --profile monolith $(UP) $(BUILD_FLAG) $(DETACHED)

# Build and run the monolith locally (databases from "make db", config/fihub-monolith.toml)
build-monolith:
	go build -o $(BIN_DIR)/fihub ./cmd/fihub

# Build every binary (monolith and microservices) into bin/
build-all: build-monolith
	@for s in $(SERVICES); do go build -o $(BIN_DIR)/$$s ./cmd/$$s || exit 1; done

# Remove the build and test artifacts
clean:
	rm -rf $(BIN_DIR) tmp
	find . -name '*.exe' -not -path './.git/*' -delete
	rm -f coverage.out

run-monolith:
	go run ./cmd/fihub

# Mock commands
mocks:
	go generate ./proto/mockgen.go
	go generate ./cmd/api/app/handlers/mockgen.go
	go generate ./cmd/user/app/repositories/mockgen.go
	go generate ./cmd/security/app/repositories/mockgen.go
	go generate ./cmd/transaction/app/repositories/mockgen.go
	go generate ./cmd/broker/app/repositories/mockgen.go
	go generate ./internal/security/mockgen.go
	go generate ./internal/audit/mockgen.go
	go generate ./internal/notifications/mockgen.go
	go generate ./cmd/auth/app/repositories/mockgen.go

# Proto commands
proto-gen:
	protoc proto/*.proto --proto_path=proto --go_out=gen/go --go-grpc_out=gen/go

# Swagger commands
swagger: swagger-init swagger-ui swagger-gen

swagger-init:
	docker run --rm -e GOTOOLCHAIN=auto -v `pwd`:/code -v fihub-gomod:/go/pkg/mod -w /code $(GO_IMAGE) \
		sh -c "go install github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION) && swag init -d cmd/api,internal -ot yaml"

swagger-ui:
	docker run --rm -d -p $(SWAGGER_UI_PORT):8080 -e SWAGGER_JSON=/tmp/swagger.yaml -v `pwd`/docs:/tmp swaggerapi/swagger-ui
	@echo "Swagger UI is available at http://localhost:$(SWAGGER_UI_PORT)"

swagger-gen:
	docker run --rm -v `pwd`/docs:/local/docs -v `cd $(UI_API_DIR) && pwd`:/local/out $(OPENAPI_GENERATOR_IMAGE) \
		generate -i /local/docs/swagger.yaml -g typescript-angular -o /local/out

# Help command to display usage
help:
	@echo "Usage: (MODE=monolith by default, MODE=microservices for one container per service; MODE is the compose profile)"
	@echo "  make build               \- Build all Docker services"
	@echo "  make build-plain         \- Build all Docker services with plain progress"
	@echo "  make db         	      \- Run Docker only database services"
	@echo "  make prod                \- Run Docker in production mode"
	@echo "  make prod-d              \- Run Docker in production mode detached"
	@echo "  make prod-b              \- Run Docker in production mode with build"
	@echo "  make prod-bd             \- Run Docker in production mode with build and detached"
	@echo "  make dev                 \- Run Docker in development mode"
	@echo "  make dev-d               \- Run Docker in development mode detached"
	@echo "  make dev-b               \- Run Docker in development mode with build"
	@echo "  make dev-bd              \- Run Docker in development mode with build and detached"
	@echo "  make monolith            \- Run Docker in monolith mode (single fihub process)"
	@echo "  make monolith-bd         \- Run Docker in monolith mode with build and detached"
	@echo "  make build-monolith      \- Build the monolith binary into bin/fihub"
	@echo "  make build-all           \- Build every binary into bin/"
	@echo "  make clean               \- Remove bin/, tmp/, *.exe and coverage.out"
	@echo "  make run-monolith        \- Run the monolith locally (go run)"
	@echo "  make mocks           	  \- Generate mocks for the project"
	@echo "  make proto-gen           \- Generate Go code from proto files"
	@echo "  make swagger             \- Generate and serve Swagger documentation"
	@echo "  make swagger-init        \- Generate docs/swagger.yaml (swag, in Docker)"
	@echo "  make swagger-ui          \- Serve Swagger UI"
	@echo "  make swagger-gen         \- Generate the Angular client into $(UI_API_DIR) (Docker)"
