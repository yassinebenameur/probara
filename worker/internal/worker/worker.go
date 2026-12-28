package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"github.com/yassinebenameur/probara/shared/config"
	"github.com/yassinebenameur/probara/shared/locationauth"
	"github.com/yassinebenameur/probara/shared/logger"
	"github.com/yassinebenameur/probara/shared/metrics"
	"github.com/yassinebenameur/probara/shared/models"
	"github.com/yassinebenameur/probara/shared/queue"
	"github.com/yassinebenameur/probara/shared/secrets"
)

const checkJobStreamMaxAge = 24 * time.Hour
const consumerRestartBackoff = 2 * time.Second

// checkProgressInterval is how often a running check job tells JetStream it
// is still being worked on (msg.InProgress). It must stay well under the
// check-job consumer's AckWait (30s, the shared/queue ConsumerOptions
// default): without it a check that outlives AckWait (a synthetic_browser
// journey, an INVITE with hold and teardown) is redelivered to a second
// worker while the first is still running it.
const checkProgressInterval = 10 * time.Second

// checkProgressGrace bounds the heartbeat past the job's own timeout (teardown,
// publish retries), so a wedged checker stops pinning its message and AckWait
// redelivery takes over again.
const checkProgressGrace = 30 * time.Second

// sideEffectPublishBackoff is the wait before each in-place publish retry of
// a side-effecting check's result; sideEffectPublishAttemptTimeout bounds one
// attempt. Worst case ~27s, inside the worker's 30s shutdown budget.
var sideEffectPublishBackoff = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

const sideEffectPublishAttemptTimeout = 5 * time.Second

// maxSideEffectTestChecks bounds the side-effecting test checks (a SIP test
// call's Test) one worker runs at once. Scheduled checks are already bounded
// by WORKER_CONCURRENCY, but test checks arrive on a core-NATS request/reply
// subscription that starts one goroutine per request, so without this a burst
// of Test clicks would place an unbounded number of concurrent real calls. A
// full bound refuses the test rather than queueing it, and scheduled checks
// never share it, so a test flood cannot make a scheduled check fail.
const maxSideEffectTestChecks = 16

// errSideEffectTestChecksFull is the test-check reply when every
// maxSideEffectTestChecks slot is taken. Nothing is dialed or published.
const errSideEffectTestChecksFull = "sip_call: too many test calls running on this worker; try again"

// resultPublisher is the minimal publishing surface the worker needs to hand
// results back to the platform. Satisfied by *queue.Client and test spies.
type resultPublisher interface {
	PublishJSON(ctx context.Context, subject string, v interface{}, headers map[string][]string) error
}

// Worker represents the worker service
type Worker struct {
	config  *config.WorkerConfig
	logger  *logger.Logger
	metrics *metrics.Registry
	queue   *queue.Client
	results resultPublisher
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	// Checker registry for extensible monitor types
	checkerRegistry *CheckerRegistry

	// Decrypts secret config fields (DB passwords, …) just before a check
	// runs; configs travel encrypted through the DB and NATS.
	secretsEncryptor secrets.Encryptor

	// Passive monitor types that don't need active checking
	passiveTypes map[string]bool

	// Metrics
	jobsTotal           *prometheus.CounterVec
	jobDuration         *prometheus.HistogramVec
	httpRequestDuration *prometheus.HistogramVec
	httpErrors          *prometheus.CounterVec
	natsAckTotal        prometheus.Counter
	natsNakTotal        prometheus.Counter
	resultPublishErrors prometheus.Counter
	sideEffectSkipped   *prometheus.CounterVec
	sideEffectAbandoned *prometheus.CounterVec
	// sideEffectInterrupted counts side-effecting results the worker's own
	// shutdown produced, acked and never published.
	sideEffectInterrupted *prometheus.CounterVec
	// sideEffectTestRejected counts side-effecting test checks refused
	// because every sideEffectTestSlots slot was taken.
	sideEffectTestRejected *prometheus.CounterVec

	// sideEffectTestSlots holds one token per side-effecting test check in
	// flight (capacity maxSideEffectTestChecks).
	sideEffectTestSlots chan struct{}

	// Zero values use checkProgressInterval / sideEffectPublishBackoff;
	// tests shrink them.
	progressInterval    time.Duration
	publishRetryBackoff []time.Duration
}

// NewWorker creates a new worker instance
func NewWorker(cfg *config.WorkerConfig, log *logger.Logger, metricsRegistry *metrics.Registry, queueClient *queue.Client) *Worker {
	ctx, cancel := context.WithCancel(context.Background())

	w := &Worker{
		config:           cfg,
		logger:           log,
		metrics:          metricsRegistry,
		queue:            queueClient,
		results:          queueClient,
		ctx:              ctx,
		cancel:           cancel,
		secretsEncryptor: secrets.NoOpEncryptor{},
		checkerRegistry:  NewDefaultRegistry(cfg.MaxBodySizeBytes, cfg.HTTPBlockPrivateIPs, cfg.HTTPAllowedCIDRs, cfg.SyntheticArtifactsDir),
		passiveTypes:     map[string]bool{},

		sideEffectTestSlots: make(chan struct{}, maxSideEffectTestChecks),
	}
	for _, t := range models.PassiveMonitorTypes {
		w.passiveTypes[t] = true
	}

	// Initialize metrics
	w.jobsTotal = metricsRegistry.NewCounter(
		"jobs_total",
		"Total number of executed jobs per status",
		[]string{"status"},
	)
	w.jobDuration = metricsRegistry.NewHistogram(
		"job_duration_seconds",
		"Duration of job processing including HTTP and DB",
		[]string{"status"},
		nil,
	)
	w.httpRequestDuration = metricsRegistry.NewHistogram(
		"http_request_duration_seconds",
		"HTTP request latency only",
		[]string{},
		nil,
	)
	w.httpErrors = metricsRegistry.NewCounter(
		"http_errors_total",
		"HTTP error count breakdown",
		[]string{"reason"},
	)
	natsAckCounter := metricsRegistry.NewCounter(
		"nats_ack_total",
		"Total number of NATS messages acknowledged",
		[]string{},
	)
	w.natsAckTotal = natsAckCounter.With(prometheus.Labels{})

	natsNakCounter := metricsRegistry.NewCounter(
		"nats_nak_total",
		"Total number of NATS messages negatively acknowledged",
		[]string{},
	)
	w.natsNakTotal = natsNakCounter.With(prometheus.Labels{})

	resultPublishErrorsCounter := metricsRegistry.NewCounter(
		"result_publish_errors_total",
		"Total number of check result publish errors",
		[]string{},
	)
	w.resultPublishErrors = resultPublishErrorsCounter.With(prometheus.Labels{})

	w.sideEffectSkipped = metricsRegistry.NewCounter(
		"side_effect_redelivery_skipped_total",
		"Redelivered side-effecting check jobs acked without running (at-most-once)",
		[]string{"type"},
	)
	w.sideEffectAbandoned = metricsRegistry.NewCounter(
		"side_effect_result_abandoned_total",
		"Side-effecting check results dropped after every publish retry failed",
		[]string{"type"},
	)
	w.sideEffectInterrupted = metricsRegistry.NewCounter(
		"side_effect_result_interrupted_total",
		"Side-effecting checks interrupted by worker shutdown, acked without publishing",
		[]string{"type"},
	)
	w.sideEffectTestRejected = metricsRegistry.NewCounter(
		"test_check_side_effect_rejected_total",
		"Side-effecting test checks refused because the worker's test-check bound was full",
		[]string{"type"},
	)

	// SIP test calls: whether this worker places them (SIP_CALL_ENABLED,
	// off by default on private-location workers, which also gates their
	// media) and to which numbers (SIP_CALL_ALLOWED_DESTINATIONS), plus the
	// post-call linger and media counters.
	if checker, err := w.checkerRegistry.Get("sip"); err == nil {
		if sip, ok := checker.(*SIPChecker); ok {
			sip.ConfigureCalls(cfg.SIPCallEnabled, cfg.SIPCallAllowedDestinations)
			lingers := metricsRegistry.NewCounter(
				"sip_linger_total",
				"SIP test-call lingers by outcome (late answers BYE'd, unanswered BYEs sent again, late provisionals CANCELled, quiet)",
				[]string{"outcome"},
			)
			dropped := metricsRegistry.NewCounter(
				"sip_linger_dropped_total",
				"SIP test-call flows closed without a linger because every linger slot was taken",
				[]string{},
			).With(prometheus.Labels{})
			sip.ConfigureCallMetrics(
				func(outcome string) { lingers.With(prometheus.Labels{"outcome": outcome}).Inc() },
				dropped.Inc,
			)
			sessions := metricsRegistry.NewCounter(
				"sip_media_sessions_total",
				"SIP test calls with call.media, by media status (measured, truncated, refused, unusable_answer, not_held, interrupted)",
				[]string{"outcome"},
			)
			refused := metricsRegistry.NewCounter(
				"sip_media_refused_total",
				"SIP test calls whose far-end media address the worker refused to send to, by reason",
				[]string{"reason"},
			)
			rxDropped := metricsRegistry.NewCounter(
				"sip_media_rx_dropped_total",
				"Inbound RTP packets of SIP test calls left out of the analysis (invalid, foreign source, record cap overflow)",
				[]string{"reason"},
			)
			unreliable := metricsRegistry.NewCounter(
				"sip_media_unreliable_total",
				"SIP test calls whose media timing the worker could not trust (late sender, slow goroutine scheduling); quality not judged",
				[]string{},
			).With(prometheus.Labels{})
			unconfirmed := metricsRegistry.NewCounter(
				"sip_call_teardown_unconfirmed_total",
				"SIP test calls whose BYE went unconfirmed, by whether the far end kept sending audio after it",
				[]string{"evidence"},
			)
			sip.ConfigureMediaMetrics(sipMediaCounters{
				session:    func(status string) { sessions.With(prometheus.Labels{"outcome": status}).Inc() },
				refused:    func(reason string) { refused.With(prometheus.Labels{"reason": reason}).Inc() },
				rxDropped:  func(reason string, n int) { rxDropped.With(prometheus.Labels{"reason": reason}).Add(float64(n)) },
				unreliable: unreliable.Inc,
				teardownUnconfirmed: func(evidence string) {
					unconfirmed.With(prometheus.Labels{"evidence": evidence}).Inc()
				},
			})
		}
	}

	return w
}

// ConfigureEncryption wires the encryptor used to decrypt secret monitor
// config fields. Without it the worker falls back to a NoOpEncryptor, which
// passes plaintext through but refuses ciphertext envelopes.
func (w *Worker) ConfigureEncryption(encryptor secrets.Encryptor) {
	if encryptor != nil {
		w.secretsEncryptor = encryptor
	}
}

// RegisterChecker registers a custom checker for a monitor type
func (w *Worker) RegisterChecker(monitorType string, checker Checker) {
	w.checkerRegistry.Register(monitorType, checker)
}

// jobFilterSubject returns the per-location subject this worker consumes.
func (w *Worker) jobFilterSubject() string {
	if w.config.LocationID == "" {
		return models.CheckJobSubjectDefault(w.config.CheckJobSubject)
	}
	return models.CheckJobSubjectForLocation(w.config.CheckJobSubject, w.config.LocationID)
}

// consumerName returns this worker fleet's durable consumer name. Each
// location gets its own durable (with a matching filter subject); the default
// fleet's name is suffixed too, so it can never collide with the legacy
// filterless consumer the scheduler deletes on upgrade.
func (w *Worker) consumerName() string {
	if w.config.LocationID == "" {
		return w.config.NATSConsumerName + "-default"
	}
	return models.CheckJobConsumerForLocation(w.config.LocationID)
}

// testCheckSubject returns the request-reply subject for ephemeral test
// checks served by this worker fleet.
func (w *Worker) testCheckSubject() (subject, queueGroup string) {
	if w.config.LocationID == "" {
		return models.TestCheckSubject, "workers"
	}
	return models.TestCheckSubjectForLocation(w.config.LocationID), "workers-loc-" + w.config.LocationID
}

// locationConsumerPoll is how often a location worker without a durable looks
// for it. Short, because the first job is already queued by then and carries a
// deadline of twice its monitor's timeout.
const locationConsumerPoll = 2 * time.Second

// awaitLocationConsumer polls until the scheduler has created this location's
// durable. It returns nil only when ctx ends.
func (w *Worker) awaitLocationConsumer(ctx context.Context, consumerName string) jetstream.Consumer {
	ticker := time.NewTicker(locationConsumerPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		consumer, err := w.queue.LookupConsumer(lookupCtx, w.config.CheckJobStream, consumerName)
		cancel()
		if err == nil {
			return consumer
		}
		if !errors.Is(err, jetstream.ErrConsumerNotFound) && ctx.Err() == nil {
			w.logger.WithError(err).Warn("Failed to look up the location consumer; retrying")
		}
	}
}

// startProcessing spawns the goroutines that take jobs from consumer.
func (w *Worker) startProcessing(consumer jetstream.Consumer, consumerName string) {
	w.logger.WithField("consumer", consumerName).Info("NATS consumer ready")
	for i := 0; i < w.config.WorkerConcurrency; i++ {
		w.wg.Add(1)
		go func(workerID int) {
			defer w.wg.Done()
			w.processMessages(w.ctx, consumer, workerID)
		}(i)
	}
}

// Start starts the worker loop
func (w *Worker) Start() error {
	filterSubject := w.jobFilterSubject()
	consumerName := w.consumerName()

	w.logger.WithFields(logrus.Fields{
		"worker_concurrency":  w.config.WorkerConcurrency,
		"consumer_name":       consumerName,
		"stream":              w.config.CheckJobStream,
		"subject":             filterSubject,
		"location_id":         w.config.LocationID,
		"registered_checkers": w.checkerRegistry.Types(),
	}).Info("Starting worker service")

	ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
	defer cancel()

	var consumer jetstream.Consumer
	var err error
	if w.config.LocationID != "" {
		// Scheduler owns stream/consumer lifecycle. Remote workers only look up
		// their durable, keeping their broker permissions consume-only.
		consumer, err = w.queue.LookupConsumer(ctx, w.config.CheckJobStream, consumerName)
	} else {
		jobSubjects := []string{w.config.CheckJobSubject, w.config.CheckJobSubject + ".>"}
		_, err = w.queue.EnsureWorkQueueStream(ctx, w.config.CheckJobStream, jobSubjects, checkJobStreamMaxAge)
		if err == nil {
			_, err = w.queue.EnsureWorkQueueStream(ctx, w.config.CheckResultStream,
				[]string{w.config.CheckResultSubject, w.config.CheckResultSubject + ".loc.>"}, checkJobStreamMaxAge)
		}
		if err == nil {
			consumer, err = w.queue.CreateConsumerWithOptions(ctx, w.config.CheckJobStream, consumerName, queue.ConsumerOptions{FilterSubject: filterSubject})
		}
	}
	// The scheduler creates a location's durable with the first job it sends
	// there, so a worker started before its location has a monitor or mesh
	// path finds none. It then waits, heartbeating like any other. Every other
	// error is a broken setup (stream name, permissions) and stops the worker,
	// before a heartbeat could show the location as connected.
	waiting := w.config.LocationID != "" && errors.Is(err, jetstream.ErrConsumerNotFound)
	if err != nil && !waiting {
		return fmt.Errorf("failed to initialize consumer: %w", err)
	}

	if waiting {
		w.logger.WithField("consumer", consumerName).Info("No jobs for this location yet; waiting for its first monitor or mesh path")
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			if consumer := w.awaitLocationConsumer(w.ctx, consumerName); consumer != nil {
				w.startProcessing(consumer, consumerName)
			}
		}()
	} else {
		w.startProcessing(consumer, consumerName)
	}

	// Test-connection requests (core NATS request-reply, no persistence):
	// the API forwards "test this config before saving" requests here.
	// Location workers serve only their own subject — a test targeted at a
	// location must run from that vantage point.
	testSubject, testQueueGroup := w.testCheckSubject()
	testSub, err := w.queue.SubscribeRequestReply(testSubject, testQueueGroup, w.handleTestCheck)
	if err != nil {
		w.logger.WithError(err).Warn("Failed to subscribe to test-check requests; test-connection will be unavailable")
	} else {
		defer func() { _ = testSub.Unsubscribe() }()
		w.logger.WithField("subject", testSubject).Info("Test-check subscription ready")
	}

	// Location workers heartbeat their liveness so the UI can show the
	// location as connected.
	if w.config.LocationID != "" {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.heartbeatLoop(w.ctx)
		}()
	}

	// Wait for context cancellation
	<-w.ctx.Done()
	w.logger.Info("Worker context cancelled, waiting for goroutines to finish")

	return nil
}

// processMessages processes messages from the consumer
func (w *Worker) processMessages(ctx context.Context, consumer jetstream.Consumer, workerID int) {
	w.logger.WithField("worker_id", workerID).Debug("Worker goroutine started")

	handler := func(msg *queue.Message) error {
		return w.processJob(ctx, msg)
	}

	for {
		err := w.queue.Consume(ctx, consumer, handler)
		if err == nil || err == context.Canceled {
			break
		}

		w.logger.WithError(err).WithField("worker_id", workerID).Error("Worker goroutine error")

		timer := time.NewTimer(consumerRestartBackoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	w.logger.WithField("worker_id", workerID).Debug("Worker goroutine stopped")
}

// processJob processes a single job message
func (w *Worker) processJob(ctx context.Context, msg *queue.Message) error {
	startTime := time.Now()

	// Parse job envelope
	var job models.Job
	if err := json.Unmarshal(msg.Data, &job); err != nil {
		w.logger.WithError(err).Error("Failed to unmarshal job envelope")
		// ACK poison messages to avoid infinite retries
		return nil
	}

	logEntry := w.logger.WithFields(logrus.Fields{
		"job_id":      job.ID,
		"tenant_id":   job.TenantID,
		"job_type":    job.Type,
		"job_version": job.Version,
	})

	// Validate job type and version
	if job.Type != models.JobTypeCheck {
		logEntry.Error("Invalid job type")
		return nil
	}

	if job.Version != "v1" {
		logEntry.Error("Unsupported job version")
		return nil
	}

	// At-most-once for side-effecting checks: a redelivery may follow a run
	// that already happened (the first worker died mid-check, its ack was
	// lost, or its publish was abandoned), so it is acked without running or
	// publishing anything. Checked before expiry so a redelivered expired job
	// does not publish an expired marker either.
	if msg.NumDelivered > 1 {
		if checkType, ok := w.redeliveredSideEffect(job.Payload); ok {
			logEntry.WithFields(logrus.Fields{
				"type":          checkType,
				"num_delivered": msg.NumDelivered,
			}).Warn("Redelivered side-effecting check; acking without running it")
			w.sideEffectSkipped.With(prometheus.Labels{"type": checkType}).Inc()
			w.natsAckTotal.Inc()
			return nil
		}
	}

	// Check deadline
	if job.IsExpired() {
		logEntry.Warn("Job expired, marking as error")
		if err := w.publishExpiredJob(ctx, &job); err != nil {
			logEntry.WithError(err).Error("Failed to publish expired job result")
			w.resultPublishErrors.Inc()
			w.natsNakTotal.Inc()
			return err
		}
		w.jobsTotal.With(prometheus.Labels{"status": "error"}).Inc()
		w.jobDuration.With(prometheus.Labels{"status": "error"}).Observe(time.Since(startTime).Seconds())
		w.natsAckTotal.Inc()
		return nil
	}

	// Parse CheckJobPayload
	var payload models.CheckJobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		logEntry.WithError(err).Error("Failed to unmarshal job payload")
		return nil
	}

	logEntry = logEntry.WithField("monitor_id", payload.MonitorID)

	// Validate payload
	if payload.Type == "" {
		logEntry.Error("Missing type in payload")
		return nil
	}

	if len(payload.Config) == 0 {
		logEntry.Error("Missing config in payload")
		return nil
	}

	if payload.TimeoutSeconds <= 0 {
		logEntry.Error("Invalid timeout_seconds in payload")
		return nil
	}

	// Check if this is a passive monitor type
	if w.passiveTypes[payload.Type] {
		logEntry.WithField("type", payload.Type).Debug("Skipping passive monitor check")
		return nil
	}

	// Get checker from registry
	checker, err := w.checkerRegistry.Get(payload.Type)
	if err != nil {
		logEntry.WithField("type", payload.Type).Error("Unknown monitor type")
		return nil
	}

	sideEffecting := isSideEffecting(checker, payload.Config)

	// Keep the message ours for as long as the check (and its publish) runs.
	// The deferred stop waits for the heartbeat goroutine to exit, so no
	// InProgress can race the ack Consume sends after processJob returns.
	stopProgress := w.startProgressHeartbeat(msg,
		time.Duration(payload.TimeoutSeconds)*time.Second+checkProgressGrace, logEntry)
	defer stopProgress()

	// Execute check using the registered checker
	checkCtx := ctx
	if payload.Type == "synthetic_browser" {
		checkCtx = withSyntheticBrowserMonitorID(checkCtx, payload.MonitorID)
	}

	var checkResult CheckResult
	if checkConfig, err := secrets.DecryptMonitorConfig(w.secretsEncryptor, payload.Type, payload.Config); err != nil {
		// A check that can't decrypt its secrets is an operator problem
		// (missing/rotated PROBARA_SECRETS_KEY), not a target outage — but it
		// still must surface as an errored check rather than vanish.
		logEntry.WithError(err).Error("Failed to decrypt monitor config")
		errMsg := fmt.Sprintf("config_decrypt: %v", err)
		checkResult = CheckResult{Status: "error", ErrorMessage: &errMsg}
	} else {
		checkResult = checker.Check(checkCtx, checkConfig, payload.TimeoutSeconds)
	}

	// A side-effecting check cut short by this worker's shutdown (a deploy
	// mid-call) produced no evidence about its target: ack it and publish
	// nothing, so it costs one sample (a gap) instead of recording a failure.
	// Teardown already ran inside Check.
	if sideEffecting && checkResult.Interrupted {
		logEntry.WithField("type", payload.Type).Warn("Side-effecting check interrupted by worker shutdown; acking without publishing")
		w.sideEffectInterrupted.With(prometheus.Labels{"type": payload.Type}).Inc()
		w.natsAckTotal.Inc()
		return nil
	}

	// Publish result for the platform-side ingest consumer to persist. A
	// side-effecting check never NAKs: a retry would run it again.
	if sideEffecting {
		if err := w.publishSideEffectingResult(ctx, &job, &payload, &checkResult, startTime, logEntry); err != nil {
			logEntry.WithError(err).WithField("type", payload.Type).
				Error("Failed to publish side-effecting check result after retries; dropping it (at-most-once)")
			w.sideEffectAbandoned.With(prometheus.Labels{"type": payload.Type}).Inc()
		}
	} else if err := w.publishResult(ctx, &job, &payload, &checkResult, startTime); err != nil {
		logEntry.WithError(err).Error("Failed to publish result")
		w.resultPublishErrors.Inc()
		w.natsNakTotal.Inc()
		return err
	}

	// Record metrics
	duration := time.Since(startTime).Seconds()
	w.jobsTotal.With(prometheus.Labels{"status": checkResult.Status}).Inc()
	w.jobDuration.With(prometheus.Labels{"status": checkResult.Status}).Observe(duration)

	logEntry.WithFields(logrus.Fields{
		"status":   checkResult.Status,
		"duration": duration,
	}).Debug("Job processed successfully")

	w.natsAckTotal.Inc()
	return nil
}

// redeliveredSideEffect reports whether a job's payload is for a check whose
// checker marks that config side-effecting, returning the monitor type.
func (w *Worker) redeliveredSideEffect(raw json.RawMessage) (string, bool) {
	var payload models.CheckJobPayload
	if err := json.Unmarshal(raw, &payload); err != nil || payload.Type == "" {
		return "", false
	}
	checker, err := w.checkerRegistry.Get(payload.Type)
	if err != nil {
		return "", false
	}
	return payload.Type, isSideEffecting(checker, payload.Config)
}

// startProgressHeartbeat calls msg.InProgress every checkProgressInterval until
// the returned stop is called or ceiling elapses. stop blocks until the
// goroutine has exited.
func (w *Worker) startProgressHeartbeat(msg *queue.Message, ceiling time.Duration, logEntry *logrus.Entry) (stop func()) {
	if msg.InProgress == nil {
		return func() {}
	}
	interval := w.progressInterval
	if interval <= 0 {
		interval = checkProgressInterval
	}
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		limit := time.NewTimer(ceiling)
		defer limit.Stop()
		for {
			select {
			case <-done:
				return
			case <-limit.C:
				logEntry.Warn("Check still running past its timeout; no longer extending its ack deadline")
				return
			case <-ticker.C:
				if err := msg.InProgress(); err != nil {
					logEntry.WithError(err).Warn("Failed to extend check job ack deadline")
				}
			}
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

// publishSideEffectingResult publishes a side-effecting check's result,
// retrying in place on failure instead of NAKing (which would run the check
// again). Retries ignore worker shutdown: the side effect already happened,
// and a kill mid-retry only costs the sample, since the redelivery is skipped.
func (w *Worker) publishSideEffectingResult(ctx context.Context, job *models.Job, payload *models.CheckJobPayload, checkResult *CheckResult, startedAt time.Time, logEntry *logrus.Entry) error {
	backoff := w.publishRetryBackoff
	if backoff == nil {
		backoff = sideEffectPublishBackoff
	}
	pubCtx := context.WithoutCancel(ctx)
	for attempt := 0; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(pubCtx, sideEffectPublishAttemptTimeout)
		err := w.publishResult(attemptCtx, job, payload, checkResult, startedAt)
		cancel()
		if err == nil {
			return nil
		}
		w.resultPublishErrors.Inc()
		if attempt >= len(backoff) {
			return err
		}
		logEntry.WithError(err).WithField("attempt", attempt+1).Warn("Failed to publish side-effecting check result; retrying")
		time.Sleep(backoff[attempt])
	}
}

// handleTestCheck runs an ephemeral check for a test-connection request and
// returns the JSON-encoded TestCheckResponse. Nothing is persisted and no
// monitor state advances — this exists so users can validate a config before
// saving it.
func (w *Worker) handleTestCheck(data []byte) []byte {
	respond := func(resp models.TestCheckResponse) []byte {
		b, err := json.Marshal(resp)
		if err != nil {
			return []byte(`{"status":"error","error_message":"worker: encode response"}`)
		}
		return b
	}
	errorResponse := func(msg string) []byte {
		return respond(models.TestCheckResponse{Status: "error", ErrorMessage: &msg})
	}

	var payload models.CheckJobPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return errorResponse(fmt.Sprintf("invalid test payload: %v", err))
	}
	if payload.TimeoutSeconds <= 0 || payload.TimeoutSeconds > 120 {
		return errorResponse("timeout_seconds must be between 1 and 120")
	}
	if w.passiveTypes[payload.Type] {
		return errorResponse(fmt.Sprintf("monitor type %q is passive and cannot be tested", payload.Type))
	}
	checker, err := w.checkerRegistry.Get(payload.Type)
	if err != nil {
		return errorResponse(fmt.Sprintf("unknown monitor type: %s", payload.Type))
	}
	// Decided on the config as sent, before decryption, like the check-job
	// consumer's at-most-once test (SideEffectingChecker).
	if isSideEffecting(checker, payload.Config) {
		select {
		case w.sideEffectTestSlots <- struct{}{}:
			defer func() { <-w.sideEffectTestSlots }()
		default:
			w.sideEffectTestRejected.With(prometheus.Labels{"type": payload.Type}).Inc()
			return errorResponse(errSideEffectTestChecksFull)
		}
	}

	config, err := secrets.DecryptMonitorConfig(w.secretsEncryptor, payload.Type, payload.Config)
	if err != nil {
		w.logger.WithError(err).Error("Test check: failed to decrypt config")
		return errorResponse(fmt.Sprintf("config_decrypt: %v", err))
	}

	ctx, cancel := context.WithTimeout(w.ctx, time.Duration(payload.TimeoutSeconds+5)*time.Second)
	defer cancel()
	result := checker.Check(ctx, config, payload.TimeoutSeconds)

	return respond(models.TestCheckResponse{
		Status:       result.Status,
		LatencyMs:    result.LatencyMs,
		ErrorMessage: result.ErrorMessage,
		MetricsData:  result.MetricsData,
	})
}

// publishResult hands the executed check back to the platform over NATS. The
// scheduler-side ingest consumer persists it and advances the monitor's state
// machine — the worker never touches Postgres, so remote location workers
// only need NATS reachability.
func (w *Worker) publishResult(ctx context.Context, job *models.Job, payload *models.CheckJobPayload, checkResult *CheckResult, startedAt time.Time) error {
	msg := models.CheckResultMessage{
		Version:              "v1",
		JobID:                job.ID,
		MonitorID:            payload.MonitorID,
		TenantID:             job.TenantID,
		LocationID:           payload.LocationID,
		Status:               checkResult.Status,
		ResultSource:         string(models.ResultSourceMonitor),
		HTTPStatus:           checkResult.HTTPStatus,
		LatencyMs:            checkResult.LatencyMs,
		ErrorMessage:         checkResult.ErrorMessage,
		MatchedBodySubstring: checkResult.MatchedBodySubstring,
		MetricsData:          checkResult.MetricsData,
		StartedAt:            startedAt,
		CompletedAt:          time.Now(),
	}
	if payload.Type == models.MonitorTypeMeshProbe {
		var meshCfg models.MeshProbeConfig
		if err := json.Unmarshal(payload.Config, &meshCfg); err != nil || meshCfg.TargetLocationID == "" {
			// Without the edge key the result is unroutable; drop it rather
			// than publish a message ingest can only discard.
			w.logger.WithField("job_id", job.ID).Warn("Mesh probe result missing target location; dropping")
			return nil
		}
		msg.Mesh = &models.MeshResultInfo{TargetLocationID: meshCfg.TargetLocationID}
	}
	return w.publishResultMessage(ctx, msg)
}

// publishExpiredJob publishes an expired job as a platform-sourced error
// result. The ingest consumer inserts it without running the state machine —
// an expired job never observed the target.
func (w *Worker) publishExpiredJob(ctx context.Context, job *models.Job) error {
	var payload models.CheckJobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return nil
	}
	if payload.MonitorID == "" {
		return nil
	}

	errorMsg := "Job expired before processing"
	now := time.Now()
	msg := models.CheckResultMessage{
		Version:      "v1",
		JobID:        job.ID,
		MonitorID:    payload.MonitorID,
		TenantID:     job.TenantID,
		LocationID:   payload.LocationID,
		Status:       string(models.ResultStatusError),
		ResultSource: string(models.ResultSourcePlatform),
		ErrorMessage: &errorMsg,
		StartedAt:    now,
		CompletedAt:  now,
	}
	return w.publishResultMessage(ctx, msg)
}

func (w *Worker) publishResultMessage(ctx context.Context, msg models.CheckResultMessage) error {
	resultSubject := w.config.CheckResultSubject
	if w.config.LocationID != "" {
		msg.LocationSignature = ""
		signature, err := locationauth.SignJSON(w.config.LocationCredential, msg)
		if err != nil {
			return fmt.Errorf("sign location result: %w", err)
		}
		msg.LocationSignature = signature
		resultSubject = models.CheckResultSubjectForLocation(resultSubject, w.config.LocationID)
	}
	// Nats-Msg-Id enables JetStream's publish-side dedupe window; the durable
	// dedupe is the unique index on check_results(job_id, result_source).
	headers := map[string][]string{"Nats-Msg-Id": {msg.DedupeID()}}
	if err := w.results.PublishJSON(ctx, resultSubject, msg, headers); err != nil {
		return fmt.Errorf("publish check result: %w", err)
	}
	return nil
}

// Shutdown gracefully shuts down the worker
func (w *Worker) Shutdown(ctx context.Context) error {
	w.logger.Info("Shutting down worker")

	w.cancel()

	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		w.logger.Info("All worker goroutines finished")
		return nil
	case <-ctx.Done():
		w.logger.Warn("Shutdown timeout exceeded, some jobs may still be processing")
		return ctx.Err()
	}
}
