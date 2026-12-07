-include .env
export

.PHONY: generate migrate migrate-up migrate-down migrate-status run test test-integration lint build

build:
	go build -o bin/tripgo ./cmd/service

run:
	go run ./cmd/service

test:
	go test -race -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

test-integration:
	go test -race -tags=integration -count=1 ./internal/repository/... ./internal/worker/positions ./internal/consumer/tripcommands

lint:
	go tool golangci-lint run --config golangci.yml

generate:
	mkdir -p bin internal/generated
	go build -o bin/protoc-gen-go google.golang.org/protobuf/cmd/protoc-gen-go
	go build -o bin/protoc-gen-go-grpc google.golang.org/grpc/cmd/protoc-gen-go-grpc
	PATH="$(CURDIR)/bin:$$PATH" protoc -I contracts/proto \
		--go_out=internal/generated --go_opt=paths=source_relative \
		--go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
		--go_opt=Mpush/v1/push.proto=github.com/olgapark/avito-labs/internal/generated/push/v1 \
		--go-grpc_opt=Mpush/v1/push.proto=github.com/olgapark/avito-labs/internal/generated/push/v1 \
		contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
	go tool oapi-codegen -generate types,chi-server -package api -o internal/generated/api.gen.go api/trip-service.openapi.yaml
	go generate ./internal/...

migrate: migrate-up

migrate-up:
	go tool goose -dir migrations postgres "$$DATABASE_URL" up

migrate-down:
	go tool goose -dir migrations postgres "$$DATABASE_URL" down

migrate-status:
	go tool goose -dir migrations postgres "$$DATABASE_URL" status
