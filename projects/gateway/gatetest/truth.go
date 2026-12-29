package gatetest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// This file is a part of the specification: what the gateway has to decide. It's slow and simple.

// Wrong says why a table can't be used, or nil. Load has to refuse the same tables.
func Wrong(t Table) error {
	services := map[string]bool{}
	for _, s := range t.Services {
		switch {
		case s.Name == "" || services[s.Name]:
			return fmt.Errorf("the service %q is there twice, or has no name", s.Name)
		case len(s.Instances) == 0 || slices.Contains(s.Instances, ""):
			return fmt.Errorf("the service %q has no instances, or one without an address", s.Name)
		case s.MaxOpen <= 0:
			return fmt.Errorf("the service %q may have no open requests", s.Name)
		}
		services[s.Name] = true
	}
	prefixes := map[string]bool{}
	for _, r := range t.Routes {
		switch {
		case !strings.HasPrefix(r.Prefix, "/") || !strings.HasSuffix(r.Prefix, "/") || !cleanPath(r.Prefix):
			return fmt.Errorf("the prefix %q isn't clean, or doesn't begin and end with /", r.Prefix)
		case prefixes[r.Prefix]:
			return fmt.Errorf("the prefix %q is there twice", r.Prefix)
		case !services[r.Service]:
			return fmt.Errorf("%s: there's no service %q", r.Prefix, r.Service)
		case r.Strip != "" && (!strings.HasPrefix(r.Prefix, r.Strip+"/") || !strings.HasPrefix(r.Strip, "/")):
			return fmt.Errorf("%s doesn't begin with %q, so that can't be cut off", r.Prefix, r.Strip)
		case r.Timeout <= 0 || r.MaxBody < 0:
			return fmt.Errorf("%s needs a time limit and a size", r.Prefix)
		}
		prefixes[r.Prefix] = true
	}
	if t.Limit.PerSecond < 0 || t.Limit.PerSecond > 0 && t.Limit.Burst < 1 {
		return errors.New("a limit without a burst lets nobody in")
	}
	return nil
}

// find returns the route with the longest prefix, or nil. "/shop" doesn't belong to "/shop/".
func find(t *Table, path string) *Route {
	var best *Route
	for i := range t.Routes {
		r := &t.Routes[i]
		if strings.HasPrefix(path, r.Prefix) && (best == nil || len(r.Prefix) > len(best.Prefix)) {
			best = r
		}
	}
	return best
}

// cleanPath says whether everybody understands the same by this path. raw is what the customer has
// sent, before anything was decoded. Everything else gets a 400.
func cleanPath(raw string) bool {
	if !strings.HasPrefix(raw, "/") || strings.Contains(raw, "//") || strings.Contains(raw, "\\") {
		return false
	}
	low := strings.ToLower(raw)
	for _, x := range []string{"%2e", "%2f", "%5c", "%00"} { // . / \ and the end of a text in C
		if strings.Contains(low, x) {
			return false
		}
	}
	for part := range strings.SplitSeq(raw, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

// ruling is what a table says about a request, before any limit that counts.
func ruling(t *Table, path string, tokenIsGood bool, body int64) (*Route, int) {
	if !cleanPath(path) {
		return nil, 400
	}
	r := find(t, path)
	switch {
	case r == nil:
		return nil, 404
	case !r.Public && !tokenIsGood:
		return r, 401
	case body > r.MaxBody:
		return r, 413
	}
	return r, 0
}

func service(t *Table, name string) *Service {
	for i := range t.Services {
		if t.Services[i].Name == name {
			return &t.Services[i]
		}
	}
	return nil
}
