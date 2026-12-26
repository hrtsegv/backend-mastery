//go:build goexperiment.runtimesecret

package main

import "runtime/secret"

func do(f func()) { secret.Do(f) }
