// Package gatetest runs a gateway in virtual time between customers and services that misbehave.
// Services close the connection before, in the middle of and after an answer, customers send
// messages that can be read in two ways, tables change while requests are on their way, and the
// gateway is stopped in the middle of it. The package knows what every service has really
// received, and compares it with what the customer was told.
//
// It doesn't contain a gateway that you could use. You write a New, and Suite tests it.
package gatetest

import (
	"context"
	"net"
	"time"
)

// Table is everything that teams can change while the gateway is running.
type Table struct {
	Version  int
	Services []Service
	Routes   []Route
	Limit    Limit // for each customer, over all routes
}

// Service is a name for a few instances that all do the same.
type Service struct {
	Name      string
	Instances []string // addresses for Config.Dial
	MaxOpen   int      // requests that may be open at this service at the same time
}

// Route says what happens to the requests below a prefix. The longest prefix wins.
type Route struct {
	Prefix  string        // begins and ends with "/"
	Service string        // the name of a Service
	Public  bool          // nobody asks who it is
	Strip   string        // this beginning of Prefix is cut off for the service, "" for nothing
	Timeout time.Duration // from the first byte to the service until the header of its answer, all attempts together
	MaxBody int64         // bytes of the request
}

// Limit is a bucket with Burst tokens that gets PerSecond new ones. PerSecond 0: no limit.
type Limit struct {
	PerSecond float64
	Burst     int
}

// Config is what a gateway needs from outside.
type Config struct {
	// Dial opens a connection to an instance. It's the only way to the services.
	Dial func(ctx context.Context, instance string) (net.Conn, error)

	// Check says whose token this is. It's expensive, so remember the answer, but not longer
	// than a minute and never beyond until.
	Check func(token string) (customer string, until time.Time, err error)

	// Log gets exactly one record for each request that was answered.
	Log func(Record)

	Table Table
}

// Record is one line of the log.
type Record struct {
	ID       string // the X-Request-Id that the service and the customer got
	Table    int    // the version of the table by which this request was decided
	Customer string // "" if nobody has asked
	Status   int    // what the customer got
	Attempts int    // how many instances have got at least a byte of this request
}

// Gateway is what you build.
type Gateway interface {
	// Serve answers customers until Shutdown is called. Then it returns.
	Serve(l net.Listener) error

	// Load replaces the table. A request is decided by one table from beginning to end. If the
	// new table is wrong, Load returns an error and the old one stays. The gateway must not
	// change t, and the caller may change it as soon as Load has returned.
	Load(t Table) error

	// Shutdown closes the listener, lets open requests end, and closes all connections. When
	// ctx ends, it doesn't wait any longer.
	Shutdown(ctx context.Context) error
}

// New makes a gateway.
type New func(Config) (Gateway, error)

// SentHeader is in each answer that comes from the gateway itself and not from a service. "no"
// means that no service has got a single byte of the request, so everybody may repeat it.
// "maybe" means that nobody knows whether it was carried out.
const SentHeader = "X-Gateway-Sent"
