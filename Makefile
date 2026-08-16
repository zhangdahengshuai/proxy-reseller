.PHONY: build test web clean

web:
	cd web && npm ci && npm run build

build: web
	go build -o server ./cmd/server

test:
	go test ./...

clean:
	rm -f server
