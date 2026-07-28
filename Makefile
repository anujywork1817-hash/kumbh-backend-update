APP=kumbh-api
MAIN=./cmd/api

.PHONY: run build test docker-up docker-down migrate lint

## Run locally (needs .env and running postgres)
run:
	go run $(MAIN)

## Build binary
build:
	go build -ldflags="-w -s" -o $(APP) $(MAIN)

## Run tests
test:
	go test ./... -v -cover

## Start full stack with Docker Compose
docker-up:
	docker-compose up --build -d

## Stop Docker stack
docker-down:
	docker-compose down

## Run DB migration manually
migrate:
	psql -h localhost -U postgres -d kumbh_capsule -f migrations/001_init.sql

## Tidy dependencies
tidy:
	go mod tidy

## Lint
lint:
	golangci-lint run ./...
