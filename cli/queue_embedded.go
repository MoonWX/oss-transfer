//go:build bundledqueue

package main

import "embed"

// The package builder stages only distribution files, never user configuration.
//
//go:embed queue
var embeddedQueue embed.FS

func init() {
	queueFiles = embeddedQueue
}
