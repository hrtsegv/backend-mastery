// Command piecelab keeps files safe with copies and with pieces. It has its own small Reed-Solomon
// code, takes disks and whole zones away, and changes a single byte. The last three parts are
// calculations: ten years of looking or not looking, the work of the disks, and the bill.
//
//	go run ./20-system-design/piecelab    # 5 s
package main

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"math"
	"math/rand/v2"
	"slices"
	"time"
)

const (
	dataTB  = 10_000 // 10 PB
	files   = 10_000_000_000
	diskTB  = 20.0
	full    = 0.8   // a disk isn't filled any further
	perDisk = 120.0 // reads per second, wherever the arm has to go
	diskMB  = 200.0 // per second, in one go
)

// ---- calculating with bytes, so that the result is always a byte (GF(2^8))

var exp [512]byte
var logs [256]int

func init() {
	x := 1
	for i := range 255 {
		exp[i], exp[i+255] = byte(x), byte(x)
		logs[x] = i
		if x <<= 1; x&256 != 0 {
			x ^= 0x11d
		}
	}
}

func mul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return exp[logs[a]+logs[b]]
}

func inverse(a byte) byte { return exp[255-logs[a]] }

// A scheme makes n pieces of k. Each row of the matrix says how one piece is made from the k pieces
// of data. The first k rows say "take the data as it is", so nothing has to be calculated for reading.
type scheme struct {
	name   string
	k, n   int
	rows   [][]byte
	repair int // pieces that must be read if one is missing
}

func pieces(k, m int) scheme {
	s := scheme{name: fmt.Sprintf("%d + %d pieces", k, m), k: k, n: k + m, repair: k}
	for i := range k {
		row := make([]byte, k)
		row[i] = 1
		s.rows = append(s.rows, row)
	}
	for i := range m {
		row := make([]byte, k)
		for j := range k {
			row[j] = inverse(byte(k+i) ^ byte(j)) // a Cauchy matrix: any k rows are enough
		}
		s.rows = append(s.rows, row)
	}
	return s
}

func copies(n int) scheme {
	s := scheme{name: fmt.Sprintf("%d copies", n), k: 1, n: n, repair: 1}
	for range n {
		s.rows = append(s.rows, []byte{1})
	}
	return s
}

// groups is a code with two groups of six pieces. Each group has a sum of its own, and there are two
// pieces for everything. Azure described it: a single missing piece needs only its own group.
func groups() scheme {
	s := pieces(12, 2)
	s.name, s.n, s.repair = "12 + 2 + 2 pieces", 16, 6
	for g := range 2 {
		row := make([]byte, 12)
		for j := range 6 {
			row[6*g+j] = 1
		}
		s.rows = append(s.rows, row)
	}
	return s
}

// solve finds out how to get the k pieces of data from the pieces that are left. The result is nil
// if they aren't enough. (Gauss, as at school, only with bytes.)
func (s scheme) solve(left []int) (use []int, back [][]byte) {
	var a [][]byte
	for _, p := range left {
		if len(use) == s.k {
			break
		}
		// Take this row only if it says something new.
		row := append(slices.Clone(s.rows[p]), make([]byte, s.k)...)
		row[s.k+len(use)] = 1
		for _, b := range a {
			lead := slices.IndexFunc(b, func(x byte) bool { return x != 0 })
			add(row, b, row[lead])
		}
		lead := slices.IndexFunc(row[:s.k], func(x byte) bool { return x != 0 })
		if lead < 0 {
			continue
		}
		scale(row, inverse(row[lead]))
		for _, b := range a {
			add(b, row, b[lead])
		}
		a = append(a, row)
		use = append(use, p)
	}
	if len(use) < s.k {
		return nil, nil
	}
	back = make([][]byte, s.k)
	for _, row := range a {
		back[slices.Index(row, 1)] = row[s.k:]
	}
	return use, back
}

func add(to, from []byte, times byte) {
	if times == 0 {
		return
	}
	for i := range to {
		to[i] ^= mul(from[i], times)
	}
}

func scale(row []byte, by byte) {
	for i := range row {
		row[i] = mul(row[i], by)
	}
}

// combine calculates one piece from others.
func combine(out []byte, from [][]byte, row []byte) {
	clear(out)
	var table [256]byte
	for j, factor := range row {
		if factor == 0 {
			continue
		}
		for b := range table {
			table[b] = mul(byte(b), factor)
		}
		in := from[j][:len(out)]
		for i, b := range in {
			out[i] ^= table[b]
		}
	}
}

func main() {
	all := []scheme{copies(2), copies(3), pieces(10, 4), groups(), pieces(6, 3), pieces(9, 6)}
	whatSurvives(all)
	missingOrWrong(pieces(9, 6))
	tenYears(pieces(9, 6))
	work(pieces(9, 6))
	bill(all)
}

// ---- 1. what may be missing?

func whatSurvives(all []scheme) {
	fmt.Println("1. 10 PB in three zones. The pieces are divided as evenly as possible")
	fmt.Printf("   %-20s %10s %12s %12s %14s %20s\n", "", "stored", "any disks", "a zone", "a zone + disk", "to rebuild 1 GB")
	for _, s := range all {
		zone := func(p int) int { return p % 3 }
		zoneOK, plusOK := true, true
		for z := range 3 {
			left := without(s.n, func(p int) bool { return zone(p) == z })
			if u, _ := s.solve(left); u == nil {
				zoneOK = false
			}
			for _, one := range left {
				if u, _ := s.solve(without(s.n, func(p int) bool { return zone(p) == z || p == one })); u == nil {
					plusOK = false
				}
			}
		}
		fmt.Printf("   %-20s %7.1f PB %12d %12s %14s %15d GB\n", s.name, dataTB/1000*float64(s.n)/float64(s.k),
			s.survives(), yes(zoneOK), yes(plusOK), s.repair)
	}
}

// survives tries all combinations: how many pieces may be missing, no matter which ones?
func (s scheme) survives() int {
	for m := 1; ; m++ {
		gone := make([]bool, s.n)
		var try func(from, left int) bool
		try = func(from, left int) bool {
			if left == 0 {
				u, _ := s.solve(without(s.n, func(p int) bool { return gone[p] }))
				return u != nil
			}
			for p := from; p <= s.n-left; p++ {
				gone[p] = true
				ok := try(p+1, left-1)
				gone[p] = false
				if !ok {
					return false
				}
			}
			return true
		}
		if m > s.n-s.k || !try(0, m) {
			return m - 1
		}
	}
}

func without(n int, gone func(p int) bool) (left []int) {
	for p := range n {
		if !gone(p) {
			left = append(left, p)
		}
	}
	return left
}

// ---- 2. a piece that's missing, and a piece that's wrong

func missingOrWrong(s scheme) {
	const size, block = 32 << 20, 64 << 10
	r := rand.New(rand.NewPCG(20, 14))
	stored := make([][]byte, s.n)
	for i := range stored {
		stored[i] = make([]byte, size)
	}
	for _, p := range stored[:s.k] {
		for i := range p {
			p[i] = byte(r.Uint32())
		}
	}
	start := time.Now()
	for i := s.k; i < s.n; i++ {
		combine(stored[i], stored[:s.k], s.rows[i])
	}
	speed := float64(s.k*size) / 1e6 / time.Since(start).Seconds()
	sums := make([][]uint32, s.n)
	table := crc32.MakeTable(crc32.Castagnoli)
	for i, p := range stored {
		for b := range slices.Chunk(p, block) {
			sums[i] = append(sums[i], crc32.Checksum(b, table))
		}
	}
	// rebuild calculates piece 0 from the others that can be used.
	rebuild := func(left []int) []byte {
		use, back := s.solve(left)
		from := make([][]byte, s.k)
		for i, p := range use {
			from[i] = stored[p]
		}
		out := make([]byte, size)
		combine(out, from, back[0])
		return out
	}
	differ := func(a, b []byte) (n int) {
		for i := range a {
			if a[i] != b[i] {
				n++
			}
		}
		return n
	}

	fmt.Printf("\n2. A real file of %d MB in %s. One core codes %.0f MB per second, with ordinary Go\n", s.k*size>>20, s.name, speed)
	fmt.Printf("   %-62s %s\n", "six pieces are missing", same(bytes.Equal(rebuild(without(s.n, func(p int) bool { return p < 6 })), stored[0])))

	damaged := s.k / 2
	for i := 5000; i < 5100; i++ {
		stored[damaged][i] ^= 0x20 // 100 bytes on a disk that says "read without errors"
	}
	others := without(s.n, func(p int) bool { return p == 0 })
	fmt.Printf("   %-62s rebuilt without an error message. %d bytes of the new piece are wrong\n",
		"one piece is missing, 100 bytes of another one are wrong", differ(rebuild(others), stored[0]))
	good := slices.DeleteFunc(others, func(p int) bool {
		for b, part := range slices.Collect(slices.Chunk(stored[p], block)) {
			if crc32.Checksum(part, table) != sums[p][b] {
				return true
			}
		}
		return false
	})
	fmt.Printf("   %-62s %s, from %d good pieces\n", "the same, with a checksum for each 64 KB", same(bytes.Equal(rebuild(good), stored[0])), len(good))
}

func same(ok bool) string {
	if ok {
		return "rebuilt, all bytes are right"
	}
	return "NOT the same"
}

// ---- 3. does anybody look?

func disks(s scheme) float64 { return dataTB * float64(s.n) / float64(s.k) / diskTB / full }

func tenYears(s scheme) {
	const (
		years   = 10.0
		dies    = 0.015  // of all disks per year
		damages = 0.0047 // of all disks per year get a damaged piece and don't say so
		runs    = 2000
		day     = 1 / 365.0
	)
	n := disks(s)
	r := rand.New(rand.NewPCG(3, 14))
	look := diskTB * full * 1e6 / (diskMB * 0.1) / 86400
	fmt.Printf("\n3. Ten years with %.0f disks. %.0f of them die, and %.0f pieces are damaged silently\n", n, n*dies*years, n*damages*years)
	fmt.Printf("   %-36s %18s %26s %24s\n", "every byte is read again", "found after", "still there at the end", "used to rebuild others")
	for _, every := range []float64{math.Inf(1), 1, look * day} {
		left, found, sumAge, used := 0, 0, 0.0, 0
		for range runs {
			for t := r.ExpFloat64() / (n * damages); t < years; t += r.ExpFloat64() / (n * damages) {
				checked := t + r.Float64()*every
				replaced := t + r.ExpFloat64()/dies // its own disk dies, and everything on it is made anew
				// The disk of another piece dies. Then k of the n-1 others are read, perhaps this one too.
				needed := t + r.ExpFloat64()/(dies*float64(s.n-1)*float64(s.k)/float64(s.n-1))
				if needed < min(checked, replaced, years) {
					used++
				}
				switch {
				case checked < min(replaced, years):
					found++
					sumAge += checked - t
				case replaced > years:
					left++
				}
			}
		}
		name, after := "never", "-"
		if !math.IsInf(every, 1) {
			name = fmt.Sprintf("every %.0f days", every*365)
			after = fmt.Sprintf("%.0f days", sumAge/float64(found)*365)
		}
		fmt.Printf("   %-36s %18s %26.0f %24.1f\n", name, after, float64(left)/runs, float64(used)/runs)
	}
	fmt.Printf("   (Reading everything every %.0f days takes a tenth of the speed of the disks.)\n", look)
}

// ---- 4. the work of the disks

func work(s scheme) {
	const reads, young, days = 50_000.0, 0.8, 30.0
	const newTB = 10.0 // per day
	k := float64(s.k)
	fmt.Printf("\n4. %s reads per second, from disks that can do %.0f each\n", group(reads), perDisk)
	fmt.Printf("   %-52s %8s %14s %16s %16s\n", "", "disks", "one read is", "disks are busy", "a zone is away")
	show := func(name string, disks, normal, broken float64) {
		can := disks * perDisk
		fmt.Printf("   %-52s %8s %11.0f × %15.0f%% %15.0f%%\n", name, group(int(disks+0.5)), normal, 100*reads*normal/can, 100*reads*broken/(can*2/3))
	}
	// If a third of the pieces is away, a third of the reads needs k other pieces.
	rebuilt := (2 + k) / 3
	show("every file cut into pieces", disks(s), k, k)
	show("files packed, 1 GB in a piece", disks(s), 1, rebuilt)
	hot := newTB * days * 3 / diskTB / full
	show("the same, and the last 30 days as copies too", disks(s)+hot, 1, young+(1-young)*rebuilt)
	show("three copies of everything", disks(copies(3)), 1, 1)

	// The list of all files.
	const entry = 200.0
	volumes := dataTB * 1000 / k
	perVolume := files / volumes * entry
	perDiskVolumes := volumes / disks(s)
	fmt.Printf("\n   The list of all files: %s of %.0f bytes = %.0f TB, %.2f%% of the data\n", "10 billion entries", entry, files*entry/1e12, 100*files*entry/1e12/dataTB)
	fmt.Printf("   Build it again from the table of contents of each volume: %.0f s of reading. From all the data: %.0f h\n",
		perDiskVolumes*(0.008+perVolume/1e6/diskMB), diskTB*full*1e6/diskMB/3600/float64(s.n)*k)
}

// ---- 5. the bill

func bill(all []scheme) {
	const machine, machineTB = 6.309 * 730, 336.0 // d3en.12xlarge, 24 disks of 14 TB
	fmt.Println("\n5. The bill for 10 PB per month, AWS list prices, us-east-1, December 2026")
	for _, s := range all {
		if s.name == "3 copies" || s.name == "9 + 6 pieces" {
			n := math.Ceil(dataTB * float64(s.n) / float64(s.k) / full / machineTB)
			fmt.Printf("   %-44s %3.0f machines %12s dollars\n", "your own, on rented machines, "+s.name, n, group(int(n*machine)))
		}
	}
	const reads, writes = 20_000 * 86400 * 30.0, 10e6 * 30.0 // on average
	store := 50_000*0.023 + 450_000*0.022 + (dataTB*1000-500_000)*0.021
	fmt.Printf("   %-44s %12s %12s dollars, and %s for the requests\n", "S3", "", group(int(store)), group(int(reads/1000*0.0004+writes/1000*0.005)))
}

func yes(ok bool) string {
	if ok {
		return "yes"
	}
	return "NO"
}

func group(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
