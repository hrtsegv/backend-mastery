//go:build linux

package sluicereal

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"backend-mastery/sluice/sluicesim"
)

// History remembers what clients were told, as sluicesim does. The difference: these clients run at
// the same time, so only what was over before something else began can be compared.
type History struct {
	mu       sync.Mutex
	parts    []*past
	Problems []string
}

type past struct {
	records map[int64]string // what somebody was told about an offset
	offsets map[string]int64
	next    int64
	last    map[uint64]uint64 // of each producer: the number after its last confirmed record
	sent    map[string]bool
}

func newHistory(partitions int) *History {
	h := &History{}
	for range partitions {
		h.parts = append(h.parts, &past{records: map[int64]string{}, offsets: map[string]int64{}, last: map[uint64]uint64{}, sent: map[string]bool{}})
	}
	return h
}

func (h *History) problem(format string, args ...any) {
	if len(h.Problems) < 20 {
		h.Problems = append(h.Problems, fmt.Sprintf(format, args...))
	}
}

// name is what the records of this package begin with: producer/number.
func name(record []byte) string {
	s, _, _ := strings.Cut(string(record[:min(len(record), 60)]), " ")
	return s
}

// floor is what's known in this moment. A batch that's sent later must come later in the log.
func (h *History) floor(p int) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.parts[p].next
}

func (h *History) sending(p int, records [][]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range records {
		h.parts[p].sent[name(r)] = true
	}
}

func (h *History) know(p int, offset int64, record, how string) {
	q := h.parts[p]
	switch at, ok := q.offsets[record]; {
	case !q.sent[record]:
		h.problem("%s: offset %d of partition %d contains %q, which nobody has sent there", how, offset, p, record)
	case ok && at != offset:
		h.problem("%s: %s is at offset %d of partition %d, and at %d", how, record, offset, p, at)
	case q.records[offset] != "" && q.records[offset] != record:
		h.problem("%s: offset %d of partition %d contains %s, and somebody was told that it's %s", how, offset, p, record, q.records[offset])
	}
	q.records[offset], q.offsets[record] = record, offset
	q.next = max(q.next, offset+1)
}

func (h *History) confirmed(p int, producer, first uint64, records [][]byte, offset, floor int64, by int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if offset < floor {
		h.problem("B%d confirms %s at offset %d of partition %d. When it was sent, offset %d was known already", by, name(records[0]), offset, p, floor-1)
	}
	for i, r := range records {
		h.know(p, offset+int64(i), name(r), fmt.Sprintf("B%d confirms", by))
	}
	h.parts[p].last[producer] = max(h.parts[p].last[producer], first+uint64(len(records)))
}

func (h *History) read(p int, offset int64, f sluicesim.Fetched, by int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, r := range f.Records {
		h.know(p, offset+int64(i), name(r), fmt.Sprintf("B%d shows", by))
	}
}

// Audit reads everything from the brokers and looks for what's missing, twice, or in a wrong order.
func (h *History) Audit(c *Cluster, limit time.Duration) (records int, err error) {
	end := time.Now().Add(limit)
	for p := range h.parts {
		var all []string
		to := 0
		for at := int64(0); ; {
			if time.Now().After(end) {
				return records, fmt.Errorf("partition %d can't be read up to its end within %v", p, limit)
			}
			f, by, err := c.fetch(&to, p, at, 2000, 20)
			if err != nil {
				time.Sleep(20 * time.Millisecond)
				continue
			}
			h.read(p, at, f, by)
			for _, r := range f.Records {
				all = append(all, name(r))
			}
			at += int64(len(f.Records))
			if len(f.Records) == 0 && at >= f.High && at >= h.floor(p) {
				break
			}
			if len(f.Records) == 0 && at >= f.High { // the last chance for what's missing
				time.Sleep(200 * time.Millisecond)
				if g, _, err := c.fetch(&to, p, at, 1, 20); err == nil && len(g.Records) == 0 && time.Until(end) < limit/2 {
					break
				}
			}
		}
		records += len(all)
		h.compare(p, all)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.Problems) > 0 {
		return records, fmt.Errorf("%s", strings.Join(h.Problems, "\n"))
	}
	return records, nil
}

func (h *History) compare(p int, all []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := h.parts[p]
	var missing []int64
	for offset, r := range q.records {
		if offset >= int64(len(all)) || all[offset] != r {
			missing = append(missing, offset)
		}
	}
	if len(missing) > 0 {
		sort.Slice(missing, func(i, j int) bool { return missing[i] < missing[j] })
		h.problem("partition %d: %d records that were confirmed or shown aren't there any more. The first one is %s at offset %d. The log ends at %d",
			p, len(missing), q.records[missing[0]], missing[0], len(all))
	}
	next := map[string]uint64{}
	twice, disorder := 0, 0
	for _, r := range all {
		producer, number, _ := strings.Cut(r, "/")
		var n uint64
		fmt.Sscan(number, &n)
		switch want := next[producer]; {
		case n < want:
			twice++
		case n > want:
			disorder++
			next[producer] = n + 1
		default:
			next[producer]++
		}
	}
	if twice > 0 {
		h.problem("partition %d: %d records are there twice, or in the wrong order", p, twice)
	}
	if disorder > 0 {
		h.problem("partition %d: %d times, a record of a producer is missing before the next one", p, disorder)
	}
}
