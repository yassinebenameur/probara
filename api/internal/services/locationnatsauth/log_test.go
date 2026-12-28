package locationnatsauth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

// The API reaches the broker with the platform login in NATS_URL. Starting the
// callout service must not write that login to the process output.
func TestStartKeepsPlatformPasswordOutOfTheLog(t *testing.T) {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, Username: "platform", Password: "s3cret-pass", NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go srv.Start()
	defer srv.Shutdown()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("NATS server did not start")
	}
	nc, err := nats.Connect(strings.Replace(srv.ClientURL(), "nats://", "nats://platform:s3cret-pass@", 1))
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer nc.Close()

	// The library's default logger writes to os.Stderr directly.
	path := filepath.Join(t.TempDir(), "stderr")
	capture, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	previous := os.Stderr
	os.Stderr = capture
	auth, err := newTestService(t, fakeAuthenticator{}).Start(nc)
	os.Stderr = previous
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := auth.Stop(); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if err := capture.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "s3cret-pass") {
		t.Errorf("startup output carries the platform password:\n%s", out)
	}
}
