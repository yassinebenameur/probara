package locations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/yassinebenameur/probara/api/internal/models"
	"github.com/yassinebenameur/probara/shared/buildinfo"
	sharedmodels "github.com/yassinebenameur/probara/shared/models"
)

// workerImageRepository is the published worker image (the Helm chart's
// "{repository}-worker" convention, at its default repository).
const workerImageRepository = "ghcr.io/yassinebenameur/probara-worker"

// DefaultWorkerImage is the image deploy snippets reference when
// LOCATION_WORKER_IMAGE is unset: the worker at this API's own release
// version, so a location worker speaks the same NATS contract as the
// platform it joins. Every release, prerelease included, pushes that exact
// tag. Unreleased builds (dev, branch builds) have no matching tag and carry
// no channel to pick one by, so they fall back to "alpha": the moving tag
// docker-build.yml re-points at each -alpha.N release, which is the channel
// the development branch ships on. It is not "the newest prerelease" (a
// -beta.N never moves it). Never "latest": it moves only on stable releases
// and can lag the platform by a major version.
func DefaultWorkerImage() string {
	if v, ok := buildinfo.ReleaseVersion(); ok {
		return workerImageRepository + ":" + v
	}
	return workerImageRepository + ":alpha"
}

// ConfigureWorkerImage sets the image deploy snippets reference
// (LOCATION_WORKER_IMAGE). Empty keeps DefaultWorkerImage.
func (s *Service) ConfigureWorkerImage(image string) {
	s.workerImage = strings.TrimSpace(image)
}

// workerQueues are the queue names a location worker must share with the
// platform: the broker lets it use only its own consumer on this job stream
// and its own result subject, so the worker's defaults fail wherever the
// platform overrides them (Compose and Helm both do).
type workerQueues struct {
	jobStream     string
	jobSubject    string
	resultSubject string
}

// ConfigureQueues sets the queue names deploy snippets carry
// (CHECK_JOB_STREAM, CHECK_JOB_SUBJECT, CHECK_RESULT_SUBJECT).
func (s *Service) ConfigureQueues(jobStream, jobSubject, resultSubject string) {
	s.queues = workerQueues{jobStream: jobStream, jobSubject: jobSubject, resultSubject: resultSubject}
}

func (s *Service) deployQueues() workerQueues {
	return workerQueues{
		jobStream:     cmp.Or(s.queues.jobStream, sharedmodels.CheckJobStream),
		jobSubject:    cmp.Or(s.queues.jobSubject, sharedmodels.CheckJobSubject),
		resultSubject: cmp.Or(s.queues.resultSubject, sharedmodels.CheckResultSubject),
	}
}

func (s *Service) deployWorkerImage() string {
	if s.workerImage != "" {
		return s.workerImage
	}
	return DefaultWorkerImage()
}

// GenerateDeployInfo builds ready-to-paste deployment snippets for a
// location's worker. The worker only needs NATS reachability — results travel
// back over NATS and are persisted platform-side, so no database URL appears
// anywhere here.
func (s *Service) GenerateDeployInfo(ctx context.Context, tenantID, locationID uuid.UUID, publicNATSURL string) (*models.LocationDeployInfo, error) {
	location, err := s.Get(ctx, tenantID, locationID)
	if err != nil {
		return nil, err
	}
	natsURL := publicNATSURL
	if natsURL == "" {
		return nil, errors.New("PUBLIC_NATS_URL is not configured; private worker deployment is disabled")
	}
	credentialURL, err := locationWorkerNATSURL(natsURL, location.ID.String(), "validate-only")
	if err != nil {
		return nil, err
	}
	_ = credentialURL
	credential, err := s.workerCredential(ctx, tenantID, locationID)
	if err != nil {
		return nil, err
	}
	natsURL, err = locationWorkerNATSURL(natsURL, location.ID.String(), credential)
	if err != nil {
		return nil, err
	}

	queues := s.deployQueues()
	env := map[string]string{
		"NATS_URL":             natsURL,
		"WORKER_LOCATION_ID":   location.ID.String(),
		"LOCATION_CREDENTIAL":  credential,
		"CHECK_JOB_STREAM":     queues.jobStream,
		"CHECK_JOB_SUBJECT":    queues.jobSubject,
		"CHECK_RESULT_SUBJECT": queues.resultSubject,
		"HTTP_PORT":            "8080",
		"METRICS_PORT":         "9090",
	}

	dockerRun, compose := dockerDeploySnippets(location.Slug, s.deployWorkerImage(), natsURL, location.ID.String(), credential, queues)

	return &models.LocationDeployInfo{
		LocationID:        location.ID,
		NATSURL:           natsURL,
		DockerRunCommand:  dockerRun,
		DockerComposeYAML: compose,
		Env:               env,
	}, nil
}

// natsTransportNote is the one-line comment the snippets carry above the
// broker URL. A wss:// PUBLIC_NATS_URL (the broker's websocket listener behind
// an HTTPS ingress or proxy) needs only outbound HTTPS from the location's
// network, which is what restricted networks usually allow; tls:// needs the
// broker's TCP port opened outbound, so that note points at the wss
// alternative.
func natsTransportNote(natsURL string) string {
	if strings.HasPrefix(strings.ToLower(natsURL), "wss://") {
		return "NATS over WebSocket (wss://): this host needs only outbound HTTPS to the broker."
	}
	return "NATS over TLS (tls://): this host needs outbound access to the broker's TCP port. A wss:// PUBLIC_NATS_URL needs only outbound HTTPS."
}

func locationWorkerNATSURL(baseURL, locationID, credential string) (string, error) {
	parsedNATSURL, err := url.Parse(baseURL)
	if err != nil || parsedNATSURL.Scheme == "" || parsedNATSURL.Host == "" {
		return "", fmt.Errorf("invalid public NATS URL %q", baseURL)
	}
	if parsedNATSURL.User != nil {
		return "", fmt.Errorf("public NATS URL must not contain userinfo")
	}
	if parsedNATSURL.Scheme != "tls" && parsedNATSURL.Scheme != "wss" {
		return "", fmt.Errorf("public NATS URL must use tls:// or wss:// (wss:// is the broker's websocket listener behind an HTTPS ingress, reachable over 443)")
	}
	parsedNATSURL.User = url.UserPassword(locationID, credential)
	return parsedNATSURL.String(), nil
}

// dockerDeploySnippets renders a location's `docker run` command and Compose
// file.
//
// Neither sets the net.ipv4.ping_group_range sysctl ping monitors need:
// Docker 20.10+ already opens it to every group, and a container in a user
// namespace (rootless Docker or Podman, userns-remap) refuses to start with
// the sysctl set, which would take the whole location offline rather than
// only its ping checks (deployment docs, "Ping sockets").
func dockerDeploySnippets(slug, image, natsURL, locationID, credential string, queues workerQueues) (dockerRun, compose string) {
	containerName := "probara-worker-" + slug
	// Port 8080 is the mesh echo endpoint (GET /mesh/echo). Publish it and set
	// this host's reachable host:port as the location's "Mesh endpoint" to let
	// other locations probe network connectivity to this one.
	dockerRun = fmt.Sprintf(`# %s
docker run -d \
  --name %s \
  --restart unless-stopped \
  -p 8080:8080 \
  -e NATS_URL=%q \
  -e WORKER_LOCATION_ID=%q \
  -e LOCATION_CREDENTIAL=%q \
  -e CHECK_JOB_STREAM=%q \
  -e CHECK_JOB_SUBJECT=%q \
  -e CHECK_RESULT_SUBJECT=%q \
  -e HTTP_PORT=8080 \
  -e METRICS_PORT=9090 \
  %s`, natsTransportNote(natsURL), containerName, natsURL, locationID, credential,
		queues.jobStream, queues.jobSubject, queues.resultSubject, image)

	compose = fmt.Sprintf(`services:
  worker-%s:
    image: %s
    restart: unless-stopped
    ports:
      # Mesh echo port — set this host's host:port as the location's Mesh endpoint.
      - "8080:8080"
    environment:
      # %s
      NATS_URL: %q
      WORKER_LOCATION_ID: %q
      LOCATION_CREDENTIAL: %q
      CHECK_JOB_STREAM: %q
      CHECK_JOB_SUBJECT: %q
      CHECK_RESULT_SUBJECT: %q
      HTTP_PORT: "8080"
      METRICS_PORT: "9090"
`, slug, image, natsTransportNote(natsURL), natsURL, locationID, credential,
		queues.jobStream, queues.jobSubject, queues.resultSubject)
	return dockerRun, compose
}
