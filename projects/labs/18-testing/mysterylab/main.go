// Command mysterylab belongs to the checkpoint of Module 18 and gives away its solution.
//
//	go run ./18-testing/mysterylab    # 30 s
package main

import (
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anishathalye/porcupine"
)

// test returns how often the test failed, the smallest and the largest number of items in the
// messages, and the number of reports by the race detector.
func test(bin string, count int, cpu string, flawed bool) (failed, least, most, races int) {
	cmd := exec.Command(bin, "-test.run", "SendsEverything", "-test.count", fmt.Sprint(count), "-test.cpu", cpu)
	if flawed {
		cmd.Env = append(os.Environ(), "BATCH=flawed")
	}
	out, _ := cmd.CombinedOutput()
	least = 250
	for _, m := range regexp.MustCompile(`(\d+) of 250 items`).FindAllStringSubmatch(string(out), -1) {
		n, _ := strconv.Atoi(m[1])
		failed, least, most = failed+1, min(least, n), max(most, n)
	}
	return failed, least, most, strings.Count(string(out), "DATA RACE")
}

func main() {
	dir, err := os.MkdirTemp("", "mysterylab")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	const pkg = "backend-mastery/labs/18-testing/mysterylab/batch"
	for _, race := range []string{"", "-race"} {
		args := []string{"test", "-c", "-o", dir + "/test" + race}
		if race != "" {
			args = append(args, race)
		}
		if out, err := exec.Command("go", append(args, pkg)...).CombinedOutput(); err != nil {
			log.Fatalf("%v: %s", err, out)
		}
	}
	fmt.Println("1. The test, many times")
	for _, c := range []struct {
		name   string
		race   string
		cpu    string
		n      int
		flawed bool
	}{
		{"as usual", "", "16", 3000, true},
		{"-cpu=1", "", "1", 1000, true},
		{"-race", "-race", "16", 1000, true},
		{"-race -cpu=1", "-race", "1", 1000, true},
		{"-race, repaired", "-race", "16", 1000, false},
	} {
		failed, least, most, races := test(dir+"/test"+c.race, c.n, c.cpu, c.flawed)
		fmt.Printf("   %-18s%5d of %d fail, reports by the race detector: %d", c.name, failed, c.n, races)
		if failed > 0 {
			fmt.Printf(", sent: %d to %d", least, most)
		}
		fmt.Println()
	}

	fmt.Println("\n2. The same question at every moment, with synctest")
	cmd := exec.Command(dir+"/test", "-test.run", "EveryMoment")
	cmd.Env = append(os.Environ(), "BATCH=flawed")
	start := time.Now()
	out, _ := cmd.CombinedOutput()
	took := time.Since(start).Round(time.Millisecond)
	if m := regexp.MustCompile(`called after (.*)`).FindSubmatch(out); m != nil {
		fmt.Printf("   Items are missing if Close is called after %s. Found in %v\n", m[1], took)
	} else {
		fmt.Println("   nothing found")
	}

	histories()
}

type op struct {
	write      bool
	value      int
	start, end float64
}

var register = porcupine.Model{
	Init: func() any { return 0 },
	Step: func(state, input, output any) (bool, any) {
		if in := input.(op); in.write {
			return true, in.value
		}
		return output == state, state
	},
}

func histories() {
	fmt.Println("\n3. The histories of Part D")
	never := math.Inf(1)
	h := []op{
		{true, 1, 0, 2},      // A
		{true, 2, 1, 6},      // B
		{false, 2, 3, 4},     // C
		{false, 1, 4.5, 5.5}, // D
		{false, 2, 7, 8},     // E
	}
	check := func(name string, h []op) {
		var ops []porcupine.Operation
		for i, o := range h {
			end := int64(math.MaxInt64)
			if o.end != never {
				end = int64(o.end * 1000)
			}
			ops = append(ops, porcupine.Operation{ClientId: i, Input: o, Output: o.value, Call: int64(o.start * 1000), Return: end})
		}
		fmt.Printf("   %-36s%v\n", name, porcupine.CheckOperations(register, ops))
	}
	check("as recorded", h)
	for i := range h {
		check("without "+string(rune('A'+i)), slices.Delete(slices.Clone(h), i, i+1))
	}
	open := slices.Clone(h)
	open[1].end = never
	check("B without an answer", open)
	open = slices.Clone(h)
	open[3].start, open[3].end = 2.5, 3.5
	check("D from 2.5 to 3.5", open)
}
