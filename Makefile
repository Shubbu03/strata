.PHONY: build test race vet fmt lint bench check clean

build:
	go build -o bin/ ./cmd/...

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -s -w .

lint:
	golangci-lint run

bench:
	go test -run '^$$' -bench . -benchmem ./...

check: vet race

clean:
	rm -rf bin
