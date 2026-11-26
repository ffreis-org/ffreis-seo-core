.DEFAULT_GOAL := ci

.PHONY: ci fmt fmt-check vet test cover build

fmt:
	gofmt -w ./cmd ./pkg

fmt-check:
	@out="$$(gofmt -l ./cmd ./pkg)"; \
	if [ -n "$$out" ]; then echo "unformatted:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

test:
	go test -race -shuffle=on ./...

cover:
	go test -cover ./...

build:
	go build ./...

ci: fmt-check vet build test cover
