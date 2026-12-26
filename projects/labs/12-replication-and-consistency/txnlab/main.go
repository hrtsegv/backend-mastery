// Command txnlab asks three questions about short histories of transactions: is there an
// order that explains them, does it respect time, and does every single row behave like
// one copy? It tries all orders.
//
//	go run ./12-replication-and-consistency/txnlab      # 1 s, no server needed
package main

import (
	"fmt"

	"backend-mastery/labs/12-replication-and-consistency/internal/history"
)

type access struct {
	write bool
	key   string
	value int
}

type txn struct {
	name       string
	start, end float64
	ops        []access
}

func r(key string, value int) access { return access{false, key, value} }
func w(key string, value int) access { return access{true, key, value} }

var histories = []struct {
	name string
	txns []txn
}{
	{"a report from a replica that is behind", []txn{
		{"T1", 0, 2, []access{w("x", 1)}},
		{"T2", 3, 5, []access{r("x", 0)}}}},
	{"two doctors go off duty (write skew)", []txn{
		{"T1", 0, 5, []access{r("x", 0), r("y", 0), w("x", 1)}},
		{"T2", 1, 6, []access{r("x", 0), r("y", 0), w("y", 1)}}}},
	{"both add to the same balance (lost update)", []txn{
		{"T1", 0, 5, []access{r("x", 0), w("x", 1)}},
		{"T2", 1, 6, []access{r("x", 0), w("x", 2)}}}},
	{"two replicas disagree about the order (long fork)", []txn{
		{"T1", 0, 5, []access{w("x", 1)}},
		{"T2", 0, 5, []access{w("y", 1)}},
		{"T3", 1, 4, []access{r("x", 1), r("y", 0)}},
		{"T4", 1, 4, []access{r("x", 0), r("y", 1)}}}},
	{"the later one is visible, the earlier one isn't", []txn{
		{"T1", 1, 2, []access{w("x", 1)}},
		{"T2", 3, 4, []access{w("y", 1)}},
		{"T3", 0, 5, []access{r("x", 0), r("y", 1)}}}},
}

func main() {
	fmt.Printf("%-52s %14s %14s %14s\n", "", "serializable", "every row", "strictly")
	fmt.Printf("%-52s %14s %14s %14s\n", "", "", "linearizable", "serializable")
	word := map[bool]string{true: "yes", false: "no"}
	for _, h := range histories {
		order, ok := serial(h.txns, false)
		_, strict := serial(h.txns, true)
		fmt.Printf("%-52s %14s %14s %14s   %s\n", h.name, word[ok], word[rows(h.txns)], word[strict], order)
	}
}

// serial searches for an order of whole transactions in which every read is right.
func serial(txns []txn, realTime bool) (names string, ok bool) {
	var try func(done int, state map[string]int, names string) (string, bool)
	try = func(done int, state map[string]int, names string) (string, bool) {
		if done == 1<<len(txns)-1 {
			return names, true
		}
	next:
		for i, t := range txns {
			if done>>i&1 == 1 {
				continue
			}
			for j, other := range txns {
				if realTime && done>>j&1 == 0 && other.end < t.start {
					continue next
				}
			}
			after := map[string]int{}
			for k, v := range state {
				after[k] = v
			}
			for _, a := range t.ops {
				if a.write {
					after[a.key] = a.value
				} else if after[a.key] != a.value {
					continue next
				}
			}
			if s, ok := try(done|1<<i, after, names+t.name+" "); ok {
				return s, true
			}
		}
		return "", false
	}
	return try(0, nil, "")
}

// rows checks each row alone. An operation may happen at any time during its transaction.
func rows(txns []txn) bool {
	byKey := map[string][]history.Op{}
	for _, t := range txns {
		for _, a := range t.ops {
			byKey[a.key] = append(byKey[a.key], history.Op{Proc: t.name, Write: a.write, Key: a.key, Value: a.value, Start: t.start, End: t.end})
		}
	}
	for _, ops := range byKey {
		if !history.Linearizable(ops) {
			return false
		}
	}
	return true
}
