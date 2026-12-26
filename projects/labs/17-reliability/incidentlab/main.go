// Incidentlab is a game: something is broken, the clock is running, and each action takes time.
// All durations and probabilities are assumptions. Without -play, three strategies play 20,000
// times each.
//
//	go run ./17-reliability/incidentlab -play
//	go run ./17-reliability/incidentlab
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
)

type cause int

const (
	deploy cause = iota
	setting
	zone
	overload
)

var causes = []struct {
	name  string
	share float64
	truth string
}{
	{"deploy", .40, "the last deployment has a bug that only shows under load"},
	{"setting", .30, "somebody changed a setting, and it isn't a deployment"},
	{"zone", .15, "the network in one zone loses packets"},
	{"overload", .15, "a short peak has started a loop of retries, and the peak is long gone"},
}

type action struct {
	key, text string
	minutes   float64
}

var actions = []action{
	{"look", "look at the dashboards: errors by version, by zone, length of the queues", 4},
	{"changes", "list everything that was changed in the last 3 hours", 3},
	{"back", "roll back the last deployment", 7},
	{"flag", "undo the last change of a setting", 3},
	{"move", "take the traffic out of the zone that looks worst", 5},
	{"shed", "refuse half of the traffic at the edge", 3},
	{"restart", "restart all instances", 6},
	{"understand", "read logs and code until the cause is clear", 0},
	{"call", "call a second person", 2},
	{"tell", "tell the customers and your boss what you know", 3},
}

type incident struct {
	rng      *rand.Rand
	cause    cause
	innocent bool // there was a change that has nothing to do with it
	share    float64

	free   []float64 // when each person has time again
	now    float64
	damage float64 // share of the users x minutes
	shed   bool
	told   bool
	known  bool
	over   bool
	say    func(string)
}

func begin(rng *rand.Rand, say func(string)) *incident {
	x := &incident{rng: rng, free: []float64{0}, share: .3 + .5*rng.Float64(), innocent: rng.Float64() < .5, say: say}
	p := rng.Float64()
	for c, v := range causes {
		if p -= v.share; p < 0 {
			x.cause = cause(c)
			break
		}
	}
	return x
}

// do lets the person who is free first carry out an action, and tells what came of it.
func (x *incident) do(key string) bool {
	i := slices.IndexFunc(actions, func(a action) bool { return a.key == key })
	if i < 0 {
		return false
	}
	who := 0
	for p := range x.free {
		if x.free[p] < x.free[who] {
			who = p
		}
	}
	from := max(x.free[who], 0)
	took := actions[i].minutes
	if key == "understand" {
		took = 40 * math.Exp(x.rng.NormFloat64()*.6)
	}
	if !x.told && from > 20 { // everybody asks what's going on, and you answer each one
		took *= 1.3
	}
	end := from + took
	x.free[who] = end
	if end > x.now {
		left := 1.
		if x.shed {
			left = .6 // half of the users are refused, and the others are served better
		}
		x.damage += (end - x.now) * x.share * left
		x.now = end
	}
	solved := false
	switch key {
	case "look":
		switch {
		case x.rng.Float64() < .4:
			x.say("Many things are red. Nothing stands out.")
		case x.cause == deploy:
			x.say("The errors come from the newest version only.")
		case x.cause == zone:
			x.say("Zone 2 has five times as many errors as the others.")
		case x.cause == overload:
			x.say("Every instance has a long queue. Requests per user: 3.")
		default:
			x.say("All zones and all versions are affected in the same way. The queues are short.")
		}
	case "changes":
		switch {
		case x.cause == deploy:
			x.say("A deployment, 14 minutes before the first error.")
		case x.cause == setting:
			x.say("A setting was changed, 4 minutes before the first error.")
		case x.innocent:
			x.say("A deployment, 70 minutes before the first error.")
		default:
			x.say("Nothing.")
		}
	case "back":
		solved = x.cause == deploy
	case "flag":
		solved = x.cause == setting
	case "move":
		solved = x.cause == zone
	case "shed":
		x.shed = true
		x.say("Half of the users see \"please try again later\". The others notice less.")
	case "restart":
		solved = x.cause == overload && x.shed
	case "understand":
		x.known = true
		x.say("Now you know: " + causes[x.cause].truth + ".")
	case "call":
		if len(x.free) < 3 {
			x.free = append(x.free, end+8)
			x.say("Somebody will be there in 8 minutes.")
		}
	case "tell":
		x.told = true
		x.say("Fewer people call you.")
	}
	if solved {
		x.over = true
		x.say("The errors stop.")
	} else if slices.Contains([]string{"back", "flag", "move", "restart"}, key) {
		x.say("No change.")
	}
	return true
}

// repair is what you do when you know the cause.
func (x *incident) repair() {
	switch x.cause {
	case deploy:
		x.do("back")
	case setting:
		x.do("flag")
	case zone:
		x.do("move")
	case overload:
		if !x.shed {
			x.do("shed")
		}
		x.do("restart")
	}
}

func understandFirst(x *incident) {
	x.do("understand")
	x.repair()
}

// undoFirst tries the quick ways back, the most probable ones first, without knowing the cause.
func undoFirst(x *incident) {
	var changes, look string
	say := x.say
	x.say = func(s string) { changes = s; say(s) }
	x.do("changes")
	x.say = func(s string) { look = s; say(s) }
	switch {
	case strings.HasPrefix(changes, "A deployment"):
		x.do("back")
	case strings.HasPrefix(changes, "A setting"):
		x.do("flag")
	}
	if x.over {
		return
	}
	x.do("look")
	switch {
	case strings.HasPrefix(look, "Zone"):
		x.do("move")
	case strings.HasPrefix(look, "Every instance"):
		if !x.shed {
			x.do("shed")
		}
		x.do("restart")
	}
	x.say = say
	if !x.over {
		x.do("understand")
		x.repair()
	}
}

func together(x *incident) {
	x.do("shed")
	x.do("call")
	x.do("tell")
	undoFirst(x)
}

func play() {
	x := begin(rand.New(rand.NewPCG(rand.Uint64(), 1)), func(s string) { fmt.Println("      ->", s) })
	fmt.Printf("It's 14:07. %.0f%% of the requests fail. You're on call. What do you do?\n\n", 100*x.share)
	in := bufio.NewScanner(os.Stdin)
	for !x.over {
		for _, a := range actions {
			took := fmt.Sprintf("%.0f min", a.minutes)
			if a.minutes == 0 {
				took = "10 to 150 min"
			}
			fmt.Printf("   %-11s %s (%s)\n", a.key, a.text, took)
		}
		fmt.Printf("minute %.0f > ", x.now)
		if !in.Scan() {
			return
		}
		if !x.do(strings.TrimSpace(in.Text())) {
			fmt.Println("      -> That isn't on the list.")
		}
		fmt.Println()
	}
	fmt.Printf("Over after %.0f minutes. Damage: as if everybody had been without service for %.0f minutes.\nThe cause: %s.\n", x.now, x.damage, causes[x.cause].truth)
	fmt.Println("Now write the postmortem: what would have saved you the most minutes?")
}

func main() {
	interactive := flag.Bool("play", false, "play it yourself")
	flag.Parse()
	if *interactive {
		play()
		return
	}
	const n = 20_000
	fmt.Println("70% of the incidents are caused by a change of your own (deployment 40%, setting 30%)")
	fmt.Printf("\n%-54s %9s %9s %9s %14s\n", "", "median", "p90", "damage", "cause known")
	for _, s := range []struct {
		name string
		run  func(*incident)
	}{
		{"understand first, then repair", understandFirst},
		{"undo first: last changes, then what the dashboard says", undoFirst},
		{"the same, after: shed load, call somebody, tell people", together},
	} {
		rng := rand.New(rand.NewPCG(17, 12))
		var took []float64
		damage, known := 0., 0
		for range n {
			x := begin(rng, func(string) {})
			s.run(x)
			took = append(took, x.now)
			damage += x.damage
			if x.known {
				known++
			}
		}
		slices.Sort(took)
		fmt.Printf("%-54s %5.0f min %5.0f min %5.0f min %13.0f%%\n", s.name, took[n/2], took[n*9/10], damage/n, 100*float64(known)/n)
	}
	fmt.Println("\nDamage: minutes x share of the users. \"Cause known\": at the moment when the errors stopped")
}
