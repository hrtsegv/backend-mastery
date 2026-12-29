// asklab draws interview questions from the sections "Interview perspective"
// of this book. The same seed gives the same questions.
//
//	go run ./23-expert-practice/asklab -n 5 -seed 1
//	go run ./23-expert-practice/asklab -module 08 -n 3 -seed 7
package main

import (
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var quoted = regexp.MustCompile(`["“]([A-Z][^"“”]{15,220}\?)["”]`)

func main() {
	docs := flag.String("docs", "../../docs", "the directory of the book")
	module := flag.String("module", "", "only this module, for example 08")
	n := flag.Int("n", 5, "how many")
	seed := flag.Uint64("seed", 1, "another seed, other questions")
	flag.Parse()

	files, err := filepath.Glob(filepath.Join(*docs, *module+"*", "[0-9]*.md"))
	if err != nil {
		log.Fatal(err)
	}
	type item struct{ question, file string }
	var all []item
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			log.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(b), "\n## Interview perspective")
		if !ok {
			continue
		}
		section, _, _ := strings.Cut(rest, "\n## ")
		name, _ := filepath.Rel(*docs, f)
		for _, m := range quoted.FindAllStringSubmatch(section, -1) {
			all = append(all, item{m[1], name})
		}
	}
	fmt.Printf("%d questions found\n\n", len(all))
	rng := rand.New(rand.NewPCG(*seed, 23))
	rng.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	for i, it := range all[:min(*n, len(all))] {
		fmt.Printf("%d. %s\n   afterwards: docs/%s\n", i+1, it.question, it.file)
	}
}
