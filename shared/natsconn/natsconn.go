// Package natsconn opens NATS connections for every service.
//
// NATS_URL carries the platform login (or a location's credential), and
// nats.go puts the whole URL into parse errors and ConnectedUrl. Connect
// through this package and log Address, so the login never reaches a log.
package natsconn

import (
	"errors"
	"log"
	"net/url"
	"time"

	"github.com/nats-io/nats.go"
)

// ErrInvalidURL replaces the parse error of a malformed NATS URL. That error
// quotes the URL, and its cause can quote part of the password, so neither is
// wrapped.
var ErrInvalidURL = errors.New("the NATS URL is not valid (check the host and port, and percent-encode special characters in the password)")

// Connect dials natsURL and keeps the connection retrying forever. The
// nats.go default gives up after 60 attempts (~2 minutes) and leaves the
// connection permanently CLOSED: consumers and live updates stop until the
// pod restarts, even though NATS is back.
func Connect(natsURL string, opts ...nats.Option) (*nats.Conn, error) {
	nc, err := nats.Connect(natsURL, append(baseOptions(), opts...)...)
	var parseErr *url.Error
	if errors.As(err, &parseErr) {
		return nil, ErrInvalidURL
	}
	return nc, err
}

// Address is the server a connection uses, without the login.
func Address(nc *nats.Conn) string {
	return nc.ConnectedAddr()
}

func baseOptions() []nats.Option {
	return []nats.Option{
		nats.RetryOnFailedConnect(true),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
		// Without it nats.go closes the connection for good when a server
		// refuses the login twice in a row, whatever MaxReconnects says. A
		// location worker logs in through the API's auth callout and again
		// every hour, so a short API or database outage would do that.
		nats.IgnoreAuthErrorAbort(),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Printf("nats: disconnected: %v", err)
		}),
		nats.ReconnectHandler(func(nc *nats.Conn) {
			log.Printf("nats: reconnected to %s", Address(nc))
		}),
		nats.ClosedHandler(func(_ *nats.Conn) {
			log.Printf("nats: connection permanently closed")
		}),
	}
}
