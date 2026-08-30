.PHONY: build run test fmt vet clean tiny cost verify

GO ?= go
BIN := bin

build:
	$(GO) build -o $(BIN)/driverd ./cmd/driverd
	$(GO) build -o $(BIN)/driver  ./cmd/driver

run: build
	$(BIN)/driverd -root .

# A 6k window turns a normal conversation into three or four handoffs, which is
# the whole point: lifecycle events you can watch in one sitting.
tiny: build
	$(BIN)/driverd -root . -window 6000

test:
	$(GO) test ./...

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

cost: build
	$(BIN)/driver cost

verify: build
	$(BIN)/driver verify

clean:
	rm -rf $(BIN)
