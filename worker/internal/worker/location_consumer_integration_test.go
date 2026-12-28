//go:build !unit

package worker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/yassinebenameur/probara/shared/config"
	"github.com/yassinebenameur/probara/shared/logger"
	"github.com/yassinebenameur/probara/shared/metrics"
	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/queue"
)

// locationWorkerFixture is a broker with the platform's streams and a
// location worker that has not been started.
func locationWorkerFixture(t *testing.T, jobStream string) (*Worker, *nats.Conn, jetstream.JetStream, *config.WorkerConfig) {
	t.Helper()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)

	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(t.Context(), jetstream.StreamConfig{
		Name: "CHECK_JOBS", Subjects: []string{"check.jobs", "check.jobs.>"}, Retention: jetstream.WorkQueuePolicy,
	}); err != nil {
		t.Fatal(err)
	}

	cfg := &config.WorkerConfig{
		LocationID:         uuid.NewString(),
		LocationCredential: base64.RawURLEncoding.EncodeToString(make([]byte, 32)),
		CheckJobStream:     jobStream,
		CheckJobSubject:    "check.jobs",
		CheckResultStream:  models.CheckResultStream,
		CheckResultSubject: models.CheckResultSubject,
		WorkerConcurrency:  1,
	}
	qc, err := queue.NewClient(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(qc.Close)
	return NewWorker(cfg, logger.New("worker-test", "error"), metrics.NewRegistry("worker"), qc), nc, js, cfg
}

// The docs tell operators to start a location's worker and wait for its
// heartbeat before assigning monitors. The scheduler creates the durable only
// with the first job, so until then the worker has to stay up, beat, and pick
// the job up once it exists.
func TestLocationWorkerWaitsForItsFirstJob(t *testing.T) {
	w, nc, js, cfg := locationWorkerFixture(t, "CHECK_JOBS")
	beats, err := nc.SubscribeSync(models.LocationHeartbeatSubject)
	if err != nil {
		t.Fatal(err)
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}

	stopped := make(chan error, 1)
	go func() { stopped <- w.Start() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := w.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})

	if _, err := beats.NextMsg(5 * time.Second); err != nil {
		select {
		case err := <-stopped:
			t.Fatalf("worker stopped without a consumer: %v", err)
		default:
			t.Fatalf("no heartbeat while waiting for a consumer: %v", err)
		}
	}

	// What the scheduler does with the location's first job. An unparsable
	// one is enough: the worker acks and drops it.
	subject := models.CheckJobSubjectForLocation(cfg.CheckJobSubject, cfg.LocationID)
	name := models.CheckJobConsumerForLocation(cfg.LocationID)
	consumer, err := js.CreateConsumer(t.Context(), "CHECK_JOBS", jetstream.ConsumerConfig{
		Name: name, Durable: name, FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.Publish(t.Context(), subject, []byte("not a job")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		info, err := consumer.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.AckFloor.Consumer == 1 {
			return
		}
		if time.Now().After(deadline) {
			state, _ := json.Marshal(info)
			t.Fatalf("job not taken from the new consumer: %s", state)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Only a missing durable is worth waiting for. A wrong stream name never
// heals, so the worker stops instead of heartbeating as if it could work.
func TestLocationWorkerStopsOnBrokenSetup(t *testing.T) {
	w, _, _, _ := locationWorkerFixture(t, "NO_SUCH_STREAM")
	stopped := make(chan error, 1)
	go func() { stopped <- w.Start() }()
	select {
	case err := <-stopped:
		if err == nil || !strings.Contains(err.Error(), "failed to initialize consumer") {
			t.Fatalf("Start() = %v, want a consumer error", err)
		}
	case <-time.After(15 * time.Second):
		_ = w.Shutdown(context.Background())
		t.Fatal("worker kept running against a stream that does not exist")
	}
}
