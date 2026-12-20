//go:build !linux

package main

// The rollout helper is a Linux-only release artifact. This stub keeps the
// repository's cross-platform development test suite buildable.
func main() {}
