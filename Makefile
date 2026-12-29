.PHONY: build build-all test
VERSION ?= dev

build:
	go run ./scripts/build.go --version $(VERSION)

build-all:
	go run ./scripts/build.go --all --version $(VERSION)

test:
	go test ./...
	go vet ./...
