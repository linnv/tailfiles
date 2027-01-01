GOPROXY := https://goproxy.cn
BIN ?= bin/tailfiles

.PHONY: all fmt vet test build check clean

all: check build

fmt:
	GOPROXY=$(GOPROXY) go fmt ./...

vet:
	GOPROXY=$(GOPROXY) go vet ./...

test:
	GOPROXY=$(GOPROXY) go test ./...

build:
	mkdir -p $(dir $(BIN))
	GOPROXY=$(GOPROXY) CGO_ENABLED=0 go build -trimpath -o $(BIN) .

check: fmt vet test

clean:
	rm -rf bin
