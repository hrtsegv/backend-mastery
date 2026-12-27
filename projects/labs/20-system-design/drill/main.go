// Command drill plays the interviewer in a design interview. It gives you a problem in one sentence,
// answers what you'd have asked, looks at the clock, interrupts you, and at the end it asks how you
// did. You need paper, and somebody who watches you, if you can find one.
//
//	go run ./20-system-design/drill                 # the list of problems
//	go run ./20-system-design/drill -problem 3      # 45 minutes
//	go run ./20-system-design/drill -problem 3 -minutes 45 -fast   # a minute takes half a second, to try it out
package main

import (
	"bufio"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"time"
)

type problem struct {
	title, sentence string
	facts           []string // what the interviewer tells you if you ask
	asks            []string // questions that only fit this problem
	hard            string   // our sentence for the hard part. Yours may be better
	trap            string
}

var problems = []problem{
	{
		"Water meters", "Design the system behind the water meters of a large city.",
		[]string{"2 million meters. Each one reports once per hour, by radio, to 3,000 receivers.", "There's one bill per year. A leak should be noticed within a day.", "A meter lives for 12 years, and its battery too. Nobody changes its software.", "The receivers are offline now and then, for up to a week."},
		[]string{"A receiver has been offline for a week and sends everything at once. What happens?", "A customer says: \"I didn't use that much in March.\" What do you show them?"},
		"A value that's missing mustn't look like a value of zero, and a bill has to be explained years later.",
		"2 million values per hour are 555 per second. One database is bored by that.",
	},
	{
		"Votes in a TV show", "Viewers vote for one of ten candidates during a live show. Design the voting.",
		[]string{"Up to 20 million votes within ten minutes, by app and by phone call.", "One vote per person and show. The app knows accounts, a call only has a number.", "The result is shown two minutes after the end, and a notary watches.", "The show is once a week, and nothing happens on the other six days."},
		[]string{"The notary asks how you know that nobody voted twice. What do you show?", "Three minutes before the end, your counter for the app stops. What do the viewers see?"},
		"The answer has to be right two minutes after the most crowded moment of the week, and you have to be able to prove it.",
		"Counting is easy. Recognizing a second vote, and being ready for a load that you can't practice with, aren't.",
	},
	{
		"Where's the bus?", "Show people on a map where their bus is right now.",
		[]string{"8,000 buses, each sends its position every five seconds.", "300,000 people look at the same time, each at one or two lines.", "Buses lose their connection in tunnels.", "Two years of positions are kept for planning."},
		[]string{"The bus was in a tunnel for four minutes. What does the map show in the meantime?", "It's the first day of snow, and ten times as many people look. What's full first?"},
		"A position is out of date after a few seconds, and an old one that looks new is worse than none.",
		"Most people draw a store for the positions. For the map, nobody needs more than the last one of each bus.",
	},
	{
		"Two people, one crossword", "Two people solve the same crossword on their phones at the same time.",
		[]string{"5 million games per day, half of them with two people.", "Each sees the letters of the other one while they're typed.", "People play in the underground, and go on without a network.", "A game lasts 20 minutes, and some are continued the next day."},
		[]string{"Both write a different letter into the same field at the same time, both offline. What do they see afterwards?", "How do you find out that the two phones show different grids?"},
		"Both may write without asking, and afterwards both have to see the same grid.",
		"It isn't a chat. The state is 200 fields, and for each one there's a simple rule for who wins.",
	},
	{
		"Homework that runs", "Students hand in programs, and the system runs them and says whether they're right.",
		[]string{"500,000 students, most of them on Sunday evening.", "A program runs for one to ten seconds. Some never stop.", "Four programming languages, one of them needs half a gigabyte of memory.", "The result is worth points for the final grade."},
		[]string{"A student writes a program that looks for the solutions on your machine. What does it find?", "It's 23:50 on Sunday, the deadline is midnight, and the queue is 40 minutes long. What do you do?"},
		"You run programs of strangers, and most of them come in the last hour before a deadline.",
		"A queue with workers is the easy half. What the program may see, touch and use up is the other one.",
	},
	{
		"Free parking spaces", "An app shows how many spaces are free in the car parks of a city.",
		[]string{"400 car parks, with barriers that count cars.", "50,000 people look during the rush hour, and nobody at night.", "The counters are wrong by about 1% per day, because some cars squeeze through.", "Drivers decide by this number where they drive."},
		[]string{"The app says 12, the driver arrives, and it's full. Was that a mistake of yours?", "A car park reports nothing since 14:00. What does the app say at 17:00?"},
		"The number is always a little wrong, and people make decisions with it that take twenty minutes.",
		"400 numbers fit on a postcard. Anything with shards is the answer to another question.",
	},
	{
		"Backups for laptops", "A company wants to back up the laptops of all its employees.",
		[]string{"100,000 laptops with 200 GB each. A third of the files are the same everywhere.", "They're online at the office, at home, and in hotels, for a few hours per day.", "The first backup of a laptop has to be finished within two weeks.", "Once a month, somebody needs their whole laptop back. Usually before a meeting."},
		[]string{"Somebody's laptop encrypts all its files, because of an attack. What does your backup do?", "How do you know that a backup can be restored, before somebody needs it?"},
		"Most bytes are already there, and the bad day is the one on which everything has to come back quickly.",
		"20 PB sounds enormous. How much is it if each file is stored only once, and how long does it take over a home connection?",
	},
	{
		"The recall of a part", "A car maker has to find the owners of 4 million cars and tell them to come to a workshop.",
		[]string{"The part was built in between March and September, in six factories.", "Cars are sold on, and the maker often doesn't know the new owner.", "By law, 95% have to be repaired within 18 months, and there has to be proof.", "2,000 workshops can repair 30 cars per week each, and the parts come in batches."},
		[]string{"You write to everybody on Monday. What happens in the workshops on Tuesday?", "How do you know who you haven't reached?"},
		"It takes a year and a half, most of it happens outside of your system, and you have to prove it at the end.",
		"Nothing here is about speed. 4 million rows are small. It's about states, and about who has to act next.",
	},
	{
		"Learning words", "An app for learning a language. People use it on their phone and their tablet, often offline.",
		[]string{"30 million people, 5 million per day, about 100 answers each.", "The app decides which word comes next, by the answers so far.", "Both devices should know what was learned on the other one.", "A series of days in a row is sacred to these people."},
		[]string{"Somebody learned on the plane, on both devices, and lands in another time zone. Is the series still alive?", "You change the rule for \"which word comes next\". What happens with a billion old answers?"},
		"Two devices learn without each other, and nothing that a person has done may get lost.",
		"Don't synchronize the state. Synchronize the answers, and calculate the state from them.",
	},
	{
		"Medicine for a hospital", "Nurses scan a patient and a medicine, and the system says whether that's right.",
		[]string{"One hospital, 900 beds, 6,000 scans per day.", "The answer has to be there within a second, and at three in the morning too.", "Prescriptions change several times per day.", "The network on two of the floors is bad."},
		[]string{"The system is gone for ten minutes. What does the nurse do, and what happens afterwards?", "A prescription was changed 20 seconds ago. Which one does the scanner know?"},
		"An old answer can hurt somebody, and so can no answer.",
		"It's tiny. If your drawing has more than four boxes, ask what each of them does at three in the morning.",
	},
	{
		"Lost bags", "Passengers report lost bags, and airports report bags that nobody has picked up. Bring them together.",
		[]string{"30,000 bags per day in the whole world, at 2,000 airports.", "95% have a readable label. The others have a description: \"black, medium, a red ribbon\".", "Airlines pay for each day of waiting.", "Reports come in twelve languages."},
		[]string{"Your program is 80% sure that it's the right bag. What happens then?", "How do you find out how good your matching is?"},
		"The last five percent have no key that you could join by, and a wrong bag is worse than a late one.",
		"Everybody designs the easy 95%. The money is in the other five.",
	},
	{
		"The lights of a city", "Switch 120,000 street lamps on and off, and notice which ones are broken.",
		[]string{"Each lamp has a small computer that understands four commands.", "They hang in groups of 200 behind a box with a mobile connection.", "If all of them are switched on in the same second, the power network complains.", "Nobody should be able to switch off the lights except the city."},
		[]string{"Your system is gone at sunset. Do the lights go on?", "Somebody steals the key of one box. What can they do with it?"},
		"The street has to be bright even if your system is gone.",
		"The best design puts the decision into the lamp, and only the exceptions into the center.",
	},
}

// Questions for everybody, with the minute (of 45) at which they come. The first one waits until
// you should know the answer.
var always = []struct {
	minute int
	asks   []string
}{
	{8, []string{"What's the hard part here? One sentence, please.", "If you had time for only one part of this, which one would you design?"}},
	{13, []string{"Is one machine enough? Show me the calculation.", "Which of your guesses decides the most? What if it's wrong by a factor of ten?"}},
	{27, []string{"What else have you considered, and why not?", "A colleague says: \"Just take Kafka.\" What do you answer?", "Take away one box. Which one, and what's worse then?"}},
	{38, []string{"Ten times as much. What's full first?", "How would you notice that it doesn't work, before a customer calls?"}},
	{43, []string{"Two minutes left. Why this design? Three sentences.", "Two minutes left. What would you do in the first week, and what never?"}},
}

var rubric = []struct{ question, practice string }{
	{"Did each of your questions change something in the design?", "Chapter 1: before you ask, say what you'd do with each answer."},
	{"Did you say the hard part before you began to draw?", "Read three problems of this list, and write only that sentence."},
	{"Did you calculate, and did a number decide something?", "Chapter 2: CPU time per operation. Do ten calculations in a row."},
	{"Could you say for every box what would take it away?", "Take an old drawing, and write the sentence for each box."},
	{"Did you say what is never lost, and what may be old?", "Chapter 1, step 8: one promise for each operation."},
	{"Did you name failures before you were asked?", "Five failures for each of the last three designs, in ten minutes."},
	{"Did you still have two minutes at the end?", "Repeat this problem with -minutes 30."},
	{"Could somebody who only listened have drawn it?", "Record yourself, and listen to it a day later."},
}

func main() {
	number := flag.Int("problem", 0, "which one")
	minutes := flag.Int("minutes", 45, "how long")
	fast := flag.Bool("fast", false, "a minute takes half a second")
	flag.Parse()
	if *number < 1 || *number > len(problems) {
		fmt.Println("None of these is solved in the book. Choose one with -problem:")
		for i, p := range problems {
			fmt.Printf("  %2d  %s\n", i+1, p.title)
		}
		return
	}
	p := problems[*number-1]
	in := bufio.NewReader(os.Stdin)
	minute := time.Minute
	if *fast {
		minute = time.Second / 2
	}

	fmt.Printf("\n%s\n\nYou have %d minutes, and they begin now. Write down the questions that you'd ask me, at most six,\nand what you'd do with each answer. Then press Enter.\n", p.sentence, *minutes)
	begin := time.Now()
	in.ReadString('\n')
	fmt.Println("\nThis is what I'd have told you:")
	for _, f := range p.facts {
		fmt.Println("  -", f)
	}
	fmt.Println("Everything else is up to you. Say it aloud, and write it down.")

	type interruption struct {
		at   time.Duration
		text string
	}
	at := func(m float64) time.Duration { return time.Duration(m * float64(minute) * float64(*minutes) / 45) }
	var plan []interruption
	for _, a := range always {
		plan = append(plan, interruption{at(float64(a.minute)), a.asks[rand.IntN(len(a.asks))]})
	}
	plan = append(plan, interruption{at(19 + 3*rand.Float64()), p.asks[0]}, interruption{at(31 + 3*rand.Float64()), p.asks[1]})
	slices.SortFunc(plan, func(a, b interruption) int { return int(a.at - b.at) })
	for _, i := range plan {
		time.Sleep(time.Until(begin.Add(i.at)))
		fmt.Printf("\a\n[minute %d] %s\n", int(i.at/minute), i.text)
	}
	time.Sleep(time.Until(begin.Add(at(45))))
	fmt.Printf("\a\n[minute %d] Thank you, that's the time.\n", *minutes)

	fmt.Printf("\nOur sentence for the hard part:\n  %s\nThe trap:\n  %s\n", p.hard, p.trap)
	fmt.Println("\nNow be honest: 0 is no, 1 is half, 2 is yes.")
	sum, weakest := 0, map[int][]string{}
	for i, r := range rubric {
		fmt.Printf("  %s ", r.question)
		line, err := in.ReadString('\n')
		if err != nil {
			fmt.Println("(no answer)")
			return
		}
		points := 0
		switch strings.TrimSpace(line) {
		case "2":
			points = 2
		case "1":
			points = 1
		}
		sum += points
		weakest[points] = append(weakest[points], rubric[i].practice)
	}
	fmt.Printf("\n%d of %d. Write it down with the date.\n", sum, 2*len(rubric))
	for points := range 2 {
		if w := weakest[points]; len(w) > 0 {
			fmt.Printf("Practice next: %s\n", w[0])
			return
		}
	}
	fmt.Println("Practice next: a problem that you don't like.")
}
