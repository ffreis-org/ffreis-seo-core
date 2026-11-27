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

# No validate-metrics target: the only number this repo published was the score,
# and the score moved to the private advisor with its metric registry. Nothing
# here publishes a metric, so there is nothing for a registry to declare.
ci: fmt-check vet build test cover
