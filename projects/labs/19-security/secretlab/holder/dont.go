//go:build !goexperiment.runtimesecret

package main

func do(f func()) { f() }
