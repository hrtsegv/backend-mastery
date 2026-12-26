package explore

import "testing"

// Two processes add 1 to a shared number: read, then write.
type counter struct {
	value, a, b  int8 // what each of the two has read
	stepA, stepB int8
}

func protocol(atomic bool) Protocol[counter] {
	return Protocol[counter]{
		Start: []counter{{}},
		Next: func(s counter, emit func(Label, counter)) {
			move := func(step, read *int8, t *counter) {
				switch {
				case *step == 0 && atomic:
					t.value++
					*step = 2
				case *step == 0:
					*read, *step = t.value, 1
				case *step == 1:
					t.value, *step = *read+1, 2
				default:
					return
				}
				emit(Label{Kind: *step}, *t)
			}
			t := s
			move(&t.stepA, &t.a, &t)
			t = s
			move(&t.stepB, &t.b, &t)
		},
		Broken: func(s counter) string {
			if s.stepA == 2 && s.stepB == 2 && s.value != 2 {
				return "an update is lost"
			}
			return ""
		},
		Text: func(Label) string { return "" },
	}
}

func TestSearchFindsTheLostUpdate(t *testing.T) {
	r := Search(protocol(false), 1000)
	if r.Problem == "" || len(r.Trace) != 4 {
		t.Errorf("%q after %d steps, want a lost update after 4", r.Problem, len(r.Trace))
	}
	if r := Search(protocol(true), 1000); r.Problem != "" || !r.Full {
		t.Errorf("atomic steps: %q, all visited: %v", r.Problem, r.Full)
	}
}

func TestCheckAndAllAgree(t *testing.T) {
	p := protocol(true)
	n := All(p, func(counter, int) {})
	states, problem, full := Check(p, func(s counter) counter { return s }, 1000)
	if states != n || problem != "" || !full {
		t.Errorf("Check: %d situations, %q, %v. All: %d", states, problem, full, n)
	}
}
