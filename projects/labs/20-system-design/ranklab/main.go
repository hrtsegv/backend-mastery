// Command ranklab searches this book. It asks 60 questions whose right answers were written down
// before, and compares seven ways to put the results in order. Then it measures what an index costs, and
// what happens if permissions are checked after searching.
//
//	go run ./20-system-design/ranklab         # 3 s
//	go run ./20-system-design/ranklab -pg     # also asks PostgreSQL, needs Docker, 7 s
//	go run ./20-system-design/ranklab -show   # which chapters come first for each question
package main

import (
	"cmp"
	"context"
	_ "embed"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const (
	k1 = 1.2  // how soon more of the same word stops to help
	b  = 0.75 // how much a long text is punished
)

//go:embed questions.txt
var questionFile string

//go:embed synonyms.txt
var synonymFile string

type doc struct {
	name        string // "09/06"
	title, desc string
	text        string
}

type question struct {
	text  string
	right []string
}

func main() {
	dir := flag.String("docs", "../../docs", "the chapters")
	pg := flag.Bool("pg", false, "ask PostgreSQL as well")
	show := flag.Bool("show", false, "show the first three chapters for each question")
	flag.Parse()
	docs := load(*dir)
	qs := questions()

	small := sections(docs)
	endings := options{idf: true, bm25: true, title: 5, stem: true}
	synonyms := endings
	synonyms.synonyms = readSynonyms()
	rankers := []struct {
		name   string
		search func(string) []hit
	}{
		{"count the words", build(docs, options{}).search},
		{"rare words count more", build(docs, options{idf: true}).search},
		{"BM25", build(docs, options{idf: true, bm25: true}).search},
		{"+ the title counts 5 times", build(docs, options{idf: true, bm25: true, title: 5}).search},
		{"+ without endings", build(docs, endings).search},
		{"+ the 3 best sections of a chapter", build(small, endings).chapters},
		{"+ synonyms", build(small, synonyms).chapters},
	}
	fmt.Printf("1. %d chapters, 60 questions. Is a right chapter the first one, or among the first three?\n", len(docs))
	fmt.Printf("   %-36s %14s %14s %14s %14s\n", "", "30 to improve:", "", "30 to check:", "")
	fmt.Printf("   %-36s %14s %14s %14s %14s\n", "", "first", "first 3", "first", "first 3")
	var before []int
	var moves []string
	for i, r := range rankers {
		ranks := judge(qs, r.search)
		line(r.name, ranks)
		if i > 0 {
			better, worse := 0, 0
			for q := range ranks {
				if ranks[q] < before[q] {
					better++
				}
				if ranks[q] > before[q] {
					worse++
				}
			}
			moves = append(moves, fmt.Sprintf("   %-36s %14d %14d", r.name, better, worse))
		}
		before = ranks
	}
	if *pg {
		askPostgres(docs, qs)
	}
	fmt.Println("\n2. Compared with the line before, for all 60 questions: the right chapter is now...")
	fmt.Printf("   %-36s %14s %14s\n", "", "further up", "further down")
	fmt.Println(strings.Join(moves, "\n"))

	if *show {
		for i, q := range qs {
			fmt.Printf("\n%d. %s   (right: %s)\n", i+1, q.text, strings.Join(q.right, " "))
			for _, r := range rankers {
				var names []string
				for _, h := range r.search(q.text) {
					if len(names) < 3 {
						names = append(names, h.name)
					}
				}
				fmt.Printf("     %-36s %s\n", r.name, strings.Join(names, "  "))
			}
		}
		return
	}
	costs(small, qs)
	permissions(small, qs)
}

func line(name string, ranks []int) {
	var first, three [2]int
	for i, r := range ranks {
		if r == 1 {
			first[i%2]++
		}
		if r <= 3 {
			three[i%2]++
		}
	}
	fmt.Printf("   %-36s %14d %14d %14d %14d\n", name, first[0], three[0], first[1], three[1])
}

// judge returns the place of the first right chapter for each question.
func judge(qs []question, search func(string) []hit) []int {
	ranks := make([]int, len(qs))
	for i, q := range qs {
		ranks[i] = math.MaxInt
		for place, h := range search(q.text) {
			if slices.Contains(q.right, h.name) {
				ranks[i] = place + 1
				break
			}
		}
	}
	return ranks
}

// ---- the index

type options struct {
	idf, bm25, stem bool
	title           float64
	synonyms        map[string][]string
}

type posting struct {
	doc int32
	n   float32 // how often, and more if it's in the title
}

type index struct {
	options
	names  []string
	length []float64
	mean   float64
	lists  map[string][]posting
}

type hit struct {
	name  string
	score float64
	doc   int32
}

func build(docs []doc, o options) *index {
	ix := &index{options: o, lists: map[string][]posting{}}
	for i, d := range docs {
		counts := map[string]float32{}
		n := 0
		for _, w := range words(d.text) {
			counts[ix.form(w)]++
			n++
		}
		for _, part := range []struct {
			text  string
			times float64
		}{{d.title, 1 + o.title}, {d.desc, 1 + o.title/2}} {
			for _, w := range words(part.text) {
				counts[ix.form(w)] += float32(part.times)
			}
		}
		for w, c := range counts {
			ix.lists[w] = append(ix.lists[w], posting{int32(i), c})
		}
		ix.names = append(ix.names, d.name)
		ix.length = append(ix.length, float64(n))
		ix.mean += float64(n)
	}
	ix.mean /= float64(len(docs))
	return ix
}

func (ix *index) search(q string) []hit {
	scores := make([]float64, len(ix.names))
	best := make([]float64, len(ix.names)) // of a word and its synonyms, only the best one counts
	for _, w := range words(q) {
		for i, w := range append([]string{w}, ix.synonyms[w]...) {
			for _, part := range strings.Fields(w) {
				list := ix.lists[ix.form(part)]
				n, df := float64(len(ix.names)), float64(len(list))
				rare := 1.0
				if ix.idf {
					rare = math.Log(1 + (n-df+0.5)/(df+0.5))
				}
				if i > 0 {
					rare *= 0.7 // a synonym is a guess
				}
				for _, p := range list {
					tf := float64(p.n)
					if ix.bm25 {
						tf = tf * (k1 + 1) / (tf + k1*(1-b+b*ix.length[p.doc]/ix.mean))
					}
					best[p.doc] = max(best[p.doc], rare*tf)
				}
			}
		}
		for d, s := range best {
			scores[d] += s
		}
		clear(best)
	}
	hits := make([]hit, 0, len(scores))
	for d, s := range scores {
		if s > 0 {
			hits = append(hits, hit{ix.names[d], s, int32(d)})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int { return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.doc, b.doc)) })
	return hits
}

// chapters searches in an index of sections. The points of a chapter are those of its three best
// sections, so a long chapter doesn't win only because it mentions everything somewhere.
func (ix *index) chapters(q string) (out []hit) {
	points, n := map[string]float64{}, map[string]int{}
	for _, h := range ix.search(q) {
		if c, _, _ := strings.Cut(h.name, "#"); n[c] < 3 {
			n[c]++
			points[c] += h.score
		}
	}
	for c, p := range points {
		out = append(out, hit{name: c, score: p})
	}
	slices.SortFunc(out, func(a, b hit) int { return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.name, b.name)) })
	return out
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
}

// form cuts off common endings, so that "restarted", "restarts" and "restarting" are the same word.
// Real stemmers have about 60 rules. This one has six.
func (ix *index) form(w string) string {
	if !ix.stem || len(w) < 5 {
		return w
	}
	for _, e := range [][2]string{{"ies", "y"}, {"ing", ""}, {"ed", ""}, {"es", ""}, {"s", ""}, {"e", ""}} {
		if s, ok := strings.CutSuffix(w, e[0]); ok && len(s) >= 3 && !strings.HasSuffix(w, "ss") {
			s += e[1]
			if n := len(s); n > 3 && s[n-1] == s[n-2] && e[0] != "s" && s[n-1] != 'l' && s[n-1] != 's' {
				s = s[:n-1] // stopp(ed) -> stop
			}
			return s
		}
	}
	return w
}

// ---- 3. what an index costs

func costs(small []doc, qs []question) {
	bytes, tokens := 0, 0
	for _, d := range small {
		bytes += len(d.text)
		tokens += len(words(d.text))
	}
	start := time.Now()
	ix := build(small, options{idf: true, bm25: true, title: 5, stem: true})
	took := time.Since(start)
	entries := 0
	for _, l := range ix.lists {
		entries += len(l)
	}
	perSearch := timed(func() {
		for _, q := range qs {
			ix.search(q.text)
		}
	}) / time.Duration(len(qs))
	fmt.Printf("\n3. The index for %s sections with %.1f MB of text\n", group(len(small)), float64(bytes)/1e6)
	fmt.Printf("   %s different words, %s entries. With 2 bytes for each entry and 1 for each position: %.1f MB\n",
		group(len(ix.lists)), group(entries), float64(2*entries+tokens)/1e6)
	fmt.Printf("   %.0f ms to build (%.0f MB of text per second), %.0f µs for a search\n",
		took.Seconds()*1e3, float64(bytes)/1e6/took.Seconds(), float64(perSearch.Nanoseconds())/1e3)
	rare, common := len(ix.lists[ix.form("idempotency")]), len(ix.lists["the"])
	fmt.Printf("   \"idempotency\" is in %s sections, \"the\" in %s\n", group(rare), group(common))
}

func timed(f func()) time.Duration {
	best := time.Hour
	for range 20 {
		start := time.Now()
		f()
		best = min(best, time.Since(start))
	}
	return best
}

// sections makes a document of its own from every section.
func sections(docs []doc) (out []doc) {
	for _, d := range docs {
		for i, s := range strings.Split(d.text, "\n## ") {
			title, _, _ := strings.Cut(s, "\n")
			out = append(out, doc{name: fmt.Sprintf("%s#%d", d.name, i), title: title, text: s})
		}
	}
	return out
}

// ---- 4. permissions

func permissions(small []doc, qs []question) {
	const teams, mine = 50, 2
	r := rand.New(rand.NewPCG(20, 15))
	team := make([]int, len(small))
	for i := range team {
		team[i] = r.IntN(teams)
	}
	ix := build(small, options{idf: true, bm25: true, title: 5, stem: true})
	left, empty, deep, all, allowed := 0, 0, 0, 0, 0
	for _, q := range qs {
		hits := ix.search(q.text)
		n, found := 0, 0
		for i, h := range hits {
			if team[h.doc] >= mine {
				continue
			}
			found++
			if i < 10 {
				n++
			}
			if found <= 10 {
				deep = max(deep, i+1)
			}
		}
		left += n
		all += len(hits)
		allowed += found
		if n == 0 {
			empty++
		}
	}
	q := float64(len(qs))
	fmt.Printf("\n4. A person may see the sections of %d of %d teams\n", mine, teams)
	fmt.Printf("   Search first, then remove what isn't allowed: %.1f of 10 results are left on average, and %d of %d searches show nothing\n", float64(left)/q, empty, len(qs))
	fmt.Printf("   To fill a page, one has to look at up to %s results\n", group(deep))
	fmt.Printf("   \"%s results\" would be shown on average. This person may know about %s\n", group(int(float64(all)/q)), group(int(float64(allowed)/q)))
}

// ---- reading

var front = regexp.MustCompile(`(?s)^---\n(.*?)\n---\n`)

func load(dir string) (docs []doc) {
	files, err := filepath.Glob(filepath.Join(dir, "*", "[0-9][0-9]-*.md"))
	check(err)
	for _, f := range files {
		module := filepath.Base(filepath.Dir(f))[:2]
		if module < "01" || module > "19" {
			continue // these modules are complete, so the results stay the same
		}
		data, err := os.ReadFile(f)
		check(err)
		text := string(data)
		d := doc{name: module + "/" + filepath.Base(f)[:2], text: front.ReplaceAllString(text, "")}
		for l := range strings.Lines(front.FindString(text)) {
			if v, ok := strings.CutPrefix(l, "title:"); ok {
				d.title = v
			}
			if v, ok := strings.CutPrefix(l, "description:"); ok {
				d.desc = v
			}
		}
		docs = append(docs, d)
	}
	if len(docs) == 0 {
		log.Fatal("no chapters in ", dir, ". Start this from projects/labs")
	}
	return docs
}

func questions() (qs []question) {
	for l := range strings.Lines(questionFile) {
		if text, right, ok := strings.Cut(l, "|"); ok && l[0] != '#' {
			qs = append(qs, question{strings.TrimSpace(text), strings.Fields(right)})
		}
	}
	return qs
}

func readSynonyms() map[string][]string {
	m := map[string][]string{}
	for l := range strings.Lines(synonymFile) {
		if word, others, ok := strings.Cut(l, "="); ok && l[0] != '#' {
			for _, o := range strings.Split(others, ",") {
				word = strings.TrimSpace(word)
				m[word] = append(m[word], strings.TrimSpace(o))
			}
		}
	}
	return m
}

// ---- PostgreSQL

func askPostgres(docs []doc, qs []question) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "run", "--rm", "-d", "-e", "POSTGRES_PASSWORD=lab", "postgres:18.7").Output()
	if err != nil {
		log.Fatal("docker run: ", err, " (-pg needs Docker)")
	}
	id := strings.TrimSpace(string(out))
	defer exec.Command("docker", "rm", "-f", "-v", id).Run()
	out, err = exec.CommandContext(ctx, "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", id).Output()
	if err != nil {
		log.Print(err)
		return
	}
	var db *pgx.Conn
	for {
		if db, err = pgx.Connect(ctx, "postgres://postgres:lab@"+strings.TrimSpace(string(out))+"/postgres?sslmode=disable"); err == nil {
			break
		}
		if ctx.Err() != nil {
			log.Print(err)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	defer db.Close(context.Background())
	_, err = db.Exec(ctx, `CREATE TABLE chapter (name text, words tsvector)`)
	for _, d := range docs {
		if err == nil {
			_, err = db.Exec(ctx, `INSERT INTO chapter VALUES ($1, setweight(to_tsvector('english', $2), 'A') ||
				setweight(to_tsvector('english', $3), 'B') || to_tsvector('english', $4))`, d.name, d.title, d.desc, d.text)
		}
	}
	if err != nil {
		log.Print(err)
		return
	}
	for _, v := range []struct{ name, query string }{
		{"PostgreSQL, all words must be there", `websearch_to_tsquery('english', $1)`},
		{"PostgreSQL, one word is enough", `replace(websearch_to_tsquery('english', $1)::text, '&', '|')::tsquery`},
	} {
		nothing := 0
		ranks := judge(qs, func(q string) (hits []hit) {
			rows, err := db.Query(ctx, `SELECT name, ts_rank_cd(words, q, 1) r FROM chapter, (SELECT `+v.query+` AS q) WHERE words @@ q ORDER BY r DESC, name`, q)
			if err != nil {
				log.Print(err)
				return nil
			}
			for rows.Next() {
				var h hit
				if err := rows.Scan(&h.name, &h.score); err != nil {
					log.Print(err)
				}
				hits = append(hits, h)
			}
			if rows.Err() != nil {
				log.Print(rows.Err())
			}
			if len(hits) == 0 {
				nothing++
			}
			return hits
		})
		line(v.name, ranks)
		fmt.Printf("   %-36s %d of %d searches find nothing\n", "", nothing, len(qs))
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
