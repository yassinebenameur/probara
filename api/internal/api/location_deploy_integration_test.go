//go:build !unit

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/yassinebenameur/probara/api/internal/models"
	"github.com/yassinebenameur/probara/shared/auth"
	"github.com/yassinebenameur/probara/shared/config"
)

// The broker lets a location worker use only the platform's own queues, so
// everything the deploy route returns must carry the names the API runs with.
func TestLocationDeployCarriesQueueNames_Integration(t *testing.T) {
	want := map[string]string{
		"CHECK_JOB_STREAM":     "custom-jobs",
		"CHECK_JOB_SUBJECT":    "custom.job",
		"CHECK_RESULT_SUBJECT": "custom.results",
	}
	f := newMCPFixtureWith(t, func(cfg *config.APIConfig) {
		cfg.PublicNATSURL = "wss://nats.example.com"
		cfg.CheckJobStream = want["CHECK_JOB_STREAM"]
		cfg.CheckJobSubject = want["CHECK_JOB_SUBJECT"]
		cfg.CheckResultSubject = want["CHECK_RESULT_SUBJECT"]
	})
	f.createUser("root", auth.PlatformRoleSuperadmin, nil)
	root := f.login("root")

	status, body := f.call(root, "", http.MethodPost, "/api/v1/locations", f.tenantA, map[string]any{"name": "edge"})
	require.Equal(t, http.StatusCreated, status, body)
	var location models.Location
	require.NoError(t, json.Unmarshal([]byte(body), &location))

	status, body = f.call(root, "", http.MethodGet, "/api/v1/locations/"+location.ID.String()+"/deploy", f.tenantA, nil)
	require.Equal(t, http.StatusOK, status, body)
	var info models.LocationDeployInfo
	require.NoError(t, json.Unmarshal([]byte(body), &info))
	for name, value := range want {
		require.Equal(t, value, info.Env[name], name)
		require.True(t, strings.Contains(info.DockerRunCommand, name+`="`+value+`"`), info.DockerRunCommand)
		require.True(t, strings.Contains(info.DockerComposeYAML, name+`: "`+value+`"`), info.DockerComposeYAML)
	}
}
