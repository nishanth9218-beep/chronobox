.PHONY: build test clean

build:
	go build -o bin/chronobox ./cmd/chronobox
	go build -o bin/chronobox-shim ./cmd/chronobox-shim

test:
	go vet ./...
	go test -v ./...

clean:
	rm -rf bin/
