.PHONY: build build-linux build-linux-arm64 test run clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o steamauto ./cmd/steamauto

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/steamauto-linux-amd64 ./cmd/steamauto

build-linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/steamauto-linux-arm64 ./cmd/steamauto

test:
	go test -v ./...

run:
	go run ./cmd/steamauto

clean:
	rm -rf steamauto dist/

.PHONY: dev dev-link sync sync-check
dev: build
	./steamauto --listen 127.0.0.1:8443 --public-ip 127.0.0.1 --data-dir ./data/dev

dev-link:
	./steamauto auth-link --data-dir ./data/dev --note "Local development"

sync-check:
	python3 scripts/sync.py --check

sync:
	python3 scripts/sync.py
