package natsconn

import (
	"bytes"
	"errors"
	"log"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func TestReconnectLogHidesLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		opts  server.Options
		login string
	}{
		"password": {server.Options{Username: "platform", Password: "s3cret-pass"}, "platform:s3cret-pass@"},
		"token":    {server.Options{Authorization: "s3cret-pass"}, "s3cret-pass@"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.opts.Host, tc.opts.Port, tc.opts.NoLog, tc.opts.NoSigs = "127.0.0.1", -1, true, true
			srv, err := server.NewServer(&tc.opts)
			if err != nil {
				t.Fatalf("NewServer: %v", err)
			}
			go srv.Start()
			defer srv.Shutdown()
			if !srv.ReadyForConnections(5 * time.Second) {
				t.Fatal("NATS server did not start")
			}
			address := srv.Addr().String()
			nc, err := Connect("nats://" + tc.login + address)
			if err != nil {
				t.Fatalf("Connect: %v", err)
			}
			defer nc.Close()
			if !nc.IsConnected() {
				t.Fatal("not connected")
			}

			var out bytes.Buffer
			previous := log.Writer()
			log.SetOutput(&out)
			defer log.SetOutput(previous)
			nc.Opts.ReconnectedCB(nc)

			if got := out.String(); !strings.Contains(got, "nats: reconnected to "+address) || strings.Contains(got, "s3cret") {
				t.Errorf("reconnect log = %q, want only the address %s", got, address)
			}
		})
	}
}

// A password with an unescaped "/" makes the URL unparsable. The error is
// logged at startup, so it must not quote the URL or any part of the password.
func TestConnectErrorHidesPassword(t *testing.T) {
	for _, natsURL := range []string{
		"nats://platform:s3cret/pass@nats:4222",
		"nats://platform:s3cret%zz@nats:4222",
		"nats://platform:s3cret pass@nats:4222",
		"nats://platform:s3cret@nats:42x2",
		"nats://nats:4222,nats://platform:s3cret/pass@nats2:4222",
	} {
		_, err := Connect(natsURL)
		if !errors.Is(err, ErrInvalidURL) {
			t.Errorf("Connect(%q) error = %v, want ErrInvalidURL", natsURL, err)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("Connect(%q) error quotes the password: %v", natsURL, err)
		}
	}
}

// A login refused for a while (an auth callout whose API or database is down)
// must not end the connection: it comes back once the login is accepted again.
func TestReconnectSurvivesRefusedLogins(t *testing.T) {
	start := func(port int, password string) *server.Server {
		srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: port, Username: "platform", Password: password, NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		go srv.Start()
		if !srv.ReadyForConnections(5 * time.Second) {
			t.Fatal("NATS server did not start")
		}
		return srv
	}
	stop := func(srv *server.Server) {
		srv.Shutdown()
		srv.WaitForShutdown()
	}

	srv := start(-1, "right")
	port := srv.Addr().(*net.TCPAddr).Port
	refused := make(chan struct{}, 100)
	nc, err := Connect("nats://platform:right@"+srv.Addr().String(),
		nats.ReconnectWait(20*time.Millisecond),
		nats.ErrorHandler(func(_ *nats.Conn, _ *nats.Subscription, err error) {
			if errors.Is(err, nats.ErrAuthorization) {
				select {
				case refused <- struct{}{}:
				default:
				}
			}
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()

	stop(srv)
	srv = start(port, "other")
	for range 3 {
		select {
		case <-refused:
		case <-time.After(5 * time.Second):
			t.Fatalf("no further login attempt; connection is %s", nc.Status())
		}
	}
	stop(srv)
	srv = start(port, "right")
	defer stop(srv)
	for deadline := time.Now().Add(5 * time.Second); !nc.IsConnected(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not reconnected after the login was accepted again: %s", nc.Status())
		}
	}
}
