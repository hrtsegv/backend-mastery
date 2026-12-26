// Command v2 reads one JSON document with encoding/json/v2, if this toolchain has it.
// parselab builds it with GOEXPERIMENT=jsonv2.
package main

import (
	"fmt"
	"os"
)

func main() { fmt.Print(parse([]byte(os.Args[1]))) }
