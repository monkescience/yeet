package provider //nolint:testpackage // validates unexported HTTP transport policy directly

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/httptrace"
)

func assertProviderTraceEvent(
	t *testing.T,
	logOutput *bytes.Buffer,
	expected map[string]any,
) {
	t.Helper()

	var actual map[string]any

	for line := range bytes.SplitSeq(bytes.TrimSpace(logOutput.Bytes()), []byte{'\n'}) {
		var candidate map[string]any

		err := json.Unmarshal(line, &candidate)
		testastic.NoError(t, err)

		if candidate["request_id"] == expected["request_id"] {
			actual = candidate
		}
	}

	testastic.NotNil(t, actual)

	if actual == nil {
		return
	}

	timestamp, ok := actual["time"].(string)
	testastic.True(t, ok)

	if !ok {
		return
	}

	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	testastic.NoError(t, err)
	testastic.False(t, parsed.IsZero())

	duration, ok := actual["duration_ms"].(float64)
	testastic.True(t, ok)

	if !ok {
		return
	}

	testastic.GreaterOrEqual(t, duration, float64(0))
	testastic.Equal(t, math.Trunc(duration), duration)

	delete(actual, "time")
	delete(actual, "duration_ms")
	testastic.DeepEqual(t, expected, actual)
}

func fastRetryClient(t *testing.T) *http.Client {
	t.Helper()

	client := newTracedRetryableClientWithConfig(providerNameGitHub, config.Default().Network)
	client.RetryWaitMin = time.Millisecond
	client.RetryWaitMax = 5 * time.Millisecond

	return httptrace.StandardClient(client)
}

func countingServer(t *testing.T, status func(attempt int32) int) (*httptest.Server, *atomic.Int32) {
	t.Helper()

	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status(attempts.Add(1)))
	}))
	t.Cleanup(server.Close)

	return server, &attempts
}

func TestCreateProviderBuildsSharedClientSettingsForEveryForge(t *testing.T) {
	// given: credentials for all three forges and no endpoint overrides
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "test-token")
	t.Setenv(githubURLEnv, "")
	t.Setenv(gitlabURLEnv, "")
	t.Setenv(azureURLEnv, "")

	descriptors := map[string]resolvedRepository{
		providerNameGitHub: &resolvedGitHubRepository{
			Host:  DefaultGitHubHost,
			Owner: "platform",
			Repo:  "yeet",
		},
		providerNameGitLab: &resolvedGitLabRepository{
			Project: "group/service",
		},
		providerNameAzureDevOps: &resolvedAzureDevOpsRepository{
			Organization: "platform",
			Project:      "release-tools",
			Repo:         "yeet",
		},
	}

	constructedWith := map[string]*retryablehttp.Client{}

	// when: creating every provider through the factory
	for forge, descriptor := range descriptors {
		created, err := createProviderConfigured(descriptor, providerSettings{}, func(name string) *retryablehttp.Client {
			client := newTracedRetryableClientWithConfig(name, config.Default().Network)
			constructedWith[name] = client

			return client
		})

		testastic.NoError(t, err)
		testastic.NotNil(t, created)
		testastic.MapHasKey(t, constructedWith, forge)
	}

	// then: every adapter receives the bounded shared client settings
	testastic.Len(t, constructedWith, len(descriptors))

	defaults := config.Default().Network

	for forge, client := range constructedWith {
		testastic.Equal(t, defaults.Retry.MaxAttempts-1, client.RetryMax)
		testastic.Equal(t, defaults.Retry.MinBackoff, client.RetryWaitMin)
		testastic.Equal(t, defaults.Retry.MaxBackoff, client.RetryWaitMax)
		testastic.Equal(t, defaults.RequestTimeout, client.HTTPClient.Timeout)
		testastic.Nil(t, client.Logger)
		testastic.NotNil(t, client.RequestLogHook)
		testastic.NotNil(t, client.HTTPClient.Transport)
		testastic.MapHasKey(t, forgeSpecs, forge)
	}
}

func TestAzureDevOpsSDKUsesSharedHTTPClient(t *testing.T) {
	// given: an Azure DevOps bootstrap endpoint that fails once and debug logging
	var attempts atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("OPTIONS /platform/_apis", func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			http.Error(w, "temporary failure", http.StatusInternalServerError)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Vss-E2eid", "azure-request-123")
		_, err := w.Write([]byte(`{
			"count": 2,
			"value": [{
				"id": "e81700f7-3be2-46de-8624-2eb35882fcaa",
				"area": "Location",
				"resourceName": "ResourceAreas",
				"routeTemplate": "_apis/{resource}/{areaId}",
				"resourceVersion": 1,
				"minVersion": "3.2",
				"maxVersion": "7.2",
				"releasedVersion": "0.0"
			}, {
				"id": "2d874a60-a811-4f62-9c9f-963a6ea0a55b",
				"area": "git",
				"resourceName": "refs",
				"routeTemplate": "{project}/_apis/{area}/repositories/{repositoryId}/{resource}/{*filter}",
				"resourceVersion": 2,
				"minVersion": "1.0",
				"maxVersion": "7.2",
				"releasedVersion": "7.1"
			}]
		}`))
		testastic.NoError(t, err)
	})
	mux.HandleFunc("GET /platform/_apis/ResourceAreas", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"count":0,"value":[]}`))
		testastic.NoError(t, err)
	})
	mux.HandleFunc(
		"GET /platform/release-tools/_apis/git/repositories/yeet/refs",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Vss-E2eid", "azure-git-request-456")
			_, err := w.Write([]byte(`{"count":0,"value":[]}`))
			testastic.NoError(t, err)
		},
	)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv(azureDevOpsSystemAccessTokenEnv, "")
	t.Setenv("AZURE_DEVOPS_EXT_PAT", "fake-token")
	t.Setenv(azureURLEnv, server.URL)

	var logOutput bytes.Buffer

	previousLogger := slog.Default()

	slog.SetDefault(slog.New(slog.NewJSONHandler(&logOutput, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
	})

	created, err := createProviderConfigured(
		&resolvedAzureDevOpsRepository{
			Host:         DefaultAzureDevOpsHost,
			Organization: "platform",
			Project:      "release-tools",
			Repo:         "yeet",
		},
		providerSettings{},
		func(forge string) *retryablehttp.Client {
			client := newTracedRetryableClientWithConfig(forge, config.Default().Network)
			client.RetryWaitMin = time.Millisecond
			client.RetryWaitMax = 5 * time.Millisecond

			return client
		},
	)
	testastic.NoError(t, err)

	// when: the Azure SDK performs discovery and lists Git refs
	_, err = created.ListTagRefs(t.Context())

	// then: the shared retry policy and sanitized tracing cover the SDK requests
	testastic.NoError(t, err)
	testastic.Equal(t, int32(2), attempts.Load())
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameAzureDevOps,
		"method":     http.MethodOptions,
		"path":       "/platform/_apis",
		"status":     float64(http.StatusOK),
		"attempt":    float64(2),
		"request_id": "azure-request-123",
	})
	assertProviderTraceEvent(t, &logOutput, map[string]any{
		"level":      "DEBUG",
		"msg":        "http request completed",
		"provider":   providerNameAzureDevOps,
		"method":     http.MethodGet,
		"path":       "/platform/release-tools/_apis/git/repositories/yeet/refs",
		"status":     float64(http.StatusOK),
		"attempt":    float64(1),
		"request_id": "azure-git-request-456",
	})
	testastic.NotContains(t, logOutput.String(), "fake-token")
}

func TestTracedRetryableClientUsesConfiguredNetworkSettings(t *testing.T) {
	t.Parallel()

	// given: non-default request and retry settings
	network := config.NetworkConfig{
		RequestTimeout: 45 * time.Second,
		Retry: config.NetworkRetryConfig{
			MaxAttempts: 7,
			MinBackoff:  2 * time.Second,
			MaxBackoff:  20 * time.Second,
		},
	}

	// when: constructing the shared retryable client
	client := newTracedRetryableClientWithConfig(providerNameGitHub, network)

	// then: every configured network bound is applied to the client
	testastic.Equal(t, 6, client.RetryMax)
	testastic.Equal(t, 2*time.Second, client.RetryWaitMin)
	testastic.Equal(t, 20*time.Second, client.RetryWaitMax)
	testastic.Equal(t, 45*time.Second, client.HTTPClient.Timeout)
}

func TestTracedRetryableClientRetriesUntilSuccess(t *testing.T) {
	t.Parallel()

	// given: a server failing twice before succeeding
	server, attempts := countingServer(t, func(attempt int32) int {
		if attempt <= 2 {
			return http.StatusInternalServerError
		}

		return http.StatusOK
	})

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	testastic.NoError(t, err)

	// when: issuing one request through the shared client
	response, err := fastRetryClient(t).Do(request)
	testastic.NoError(t, err)

	defer func() {
		testastic.NoError(t, response.Body.Close())
	}()

	// then: the request survives both failures and the server saw three attempts
	testastic.Equal(t, http.StatusOK, response.StatusCode)
	testastic.Equal(t, int32(3), attempts.Load())
}

func TestTracedRetryableClientStopsAtRetryMax(t *testing.T) {
	t.Parallel()

	// given: a server that never recovers
	server, attempts := countingServer(t, func(int32) int {
		return http.StatusInternalServerError
	})

	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	testastic.NoError(t, err)

	// when: issuing one request through the shared client
	response, err := fastRetryClient(t).Do(request)
	if response != nil {
		testastic.NoError(t, response.Body.Close())
	}

	// then: the client gives up after the configured total attempt count
	testastic.Error(t, err)
	testastic.Equal(t, int32(config.Default().Network.Retry.MaxAttempts), attempts.Load())
}

func TestTracedRetryableClientDoesNotRetryMutationServerErrors(t *testing.T) {
	t.Parallel()

	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			// given: a mutation endpoint that returns an ambiguous server failure
			server, attempts := countingServer(t, func(int32) int {
				return http.StatusInternalServerError
			})

			request, err := http.NewRequestWithContext(context.Background(), method, server.URL, nil)
			testastic.NoError(t, err)

			// when: issuing the mutation through the shared client
			response, err := fastRetryClient(t).Do(request)
			if response != nil {
				testastic.NoError(t, response.Body.Close())
			}

			// then: the mutation is attempted once
			testastic.NoError(t, err)
			testastic.Equal(t, int32(1), attempts.Load())
		})
	}
}

func TestTracedRetryableClientRetriesRateLimitsForMutations(t *testing.T) {
	t.Parallel()

	// given: a mutation endpoint that rate limits once before succeeding
	server, attempts := countingServer(t, func(attempt int32) int {
		if attempt == 1 {
			return http.StatusTooManyRequests
		}

		return http.StatusOK
	})

	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL, nil)
	testastic.NoError(t, err)

	// when: issuing the mutation through the shared client
	response, err := fastRetryClient(t).Do(request)
	testastic.NoError(t, err)

	defer func() {
		testastic.NoError(t, response.Body.Close())
	}()

	// then: the rejected request is retried within the configured bound
	testastic.Equal(t, http.StatusOK, response.StatusCode)
	testastic.Equal(t, int32(2), attempts.Load())
}

func TestMethodAwareRetryPolicyRetriesIdempotentTransportFailures(t *testing.T) {
	t.Parallel()

	for _, method := range []string{
		http.MethodGet,
		http.MethodHead,
		http.MethodPut,
		http.MethodDelete,
	} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			// given: an idempotent request fails after the connection is established
			err := &requestMethodError{method: method, err: io.EOF}

			// when: the shared retry policy classifies the transport failure
			retry, policyErr := methodAwareRetryPolicy(context.Background(), nil, err)

			// then: the request is retried because repeating it is safe
			testastic.NoError(t, policyErr)
			testastic.True(t, retry)
		})
	}
}

func TestMethodAwareRetryPolicyDoesNotRetryClientErrorsWithoutTimeout(t *testing.T) {
	t.Parallel()

	// given: a read rejected by the HTTP client itself rather than by a timeout
	err := &url.Error{Op: "Get", URL: "https://example.com", Err: errors.New("stopped after 10 redirects")}

	// when: the shared retry policy classifies the client failure
	retry, policyErr := methodAwareRetryPolicy(context.Background(), nil, err)

	// then: the request is not retried because repeating it fails the same way
	testastic.NoError(t, policyErr)
	testastic.False(t, retry)
}

func TestTracedRetryableClientDoesNotRetryTimedOutMutations(t *testing.T) {
	t.Parallel()

	// given: a mutation endpoint that responds after the request timeout
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		time.Sleep(300 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	network := config.Default().Network
	network.RequestTimeout = 100 * time.Millisecond
	client := newTracedRetryableClientWithConfig(providerNameGitHub, network)
	client.RetryWaitMin = time.Millisecond
	client.RetryWaitMax = time.Millisecond

	request, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL, nil)
	testastic.NoError(t, err)

	// when: issuing the mutation through the shared client
	response, err := httptrace.StandardClient(client).Do(request)
	if response != nil {
		testastic.NoError(t, response.Body.Close())
	}

	// then: the timed-out mutation is not repeated because the server may have applied it
	testastic.Error(t, err)
	testastic.Equal(t, int32(1), attempts.Load())
}

func TestTracedRetryableClientStopsWhenContextIsCanceled(t *testing.T) {
	t.Parallel()

	// given: a canceled request context and a server that would otherwise retry
	server, attempts := countingServer(t, func(int32) int {
		return http.StatusInternalServerError
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	testastic.NoError(t, err)

	// when: issuing the canceled request through the shared client
	response, err := fastRetryClient(t).Do(request)
	if response != nil {
		testastic.NoError(t, response.Body.Close())
	}

	// then: cancellation is returned without any retry attempt
	testastic.ErrorIs(t, err, context.Canceled)
	testastic.Equal(t, int32(0), attempts.Load())
}

func TestGitLabMutationRequestsAreNotRetried(t *testing.T) {
	// given: a GitLab release endpoint returning an ambiguous server failure
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		if r.Method == http.MethodPost {
			attempts.Add(1)
		}

		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	t.Setenv("GITLAB_TOKEN", "test-token")
	t.Setenv(gitlabURLEnv, server.URL+"/api/v4")

	created, err := createProviderConfigured(
		&resolvedGitLabRepository{Project: "group/project"},
		providerSettings{},
		func(forge string) *retryablehttp.Client {
			client := newTracedRetryableClientWithConfig(forge, config.Default().Network)
			client.RetryWaitMin = time.Millisecond
			client.RetryWaitMax = 5 * time.Millisecond

			return client
		},
	)
	testastic.NoError(t, err)

	// when: creating a release through the GitLab SDK
	_, err = created.CreateRelease(context.Background(), forge.ReleaseOptions{
		TagName: "v1.2.3",
		Ref:     "0123456789abcdef0123456789abcdef01234567",
		Name:    "v1.2.3",
	})

	// then: the POST is attempted once
	testastic.Error(t, err)
	testastic.Equal(t, int32(1), attempts.Load())
}
