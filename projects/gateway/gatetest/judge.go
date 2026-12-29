package gatetest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// judge compares what the services have received with what the customers were told.
func (w *world) judge(o Options) {
	w.mu.Lock()
	defer w.mu.Unlock()
	byID := map[string]Record{}
	for _, r := range w.records {
		if _, twice := byID[r.ID]; twice || r.ID == "" {
			w.errs = append(w.errs, fmt.Sprintf("there are two records with the ID %q in the log", r.ID))
			return
		}
		byID[r.ID] = r
	}
	visits := map[string][]*visit{}
	ids := map[string]string{}
	for _, v := range w.seen {
		trace, id := v.msg.get("X-Trace"), v.msg.all("X-Request-Id")
		visits[trace] = append(visits[trace], v)
		if len(id) != 1 {
			w.errs = append(w.errs, fmt.Sprintf("%s got %s %s with the X-Request-Ids %q. There should be one", v.instance, v.msg.method, v.msg.target, id))
			return
		}
		if other, ok := ids[id[0]]; ok && other != trace {
			w.errs = append(w.errs, fmt.Sprintf("two different requests have the X-Request-Id %q", id[0]))
			return
		}
		ids[id[0]] = trace
	}
	answers := 0
	for _, c := range w.calls {
		w.rep.Requests++
		if c.status != 0 {
			w.rep.Answered++
			answers++
		}
		if err := w.one(c, visits[c.trace], byID); err != "" {
			w.errs = append(w.errs, w.describe(c, visits[c.trace])+err)
			return
		}
	}
	if o.Level != "readers" && len(w.records) < answers {
		w.errs = append(w.errs, fmt.Sprintf("customers got %d answers, but the log has %d records", answers, len(w.records)))
	}
	for _, s := range w.tables[0].Services {
		if o.Level == "limits" && w.most[s.Name] > s.MaxOpen {
			w.errs = append(w.errs, fmt.Sprintf("%s had %d open requests at the same time. MaxOpen is %d", s.Name, w.most[s.Name], s.MaxOpen))
		}
	}
	for text, times := range w.checks {
		// One token may be checked again after a minute, and a few times if requests come together.
		if minutes := int(times[len(times)-1].Sub(times[0]).Minutes()) + 1; w.tokens[text] != nil && w.tokens[text].until.Sub(w.start) > 10*time.Minute &&
			w.tokens[text].revoked.IsZero() && len(times) > 4*minutes {
			w.errs = append(w.errs, fmt.Sprintf("the same good token was checked %d times in %d minutes", len(times), minutes))
			return
		}
	}
}

func (w *world) describe(c *call, visits []*visit) string {
	var b strings.Builder
	what := "no token"
	if t := c.token; t != nil {
		what = "a token of " + t.customer
		if t.wrong {
			what = "a wrong token"
		}
	}
	fmt.Fprintf(&b, "[%s] %s %s, sent at %s with %s and %d bytes; the service's plan: %s\n", c.trace, c.method, c.path, w.clock(c.began), what, len(c.body), c.plan)
	for _, f := range c.header[min(3, len(c.header)):] {
		fmt.Fprintf(&b, "  the customer added %s: %s\n", f.name, f.value)
	}
	for _, v := range visits {
		did := "not carried out"
		if v.carriedOut {
			did = "carried out"
		}
		fmt.Fprintf(&b, "  %s got %s %s at %s, %s\n", v.instance, v.msg.method, v.msg.target, w.clock(v.at), did)
	}
	switch {
	case c.leaves > 0:
		fmt.Fprintf(&b, "  the customer left at %s\n", w.clock(c.ended))
	case c.status == 0:
		fmt.Fprintf(&b, "  at %s, the customer got no answer: %v\n", w.clock(c.ended), c.why)
	default:
		from := "a service"
		if s := c.got.Values(SentHeader); len(s) > 0 {
			from = fmt.Sprintf("the gateway, %s: %s", SentHeader, strings.Join(s, ","))
		}
		fmt.Fprintf(&b, "  at %s, the customer got %d from %s\n", w.clock(c.ended), c.status, from)
	}
	b.WriteString("=> ")
	return b.String()
}

func repeatable(method string) bool { return method != "POST" && method != "PATCH" }

// one returns what's wrong with one request, or "".
func (w *world) one(c *call, visits []*visit, byID map[string]Record) string {
	if len(visits) > 1 {
		w.rep.Repeated++
	}
	// True for every request, whatever the gateway has decided.
	switch {
	case !repeatable(c.method) && len(visits) > 1:
		return fmt.Sprintf("a %s was sent to %d instances. It may only be sent again if no byte of it has reached a service", c.method, len(visits))
	case len(visits) > 2:
		return fmt.Sprintf("it was sent %d times. Twice is the most", len(visits))
	}
	for _, v := range visits {
		if v.whole && v.msg.method != c.method {
			return fmt.Sprintf("the service got the method %s", v.msg.method)
		}
	}
	if c.leaves > 0 {
		for _, v := range visits {
			if c.body != "" && v.at.After(c.ended) {
				continue // while nobody reads the body, a server can hardly notice that the customer has left
			}
			if v.left.IsZero() || v.left.Sub(c.ended) > time.Second {
				return "the customer has left, but the request is still open at the service a second later"
			}
		}
		return ""
	}
	if c.status == 0 {
		if strings.HasPrefix(c.plan, "half") && len(visits) > 0 {
			return "" // the customer knows that something is missing
		}
		if !c.stopping {
			return "every request needs an answer"
		}
		if len(visits) > 0 {
			return "the gateway was stopped, and this request got no answer although it had reached a service"
		}
		return ""
	}
	id := c.got.Values("X-Request-Id")
	if len(id) != 1 {
		return fmt.Sprintf("the answer has %d X-Request-Ids", len(id))
	}
	rec, ok := byID[id[0]]
	if !ok {
		return fmt.Sprintf("there's no record with the ID %q in the log", id[0])
	}
	if rec.Status != c.status {
		return fmt.Sprintf("the log says %d", rec.Status)
	}
	if rec.Table < c.oldest || rec.Table > c.newest {
		return fmt.Sprintf("the log says that table %d has decided this. Tables %d to %d were in use", rec.Table, c.oldest, c.newest)
	}
	t := &w.tables[rec.Table]
	sent := c.got.Values(SentHeader)
	own := len(sent) > 0 // the answer comes from the gateway itself
	if own && (len(sent) != 1 || sent[0] != "no" && sent[0] != "maybe") {
		return fmt.Sprintf("%s is %q", SentHeader, sent)
	}
	if own && sent[0] == "no" && len(visits) > 0 {
		return fmt.Sprintf("the gateway says that no service has got it, but %s has", visits[0].instance)
	}
	if rec.Attempts < len(visits) || rec.Attempts > 2 {
		return fmt.Sprintf("the log says %d attempts, and %d instances have got it", rec.Attempts, len(visits))
	}

	good, sure := w.valid(c)
	route, status := ruling(t, c.path, good, int64(len(c.body)))
	if !sure && route != nil && !route.Public {
		if c.status == 401 {
			good, status = false, 401
		} else {
			good = true
			route, status = ruling(t, c.path, good, int64(len(c.body)))
		}
	}
	if status != 0 {
		w.rep.Refused++
		if status == 413 && c.chunked && c.status == 502 && own && sent[0] == "no" && !w.steady(c, service(t, route.Service)) {
			return "" // the size only shows while it's read, and nobody was there to read it
		}
		if c.status != status || !own {
			return fmt.Sprintf("by table %d, the gateway has to answer with %d itself", rec.Table, status)
		}
		for _, v := range visits {
			if status != 413 || v.whole {
				return fmt.Sprintf("this has to be refused with %d, and %s has got it all the same", status, v.instance)
			}
		}
		return ""
	}
	who := ""
	if !route.Public {
		who = c.token.customer
	}
	if rec.Customer != who {
		return fmt.Sprintf("the log says that the customer is %q. It's %q", rec.Customer, who)
	}
	s := service(t, route.Service)
	for _, v := range visits {
		if v.service != route.Service || !slices.Contains(s.Instances, v.instance) {
			return fmt.Sprintf("by table %d, %s belongs to %s with the instances %v", rec.Table, c.path, route.Service, s.Instances)
		}
		if text := w.arrived(c, v, route, who, id[0]); text != "" {
			return text
		}
	}
	if !own {
		return w.returned(c, visits)
	}
	return w.excuse(c, visits, route, s, rec.Attempts)
}

// valid says whether the token was good at that time, and whether that's certain.
func (w *world) valid(c *call) (good, sure bool) {
	t := c.token
	switch {
	case t == nil || t.wrong || !c.began.Before(t.until):
		return false, true
	case !c.ended.Before(t.until):
		return false, false
	case t.revoked.IsZero() || c.ended.Before(t.revoked):
		return true, true
	case c.began.Sub(t.revoked) > time.Minute:
		return false, true
	}
	return false, false // a gateway may remember for a minute
}

// These belong to one connection, or to the gateway. All others have to arrive as they were sent.
var ours = []string{"Connection", "Keep-Alive", "Proxy-Authorization", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
	"X-Customer", "X-Request-Id", "X-Forwarded-For", "Content-Length", "Host", "Authorization"}

func (w *world) arrived(c *call, v *visit, route *Route, customer, id string) string {
	target := strings.TrimPrefix(c.path, route.Strip)
	if c.query != "" {
		target += "?" + c.query
	}
	m := v.msg
	if m.target != target {
		return fmt.Sprintf("%s should have got the target %q", v.instance, target)
	}
	if v.whole && string(m.body) != c.body {
		return fmt.Sprintf("%s got another body, with %d bytes", v.instance, len(m.body))
	}
	if got := m.all("X-Request-Id"); got[0] != id {
		return fmt.Sprintf("the service got the X-Request-Id %q, and the customer %q", got[0], id)
	}
	want := []string{customer}
	if customer == "" {
		want = nil
	}
	if got := m.all("X-Customer"); !slices.Equal(got, want) {
		return fmt.Sprintf("%s got X-Customer %q, and it should be %q", v.instance, got, want)
	}
	if got := m.all("X-Forwarded-For"); !slices.Equal(got, []string{c.ip}) {
		return fmt.Sprintf("%s got X-Forwarded-For %q. The customer has the address %s", v.instance, got, c.ip)
	}
	for _, name := range []string{"Authorization", "Keep-Alive", "Proxy-Authorization", "Te", "Upgrade"} {
		if got := m.all(name); len(got) > 0 {
			return fmt.Sprintf("%s got %s: %q. That's only for the gateway", v.instance, name, got)
		}
	}
	listed := map[string]bool{} // what the customer has declared as belonging to this connection
	was, is := map[string][]string{}, map[string][]string{}
	for _, f := range c.header {
		if f.name == "Connection" {
			for x := range strings.SplitSeq(f.value, ",") {
				listed[http.CanonicalHeaderKey(strings.TrimSpace(x))] = true
			}
		}
	}
	collect := func(to map[string][]string, h []field) {
		for _, f := range h {
			if name := http.CanonicalHeaderKey(f.name); !slices.Contains(ours, name) && !listed[name] && name != "X-Trace" && name != "X-Plan" {
				to[name] = append(to[name], f.value)
			}
		}
	}
	collect(was, c.header)
	collect(is, m.header)
	for name, v := range was {
		if !slices.Equal(is[name], v) {
			return fmt.Sprintf("the customer has sent %s: %q, and the service got %q", name, v, is[name])
		}
	}
	for name, v := range is {
		if _, ok := was[name]; !ok && name != "Via" {
			return fmt.Sprintf("the service got %s: %q, which the customer hasn't sent", name, v)
		}
	}
	return ""
}

// returned compares the answer of a service with what the customer got.
func (w *world) returned(c *call, visits []*visit) string {
	if len(visits) == 0 {
		return "this looks like the answer of a service, but no service has got the request (is " + SentHeader + " missing?)"
	}
	v := visits[len(visits)-1]
	if v.answer == nil {
		if c.cut != nil && strings.HasPrefix(c.plan, "half") {
			return "" // the customer sees that something is missing
		}
		if c.cut == nil {
			return fmt.Sprintf("the service has never finished its answer, and the customer can't see that: the %d bytes look complete", len(c.content))
		}
		return "the service hasn't answered, and the customer got something"
	}
	switch {
	case c.cut != nil:
		return fmt.Sprintf("the service has answered completely, and the customer got only a part: %v", c.cut)
	case c.status != v.answer.status || c.content != v.answer.body:
		return fmt.Sprintf("the service has answered with %d and %d bytes, and the customer got %d bytes, or other ones", v.answer.status, len(v.answer.body), len(c.content))
	}
	want := map[string][]string{}
	for _, f := range v.answer.header {
		want[f.name] = append(want[f.name], f.value)
	}
	for name, v := range want {
		if !slices.Equal(c.got.Values(name), v) {
			return fmt.Sprintf("the service has answered with %s: %q, and the customer got %q", name, v, c.got.Values(name))
		}
	}
	return ""
}

// excuse says whether the gateway may answer itself although the table lets the request pass.
func (w *world) excuse(c *call, visits []*visit, route *Route, s *Service, attempts int) string {
	w.rep.Unknown++
	took, steady := c.ended.Sub(c.began), w.steady(c, s)
	plan, mode, _ := strings.Cut(c.plan, "/")
	if took > route.Timeout+500*time.Millisecond {
		return fmt.Sprintf("it took %v. The time limit is %v", took, route.Timeout)
	}
	switch c.status {
	case 429:
		return "nobody has used up a limit"
	case 503:
		return fmt.Sprintf("%s never had more than %d open requests, and %d are allowed", s.Name, w.most[s.Name], s.MaxOpen)
	case 504:
		if took < route.Timeout-100*time.Millisecond {
			return fmt.Sprintf("a 504 means that the time is over, and only %v have passed", took)
		}
		if plan == "hang" || !steady {
			return ""
		}
		return "the service hasn't been that slow"
	case 502:
	default:
		return fmt.Sprintf("the gateway should have passed this on, and not answered with %d", c.status)
	}
	switch {
	case len(visits) == 0 && c.got.Get(SentHeader) != "no":
		if !steady {
			return "no instance could be reached, so the answer has to say \"no\", and the customer may try again"
		}
		return "" // it was written into a connection that the service had just closed
	case !steady:
		return ""
	case len(visits) == 0 && c.got.Get(SentHeader) == "no":
		return "at least one instance was up all the time, and nothing had been sent yet. Try another one"
	case slices.Contains([]string{"leave", "done-leave", "reset", "half-head", "half-body", "half-chunk", "rubbish"}, plan):
		certain := plan == "leave" || plan == "done-leave" || plan == "reset"
		if mode == "once" && certain && (c.method == "GET" || c.method == "HEAD") && attempts < 2 {
			return fmt.Sprintf("a %s may be repeated, and the second attempt would have worked", c.method)
		}
		return ""
	}
	return "the service would have answered"
}
