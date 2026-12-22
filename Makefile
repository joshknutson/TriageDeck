.PHONY: build run demo wizard test test-ada e2e tidy clean

BINARY := triagedeck

build:
	go build -o bin/$(BINARY) ./cmd/triagedeck

run:
	go run ./cmd/triagedeck

demo:
	go run ./cmd/triagedeck --demo

wizard:
	go run ./cmd/triagedeck --wizard

test:
	go test -v ./...

test-ada:
	cd e2e && npm run test:ada

e2e:
	cd e2e && npm test

tidy:
	go mod tidy

clean:
	rm -rf bin/ triagedeck.db triagedeck.db-shm triagedeck.db-wal
