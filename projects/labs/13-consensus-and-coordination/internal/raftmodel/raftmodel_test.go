package raftmodel

import (
	"testing"

	"backend-mastery/labs/13-consensus-and-coordination/internal/explore"
)

// With all rules, nothing goes wrong in a small world.
func TestAllRules(t *testing.T) {
	for name, r := range map[string]Rules{
		"replication": {Servers: 3, Terms: 3, Log: 2},
		"membership":  {Servers: 3, Terms: 2, Log: 2, Members: 0b011, Changes: true},
	} {
		states, problem, full := explore.Check(r.Protocol(), r.Same, 5_000_000)
		if problem != "" || !full {
			t.Errorf("%s: %q after %d situations, all visited: %v", name, problem, states, full)
		}
	}
}

// Without one of the rules, the search finds the shortest way into trouble.
func TestMissingRules(t *testing.T) {
	for _, c := range []struct {
		name  string
		rules Rules
		steps int
	}{
		{"forget the vote", Rules{ForgetVote: true}, 3},
		{"forget an entry", Rules{ForgetEntry: true}, 6},
		{"vote for anybody", Rules{NoLogCheck: true}, 5},
		{"vote for the longer log", Rules{LongestLog: true}, 7},
		{"obey old leaders", Rules{AcceptOldLeaders: true}, 7},
		{"don't compare the entry before", Rules{NoPreviousCheck: true}, 7},
		{"cut off too much", Rules{AlwaysTruncate: true}, 6},
		{"commit to the end of the own log", Rules{CommitToEnd: true}, 7},
		{"commit old terms by counting", Rules{CommitOldTerms: true}, 8},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := c.rules
			r.Servers, r.Terms, r.Log = 3, 4, 2
			got := explore.Search(r.Protocol(), 2_000_000)
			if got.Problem == "" || len(got.Trace) != c.steps {
				t.Errorf("%q after %d steps, want a problem after %d", got.Problem, len(got.Trace), c.steps)
			}
		})
	}
}
