// Package services holds the Go side of the platform. `go generate` rebuilds the gRPC client
// from the contract shared with the Rust engine; buf compiles the proto, so no protoc is needed.
package services

//go:generate go run github.com/bufbuild/buf/cmd/buf@v1.76.0 generate ../proto --template ../proto/buf.gen.yaml
