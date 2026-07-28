BINARY := wtsweep

.PHONY: build install test vet fmt clean

build:
	go build -o $(BINARY) .

# Installs to $(go env GOBIN) or $(go env GOPATH)/bin - put that on your PATH.
install:
	go install .

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

clean:
	rm -f $(BINARY)
