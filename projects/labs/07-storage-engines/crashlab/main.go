// Command crashlab enumerates a deliberately small persistence model. File
// contents and directory entries can persist independently until synchronized.
// This is NOT a model of every behavior of a particular kernel or filesystem.
package main

import "fmt"

type state struct {
	written, fileSynced, renamed, dirSynced, ack bool
}

func outcomes(s state) []string {
	names := []bool{false} // false = old inode, true = replacement inode
	if s.renamed {
		names = append(names, true)
	}
	if s.dirSynced {
		names = []bool{true}
	}
	data := []bool{false}
	if s.written {
		data = append(data, true)
	}
	if s.fileSynced {
		data = []bool{true}
	}
	seen := map[string]bool{}
	var out []string
	for _, newName := range names {
		for _, newData := range data {
			value := "old"
			if newName {
				value = "empty"
				if newData {
					value = "new"
				}
			}
			if !seen[value] {
				seen[value] = true
				out = append(out, value)
			}
		}
	}
	return out
}

func protocol(syncFile, syncDir bool) []state {
	s := state{written: true}
	states := []state{s}
	if syncFile {
		s.fileSynced = true
		states = append(states, s)
	}
	s.renamed = true
	states = append(states, s)
	if syncDir {
		s.dirSynced = true
		states = append(states, s)
	}
	s.ack = true
	return append(states, s)
}

func main() {
	for _, p := range []struct {
		name      string
		file, dir bool
	}{{"both syncs", true, true}, {"no file sync", false, true}, {"no directory sync", true, false}} {
		states := protocol(p.file, p.dir)
		bad := 0
		for _, s := range states {
			for _, value := range outcomes(s) {
				if value == "empty" || s.ack && value != "new" {
					bad++
				}
			}
		}
		fmt.Printf("%-18s cut-points=%d invalid-outcomes=%d after-ack=%v\n", p.name, len(states), bad, outcomes(states[len(states)-1]))
	}
}
