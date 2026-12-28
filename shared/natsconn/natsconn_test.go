package natsconn

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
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
