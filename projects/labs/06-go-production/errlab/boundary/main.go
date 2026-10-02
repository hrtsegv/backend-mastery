// boundary: the three error-handling mistakes that survive code review, and
// what each costs, measured rather than asserted.
//
//	go run ./06-go-production/errlab/boundary
package main

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

var ErrNotFound = errors.New("order: not found")

type ValidationError struct {
	Field  string
	Reason string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Reason)
}

func main() {
	wrapVerb()
	asTarget()
	logAmplification()
	eagerFormatting()
}

// 1. %v instead of %w: the message is identical, so review sees nothing, and
// every errors.Is downstream silently stops matching.
func wrapVerb() {
	fmt.Printf("=== 1. %%w vs %%v: identical message, opposite behaviour ===\n")
	withW := fmt.Errorf("load order: %w", ErrNotFound)
	withV := fmt.Errorf("load order: %v", ErrNotFound)

	fmt.Printf("  wrapped with %%w: %q\n", withW.Error())
	fmt.Printf("  wrapped with %%v: %q\n", withV.Error())
	fmt.Printf("  identical messages:    %t\n", withW.Error() == withV.Error())
	fmt.Printf("  errors.Is with %%w:     %t\n", errors.Is(withW, ErrNotFound))
	fmt.Printf("  errors.Is with %%v:     %t   <- a 404 just became a 500\n", errors.Is(withV, ErrNotFound))
	fmt.Printf("  errors.Unwrap of the %%v version: %v\n\n", errors.Unwrap(withV))
}

// 2. errors.As with a target that is not a pointer to an error type: the
// compiler accepts it, vet rejects it, and if it reaches production it panics
// on a line that only runs when something has already failed.
func asTarget() {
	fmt.Println("=== 2. errors.As with the wrong target shape ===")
	err := fmt.Errorf("save: %w", &ValidationError{Field: "qty", Reason: "must be positive"})

	var ve *ValidationError
	fmt.Printf("  target **ValidationError: matched=%t field=%s\n", errors.As(err, &ve), ve.Field)

	// Written directly, this line does not survive `go vet`:
	//
	//	var bad ValidationError
	//	errors.As(err, &bad)
	//
	//	vet: second argument to errors.As must be a non-nil pointer to either
	//	     a type that implements error, or to any interface type
	//
	// *ValidationError implements error; ValidationError does not. Routed
	// through a helper that takes `any`, vet can no longer see the type, which
	// is how this reaches production in real code -- a generic error-mapping
	// helper with an `any` parameter.
	callAs := func(e error, target any) bool { return errors.As(e, target) }
	func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Printf("  target *ValidationError via an any parameter: panic: %v\n", r)
			}
		}()
		var bad ValidationError
		_ = callAs(err, &bad)
	}()
	fmt.Println("  vet catches the direct form; an `any` parameter hides it until it fails.")
	fmt.Println()
}

// 3. Logging at every layer: each layer logs and returns the same error, so one
// failure becomes N lines. Measured in lines and bytes.
func logAmplification() {
	fmt.Println("=== 3. log-and-return at every layer: one failure, N lines ===")

	for _, style := range []string{"log at every layer", "log once at the boundary"} {
		var buf bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&buf, nil))
		logEvery := style == "log at every layer"

		// store -> repo -> service -> handler, four layers deep.
		store := func() error { return ErrNotFound }
		repo := func() error {
			err := store()
			if err != nil {
				if logEvery {
					log.Error("repo: query failed", "err", err)
				}
				return fmt.Errorf("repo.get: %w", err)
			}
			return nil
		}
		service := func() error {
			err := repo()
			if err != nil {
				if logEvery {
					log.Error("service: cannot load order", "err", err)
				}
				return fmt.Errorf("service.load: %w", err)
			}
			return nil
		}
		handler := func() {
			err := service()
			if err != nil {
				// The boundary always logs: it is the only layer that knows
				// nobody above will.
				log.Error("handler: request failed", "err", err, "status", statusFor(err))
			}
		}
		handler()

		lines := strings.Count(strings.TrimSpace(buf.String()), "\n") + 1
		fmt.Printf("  %-26s %d log lines, %d bytes per failed request\n", style+":", lines, buf.Len())
	}
	fmt.Println("  At 500 failures/s the difference is the same information, three times over.")
	fmt.Println()
}

// statusFor is the whole point of wrapping with %w: one place maps causes to
// outcomes, and it works regardless of how deep the cause was.
func statusFor(err error) int {
	var ve *ValidationError
	switch {
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.As(err, &ve):
		return 422
	default:
		return 500
	}
}

// 4. fmt.Errorf formats eagerly: the message is built when the error is
// created, not when it is printed. You pay for it even if nobody logs it.
func eagerFormatting() {
	fmt.Println("=== 4. the message is built at creation, not at logging ===")
	err := error(ErrNotFound)
	for i := 0; i < 5; i++ {
		err = fmt.Errorf("layer %d: %w", i, err)
	}
	fmt.Printf("  five layers deep, message is %d bytes and already built:\n    %s\n", len(err.Error()), err.Error())
	fmt.Println("  Error() afterwards is a field read (2 ns, 0 allocs, measured in the benchmarks),")
	fmt.Println("  so the ~160 ns and ~100 B per layer are spent on the failing path whether or")
	fmt.Println("  not anything ever reads the string. On an expected error -- a cache miss, a")
	fmt.Println("  404 -- return the sentinel unwrapped (2 ns) and wrap only what is unexpected.")
}
