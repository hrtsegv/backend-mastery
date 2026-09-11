// Package labcheck exists to verify the lab: it has a benchmark, a profile,
// and a comparison. The code under test is deliberately trivial.
package labcheck

import (
	"fmt"
	"strconv"
)

// FormatSprintf formats an ID the obvious way.
func FormatSprintf(id int64) string {
	return fmt.Sprintf("order-%d", id)
}

// FormatConcat formats an ID without fmt's reflection-based machinery.
func FormatConcat(id int64) string {
	return "order-" + strconv.FormatInt(id, 10)
}
