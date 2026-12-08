# Local checks. CI runs the same tests without the coverage floor.

COVER_MIN ?= 85

.PHONY: test e2e cover

test:
	go vet ./...
	go test ./...

e2e:
	go test -tags e2e -count=1 ./e2e/

# Unit and live tests together, measured against the library package.
# Needs a running Docker daemon. Fails below COVER_MIN percent.
cover:
	go test -tags e2e -count=1 -timeout 25m \
		-coverpkg=github.com/aptstacks/containerkit \
		-coverprofile=coverage.out . ./e2e/
	@total=$$(go tool cover -func=coverage.out | tail -1 | awk '{print substr($$3, 1, length($$3)-1)}'); \
	echo "coverage: $$total% (minimum $(COVER_MIN)%)"; \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { exit (t < m) }' || { echo "coverage below $(COVER_MIN)%"; exit 1; }
