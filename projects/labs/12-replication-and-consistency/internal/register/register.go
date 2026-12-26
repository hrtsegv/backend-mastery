// Package register is the model of a key-value store for the checker Porcupine:
// a write replaces the value of a key, and a read returns the last one.
package register

import (
	"fmt"
	"math"

	"github.com/anishathalye/porcupine"
)

// Input is what the client asked for. The output of a read is the value, an int.
type Input struct {
	Write bool
	Key   int
	Value int
}

// Never is the return time of an operation whose answer never arrived.
const Never = math.MaxInt64

// Model checks every key separately, because keys don't influence each other.
var Model = porcupine.Model{
	Partition: func(ops []porcupine.Operation) (parts [][]porcupine.Operation) {
		byKey := map[int]int{}
		for _, o := range ops {
			k := o.Input.(Input).Key
			i, seen := byKey[k]
			if !seen {
				i = len(parts)
				byKey[k], parts = i, append(parts, nil)
			}
			parts[i] = append(parts[i], o)
		}
		return parts
	},
	Init: func() any { return 0 },
	Step: func(state, input, output any) (bool, any) {
		in := input.(Input)
		if in.Write {
			return true, in.Value
		}
		return output.(int) == state.(int), state
	},
	DescribeOperation: func(input, output any) string {
		in := input.(Input)
		if in.Write {
			return fmt.Sprintf("write %d", in.Value)
		}
		return fmt.Sprintf("read %v", output)
	},
}

// Write and Read build operations. Times can have any unit.
func Write(client, key, value int, call, ret int64) porcupine.Operation {
	return porcupine.Operation{ClientId: client, Input: Input{true, key, value}, Call: call, Output: 0, Return: ret}
}

func Read(client, key, value int, call, ret int64) porcupine.Operation {
	return porcupine.Operation{ClientId: client, Input: Input{false, key, 0}, Call: call, Output: value, Return: ret}
}
