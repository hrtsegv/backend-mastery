//go:build !goexperiment.jsonv2

package main

func parse([]byte) string { return "-" }
