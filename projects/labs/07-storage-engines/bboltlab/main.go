// Command bboltlab counts the pages a real copy-on-write B+ tree writes per
// commit. It loads a bbolt database with synchronization enabled, then compares
// one update per commit with batches that do and do not share leaves.
// Run from projects/labs: go run ./07-storage-engines/bboltlab -dir /tmp
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"time"

	bolt "go.etcd.io/bbolt"
)

const valueSize = 100

var bucket = []byte("records")

func key(i int) []byte { return binary.BigEndian.AppendUint64(nil, uint64(i)) }

func main() {
	dir := flag.String("dir", "", "directory for the disposable database (choose a real filesystem)")
	keys := flag.Int("keys", 1_000_000, "records loaded before measuring (10000..10000000)")
	flag.Parse()
	if *keys < 10_000 || *keys > 10_000_000 {
		panic("invalid experiment size")
	}
	tmp, err := os.MkdirTemp(*dir, "bem-bboltlab-*")
	check(err)
	defer os.RemoveAll(tmp)
	db, err := bolt.Open(filepath.Join(tmp, "db"), 0o600, nil)
	check(err)
	defer db.Close()

	value := make([]byte, valueSize)
	for lo := 0; lo < *keys; lo += 100_000 {
		check(db.Update(func(tx *bolt.Tx) error {
			b, err := tx.CreateBucketIfNotExists(bucket)
			if err != nil {
				return err
			}
			for i := lo; i < min(lo+100_000, *keys); i++ {
				if err := b.Put(key(i), value); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	page := db.Info().PageSize
	check(db.View(func(tx *bolt.Tx) error {
		s := tx.Bucket(bucket).Stats()
		fmt.Printf("%s; %d records of 8+%d bytes; page=%d depth=%d branch-pages=%d leaf-pages=%d\n",
			runtime.Version(), s.KeyN, valueSize, page, s.Depth, s.BranchPageN, s.LeafPageN)
		return nil
	}))

	rng := rand.New(rand.NewPCG(7, 11))
	random := func(int) int { return rng.IntN(*keys) }
	adjacent := func(i int) int { return *keys/2 + i }
	fmt.Printf("%-26s %8s %13s %12s %11s %9s\n", "workload", "commits", "pages/commit", "KiB/update", "write-amp", "ms/commit")
	run(db, page, "1 random update", 200, 1, random)
	run(db, page, "1000 random updates", 20, 1000, random)
	run(db, page, "1000 adjacent updates", 20, 1000, adjacent)
}

// run commits the same number of updates per transaction and divides the pages
// bbolt allocated by the updates. The metadata page is added by hand: bbolt
// reuses its two fixed slots, so it is written but never allocated.
func run(db *bolt.DB, page int, name string, commits, batch int, pick func(int) int) {
	before := db.Stats()
	value := make([]byte, valueSize)
	start := time.Now()
	for c := range commits {
		check(db.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket(bucket)
			for i := range batch {
				binary.LittleEndian.PutUint64(value, uint64(c*batch+i+1))
				if err := b.Put(key(pick(i)), value); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	elapsed := time.Since(start)
	after := db.Stats()
	diff := after.Sub(&before)
	written := int(diff.TxStats.GetPageAlloc()) + commits*page
	updates := commits * batch
	fmt.Printf("%-26s %8d %13.1f %12.2f %10.1fx %9.2f\n", name, commits,
		float64(written)/float64(page)/float64(commits),
		float64(written)/float64(updates)/1024,
		float64(written)/float64(updates*(8+valueSize)),
		float64(elapsed.Microseconds())/1000/float64(commits))
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}
