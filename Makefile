.PHONY: build test vet clean

build:
	go build -o bromeliad .

test: vet
	go test -race -timeout 5m ./...

vet:
	go vet ./...

clean:
	rm -f bromeliad bromeliad-linux-arm64 bromeliad-linux-amd64
