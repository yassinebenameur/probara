package worker

import (
	"crypto/tls"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/yassinebenameur/probara/shared/tlscert"
)

// tlsCapture records the TLS handshakes a driver completes on a tls.Config
// the checker hands it, for drivers that never expose their connection
// (MySQL, MongoDB). The snapshot lands in metrics_data.<type>.tls, the path
// shared/tlscert lists for the type.
//
// It hooks tls.Config.VerifyConnection, which crypto/tls calls after its own
// verification (and VerifyPeerCertificate) has passed, also under
// InsecureSkipVerify, and only for a handshake that got that far. The hook
// runs any VerifyConnection already set first and returns its answer, and
// never fails a handshake itself, so it neither weakens verification nor
// changes a check's outcome.
type tlsCapture struct {
	mu     sync.Mutex
	states []tls.ConnectionState
}

// tlsCaptureMax bounds what one check keeps: a replica-set driver opens a
// connection per member (and monitoring connections besides).
const tlsCaptureMax = 8

// hook installs the capture on cfg and returns it. A nil cfg (no TLS) stays
// nil. cfg must be the check's own config: drivers clone it per connection,
// and the clone carries the hook.
func (c *tlsCapture) hook(cfg *tls.Config) *tls.Config {
	if cfg == nil {
		return nil
	}
	prev := cfg.VerifyConnection
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if prev != nil {
			if err := prev(cs); err != nil {
				return err
			}
		}
		c.mu.Lock()
		if len(c.states) < tlsCaptureMax {
			c.states = append(c.states, cs)
		}
		c.mu.Unlock()
		return nil
	}
	return cfg
}

// info is the certificate snapshot to report: the first handshake whose SNI
// is preferredHost (the configured or seed host, so a replica set reports the
// same member's certificate every check instead of whichever answered
// first), else the first handshake. nil when none completed.
func (c *tlsCapture) info(preferredHost string) *tlscert.Info {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.states) == 0 {
		return nil
	}
	chosen := c.states[0]
	for _, cs := range c.states {
		if preferredHost != "" && strings.EqualFold(cs.ServerName, preferredHost) {
			chosen = cs
			break
		}
	}
	return certInfo(chosen, preferredHost)
}

// certInfo snapshots a completed handshake for metrics_data. The recorded
// server name is the SNI the client sent, else fallback (an IP-literal host
// sends no SNI).
func certInfo(cs tls.ConnectionState, fallback string) *tlscert.Info {
	name := cs.ServerName
	if name == "" {
		name = fallback
	}
	return tlscert.FromConnectionState(cs, name, time.Now())
}

// hostOnly strips a port from a host:port address; anything else comes back
// as given.
func hostOnly(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
