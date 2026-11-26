.DEFAULT_GOAL := ci

.PHONY: ci fmt fmt-check vet test cover build validate-metrics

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

# This repo publishes a number (seo_score), so the metric registry is a gate
# rather than documentation. The validator is vendored beside the schema because
# it is dependency-free for exactly that purpose; metrics/SOURCE_COMMIT records
# the upstream ref and that it is currently a branch, not a tag.
validate-metrics:
	python3 metrics/validate-metric-registry.py \
	  --schema metrics/metric-registry.schema.json metrics/metrics.json

ci: fmt-check vet build test cover validate-metrics
