package provider //nolint:testpackage // validates unexported provider factory wiring directly

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/config"
)

func TestCreateGitLabProviderLogsHTTP(t *testing.T) {
	// given: a GitLab API and debug logging
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		testastic.Equal(t, "/api/v4/projects/group%2Fprivate/repository/tags", request.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "gitlab-request-123")
		_, err := w.Write([]byte("[]"))
		testastic.NoError(t, err)
	}))
	defer server.Close()

	t.Setenv("GITLAB_TOKEN", "fake-token")
	t.Setenv("GITLAB_URL", server.URL+"/api/v4")

	var logOutput bytes.Buffer

	previousLogger := slog.Default()

	slog.SetDefault(slog.New(slog.NewJSONHandler(&logOutput, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	gitLabProvider, err := createConfigured(&resolvedGitLabRepository{Project: "group/private"}, providerSettings{})
	testastic.NoError(t, err)

	// when: the provider lists repository tags
	_, err = gitLabProvider.ListTagRefs(t.Context())

	// then: the SDK request passes through the sanitized HTTP logger
	testastic.NoError(t, err)
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameGitLab,
		"method":     http.MethodGet,
		"path":       "/api/v4/projects/group%2Fprivate/repository/tags",
		"status":     float64(http.StatusOK),
		"attempt":    float64(1),
		"request_id": "gitlab-request-123",
	})
	testastic.NotContains(t, logOutput.String(), "fake-token")
}

func TestCreateGitLabProviderLogsHTTPRetryAttempts(t *testing.T) {
	// given: a GitLab API failing twice before succeeding, debug logging, and fast retry settings
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		testastic.Equal(t, "/api/v4/projects/group%2Fprivate/repository/tags", request.URL.EscapedPath())

		attempt := attempts.Add(1)

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", fmt.Sprintf("gitlab-retry-%d", attempt))

		if attempt <= 2 {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		_, err := w.Write([]byte("[]"))
		testastic.NoError(t, err)
	}))
	defer server.Close()

	t.Setenv("GITLAB_TOKEN", "fake-token")
	t.Setenv("GITLAB_URL", server.URL+"/api/v4")

	var logOutput bytes.Buffer

	previousLogger := slog.Default()

	slog.SetDefault(slog.New(slog.NewJSONHandler(&logOutput, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	network := config.NetworkConfig{
		RequestTimeout: 5 * time.Second,
		Retry: config.NetworkRetryConfig{
			MaxAttempts: 4,
			MinBackoff:  time.Millisecond,
			MaxBackoff:  5 * time.Millisecond,
		},
	}

	gitLabProvider, err := createConfigured(
		&resolvedGitLabRepository{Project: "group/private"},
		providerSettings{network: &network},
	)
	testastic.NoError(t, err)

	// when: the provider lists repository tags across retries
	_, err = gitLabProvider.ListTagRefs(t.Context())

	// then: each attempt is logged with its sequential attempt number
	testastic.NoError(t, err)
	testastic.Equal(t, int32(3), attempts.Load())
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameGitLab,
		"method":     http.MethodGet,
		"path":       "/api/v4/projects/group%2Fprivate/repository/tags",
		"status":     float64(http.StatusBadGateway),
		"attempt":    float64(1),
		"request_id": "gitlab-retry-1",
	})
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameGitLab,
		"method":     http.MethodGet,
		"path":       "/api/v4/projects/group%2Fprivate/repository/tags",
		"status":     float64(http.StatusBadGateway),
		"attempt":    float64(2),
		"request_id": "gitlab-retry-2",
	})
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameGitLab,
		"method":     http.MethodGet,
		"path":       "/api/v4/projects/group%2Fprivate/repository/tags",
		"status":     float64(http.StatusOK),
		"attempt":    float64(3),
		"request_id": "gitlab-retry-3",
	})
	testastic.NotContains(t, logOutput.String(), "fake-token")
}
