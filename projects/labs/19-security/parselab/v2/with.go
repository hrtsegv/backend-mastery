//go:build goexperiment.jsonv2

package main

import (
	"encoding/json/v2"
	"fmt"
)

func parse(b []byte) string {
	var m struct {
		Role   string `json:"role"`
		Amount int64  `json:"amount"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return "error"
	}
	return fmt.Sprintf("%s %d", m.Role, m.Amount)
}
