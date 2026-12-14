# Build, test and check Ortel. Run `just` to see the recipes.
default:
    @just --list

build:
    go build -o ortel ./cmd/ortel

test:
    go test ./...

# What CI runs
check:
    test -z "$(gofmt -l .)" || (gofmt -l . && false)
    go vet ./...
    go test ./...
    go build ./cmd/ortel
    node --check viewer/app.js

fmt:
    gofmt -w .
