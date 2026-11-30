BINARY_NAME=qingzhou-dock
BUILD_DIR=bin

.PHONY: all web build test clean dev-backend dev-web

all: build

web:
	cd web && npm install && npm run build

build: web
	mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/server

build-backend:
	mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BUILD_DIR)/$(BINARY_NAME) ./cmd/server

test:
	go test -v ./...

dev-backend:
	go run ./cmd/server

dev-web:
	cd web && npm run dev

clean:
	rm -rf $(BUILD_DIR) web/dist
