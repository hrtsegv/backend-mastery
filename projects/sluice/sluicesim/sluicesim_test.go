package sluicesim

import (
	"flag"
	"strings"
	"testing"
)

var (
	seeds = flag.Int("seeds", 100, "per level")
	look  = flag.Int("look", 0, "seeds for TestRareErrors")
	most  = flag.Int("most", 1000, "until a planted error must have been found")
)

func TestReferencePassesAllLevels(t *testing.T) {
	for _, l := range Levels {
		t.Run(l.Name, func(t *testing.T) { Suite(t, l.Name, *seeds, reference(broken{})) })
	}
}

// planted are the errors that the bench has to find, each one in a level that a reader reaches early.
var planted = []struct {
	name   string
	level  string
	broken broken
}{
	{"confirms before the Sync", "log", broken{noSync: true}},
	{"forgets to sync the directory", "log", broken{noDirSync: true}},
	{"doesn't cut off a torn batch", "log", broken{noCut: true}},
	{"doesn't compare the checksum", "log", broken{noChecksum: true}},
	{"goes on after a failed Sync", "log", broken{ignoreError: true}},
	{"finishes its work after a failed Sync", "log", broken{finishesFirst: true}},
	{"believes after a restart that what it reads is on the disk", "log", broken{trustAfterStart: true}},
	{"counts the oldest file among what's left", "log", broken{keepsLess: true}},
	{"deletes the second file before the first", "producers", broken{deletesNewestFirst: true}},

	{"accepts bookmarks of an old generation", "consumers", broken{staleCommit: true}},
	{"confirms a bookmark before it's written", "consumers", broken{commitEarly: true}},
	{"doesn't count a new member as a new generation", "consumers", broken{twoOwners: true}},
	{"never notices that a member is gone", "consumers", broken{noExpiry: true}},
	{"says at once that there's nothing", "consumers", broken{answersEmpty: true}},
	{"lets a reader wait although something has come", "consumers", broken{neverWakes: true}},
	{"forgets a reader for whom nothing comes", "consumers", broken{forgetsReader: true}},

	{"each broker has its own opinion of who's dead", "controller", broken{ownOpinion: true}},
	{"changes the leader without a new epoch", "controller", broken{sameEpoch: true}},
	{"leaves a dead broker in charge", "controller", broken{keepsDead: true}},

	{"confirms when only the leader has it", "replication", broken{ackAlone: true}},
	{"confirms when a majority has it, and elects anybody in sync", "replication", broken{ackMajority: true}},
	{"takes a copy off the list without asking", "replication", broken{shrinksAlone: true}},
	{"lets the list shrink to one", "replication", broken{shrinksToOne: true}},
	{"doesn't wait for a copy that it wants to add", "replication", broken{addsUncounted: true}},
	{"adds a copy that hasn't reached the current epoch", "replication", broken{addsBehind: true}},
	{"elects somebody who isn't in sync", "replication", broken{unclean: true}},
	{"cuts off everything after the high watermark", "replication", broken{cutToHigh: true}},
	{"never cuts anything off", "replication", broken{noTruncate: true}},
	{"a follower reports before its Sync", "replication", broken{followerNoSync: true}},
	{"shows readers everything that it has", "replication", broken{showsAll: true}},
	{"a new leader refuses offsets that it isn't sure about", "replication", broken{refusesUnknown: true}},
	{"a follower obeys late answers", "replication", broken{oldAnswers: true}},
	{"a follower obeys an old leader", "replication", broken{oldAnswers: true, oldEpochs: true}},

	{"doesn't recognize a repetition", "producers", broken{noMemory: true}},
	{"only the leader remembers the producers", "producers", broken{memoryNotRebuilt: true}},
	{"forgets producers together with their records", "producers", broken{memoryNotKept: true}},
	{"confirms a repetition at once", "producers", broken{repeatsAtOnce: true}},
	{"accepts a batch although one is missing before it", "producers", broken{takesGaps: true}},
	{"still remembers what was cut off", "producers", broken{memoryNotCut: true}},
}

// rare are errors that hide too well: they need a crash within a few milliseconds of something else.
// The bench may miss them, and a green test proves nothing about them. epochlab in the labs of this
// module looks at all orders of a much smaller world instead, and finds the first two.
var rare = []struct {
	name   string
	broken broken
	fast   fast
}{
	{"a leader believes what it knew in an earlier epoch", broken{oldProgress: true}, fast{}},
	{"goes on leading in the old epoch after a restart", broken{oldLife: true}, fast{}},
	{"what was cut off comes back from the journal", broken{}, fast{journal: true, journalForgetsCut: true}}, // found, but only after thousands
}

func TestRareErrors(t *testing.T) {
	if *look == 0 {
		t.Skip("run it with -look 5000")
	}
	for _, c := range rare {
		_, err := many(Levels[3].Options, *look, reference(c.broken, c.fast))
		first := "not found"
		if err != nil {
			first, _, _ = strings.Cut(err.Error(), "\n")
		}
		t.Logf("%s: %s", c.name, first)
	}
}

// TestTwoRules is for Chapter 22. Broker 1 has a new version that hands out partitions in blocks and
// not in turns. Either rule is fine, as long as all brokers have the same one.
func TestTwoRules(t *testing.T) {
	for _, c := range []struct {
		name string
		new  func(id int) bool
		good bool
	}{
		{"all old", func(int) bool { return false }, true},
		{"all new", func(int) bool { return true }, true},
		{"broker 1 is new", func(id int) bool { return id == 1 }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			create := func(cfg Config) (Broker, error) { return reference(broken{blocks: c.new(cfg.ID)})(cfg) }
			_, err := many(Levels[len(Levels)-1].Options, *seeds, create)
			if (err == nil) != c.good {
				t.Fatalf("err = %v", err)
			}
			if err != nil {
				t.Log(err)
			}
		})
	}
}

func TestErrorsAreFound(t *testing.T) {
	for _, c := range planted {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, l := range Levels {
				if l.Name != c.level {
					continue
				}
				_, err := many(l.Options, *most, reference(c.broken))
				if err == nil {
					t.Fatalf("not found in %d runs", *most)
				}
				first, _, _ := strings.Cut(err.Error(), "\n")
				t.Log(first)
			}
		})
	}
}
