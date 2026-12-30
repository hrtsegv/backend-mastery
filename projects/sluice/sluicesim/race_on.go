//go:build race

package sluicesim

import "time"

// The race detector makes a run ten times slower or more.
const realLimit = 15 * time.Minute
