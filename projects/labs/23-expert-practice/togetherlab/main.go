// togetherlab asks a repository's history which files really belong together. What the directories
// say is a plan. What people had to change at the same time is what happened.
//
//	git clone --bare --filter=blob:none https://github.com/etcd-io/etcd /tmp/etcd.git
//	go run ./23-expert-practice/togetherlab -repo /tmp/etcd.git -since 2023-01-01
//
// It only reads. Commits with more than -most files are left out, because "rename everything" says
// nothing about what belongs together.
package main

import (
	"bufio"
	"cmp"
	"flag"
	"fmt"
	"log"
	"os/exec"
	"path"
	"slices"
	"strings"
)

var (
	repo  = flag.String("repo", ".", "directory of a git repository, bare or not")
	since = flag.String("since", "2023-01-01", "first day")
	until = flag.String("until", "", "last day. Empty: until now")
	ext   = flag.String("ext", ".go", "only files that end like this. Empty: all")
	most  = flag.Int("most", 30, "leave out commits with more files than this")
	least = flag.Int("least", 10, "only pairs that changed together at least this often")
	depth = flag.Int("depth", 1, "directories up to this depth count as one part")
	same  = flag.Bool("same", false, "also show pairs from the same part")
	tests = flag.Bool("tests", false, "count test files, too")
	top   = flag.Int("top", 10, "lines per table")
)

type pair struct{ a, b string }

func main() {
	log.SetFlags(0)
	flag.Parse()
	commits, large := history()
	if len(commits) == 0 {
		log.Fatal("no commits with such files since ", *since)
	}

	changes, together, parts := map[string]int{}, map[pair]int{}, map[string]int{}
	single, crossing := 0, 0
	for _, files := range commits {
		in := map[string]bool{}
		for i, a := range files {
			changes[a]++
			in[part(a)] = true
			for _, b := range files[i+1:] {
				together[pair{a, b}]++
			}
		}
		if len(files) == 1 {
			single++
		}
		if len(in) > 1 {
			crossing++
		}
		for p := range in {
			parts[p]++
		}
	}
	n := len(commits)
	fmt.Printf("%d commits, %d larger ones left out. %d%% change a single file\n", n, large, 100*single/n)

	fmt.Println("\nWHERE THE WORK HAPPENS                                         commits")
	files := sorted(changes)
	all, some := 0, 0
	for i, f := range files {
		all += changes[f]
		if i < (len(files)+9)/10 {
			some += changes[f]
		}
		if i < *top {
			fmt.Printf("  %-60s %7d\n", short(f, 60), changes[f])
		}
	}
	fmt.Printf("  %d files have changed. The busiest tenth of them got %d%% of all changes\n", len(files), 100*some/all)

	fmt.Println("\nWHAT CHANGES TOGETHER                                          together  by chance  of the rarer one")
	pairs := make([]pair, 0, len(together))
	for p, k := range together {
		if k >= *least {
			pairs = append(pairs, p)
		}
	}
	share := func(p pair) float64 {
		return float64(together[p]) / float64(min(changes[p.a], changes[p.b]))
	}
	slices.SortFunc(pairs, func(x, y pair) int {
		return cmp.Or(cmp.Compare(share(y), share(x)), cmp.Compare(together[y], together[x]),
			strings.Compare(x.a, y.a), strings.Compare(x.b, y.b))
	})
	shown := 0
	for _, p := range pairs {
		if part(p.a) == part(p.b) && !*same {
			continue // the directories say so already
		}
		chance := float64(changes[p.a]) * float64(changes[p.b]) / float64(n)
		fmt.Printf("  %s\n    + %-58s %8d %10.1f %15.0f%%\n", p.a, short(p.b, 58), together[p], chance, 100*share(p))
		if shown++; shown == *top {
			break
		}
	}
	if shown == 0 {
		fmt.Printf("  no such pair changed together %d times\n", *least)
	}

	fmt.Printf("\nIF EACH PART WERE A SERVICE OF ITS OWN                         commits\n")
	for i, p := range sorted(parts) {
		if i == *top {
			break
		}
		fmt.Printf("  %-60s %7d\n", p, parts[p])
	}
	fmt.Printf("  %d of %d commits (%d%%) would need more than one service\n", crossing, n, 100*crossing/n)
}

// history returns the files of each commit, sorted.
func history() (commits [][]string, large int) {
	args := []string{"-C", *repo, "log", "--no-merges", "--no-renames", "--name-only", "--format=%x00", "--since=" + *since + " 00:00"}
	if *until != "" {
		args = append(args, "--until="+*until+" 23:59")
	}
	cmd := exec.Command("git", args...)
	out, err := cmd.StdoutPipe()
	must(err)
	must(cmd.Start())
	var files []string
	end := func() {
		switch {
		case len(files) > *most:
			large++
		case len(files) > 0:
			slices.Sort(files)
			commits = append(commits, files)
		}
		files = nil
	}
	in := bufio.NewScanner(out)
	for in.Scan() {
		switch f := in.Text(); {
		case f == "\x00":
			end()
		case f != "" && counts(f):
			files = append(files, f)
		}
	}
	end()
	must(in.Err())
	must(cmd.Wait())
	return commits, large
}

func counts(f string) bool {
	made := strings.HasSuffix(f, ".pb.go") || strings.HasSuffix(f, ".pb.gw.go") || strings.Contains(f, "vendor/")
	return strings.HasSuffix(f, *ext) && !made && (*tests || !strings.HasSuffix(f, "_test.go") && !strings.HasPrefix(f, "tests/"))
}

func part(f string) string {
	dirs := strings.Split(path.Dir(f), "/")
	return strings.Join(dirs[:min(*depth, len(dirs))], "/")
}

func sorted(m map[string]int) []string {
	var keys []string
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Or(m[b]-m[a], strings.Compare(a, b)) })
	return keys
}

func short(s string, n int) string {
	if len(s) > n {
		return "…" + s[len(s)-n+1:]
	}
	return s
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
