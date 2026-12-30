//go:build !race

package sluicesim

import "time"

// realLimit is how long a run may take in real time before it counts as an endless loop.
const realLimit = time.Minute
