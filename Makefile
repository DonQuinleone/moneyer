.PHONY: run build test image

run:
	go generate ./web
	go run ./cmd/moneyer

build:
	go generate ./web
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o moneyer ./cmd/moneyer

test:
	go generate ./web
	go vet ./...
	go test ./...

image:
	docker buildx build --load -t moneyer .
