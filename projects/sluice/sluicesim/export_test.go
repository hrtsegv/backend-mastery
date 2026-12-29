package sluicesim

import "os/exec"

// What the tests with real processes need. They're in another package, because sluicereal imports
// this one.

type RealClient = client

var DialReal = dialReference

type RealOptions = serverOptions

func RealCommand(o RealOptions) *exec.Cmd { return o.command() }

func PlantedErrors() (names []string) {
	for _, x := range planted {
		names = append(names, x.name)
	}
	return names
}
