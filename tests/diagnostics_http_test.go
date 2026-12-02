package integration_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

func TestDiagnosticsHTTPFailures(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name      string
		status    int
		rateLimit bool
		hint      string
	}{
		{"unauthorized", http.StatusUnauthorized, false, "check that the provider token is valid and has not expired"},
		{"forbidden", http.StatusForbidden, false, "check token permissions, repository access, and provider policy"},
		{"rate_limited", http.StatusForbidden, true, "wait for the provider rate limit to reset before retrying"},
		{"conflict", http.StatusConflict, false, "check the requested resource state and provider validation rules"},
		{
			"validation", http.StatusUnprocessableEntity, false,
			"check the requested resource state and provider validation rules",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a GitHub branch lookup fails with a known HTTP status
			repoDir, shas := writeIndependentMonorepoHistory(t)
			fake := fakeprovider.NewGitHub(t, independentGitHubOptions(shas))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/commits/heads/main") {
					fake.Config.Handler.ServeHTTP(w, r)

					return
				}

				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Github-Request-Id", "request-123")

				if scenario.rateLimit {
					w.Header().Set("X-Ratelimit-Remaining", "0")
				}

				w.WriteHeader(scenario.status)
				_, err := w.Write([]byte(`{"message":"private response body"}`))
				testastic.NoError(t, err)
			}))
			t.Cleanup(server.Close)

			// when: a release fails without verbose logging
			result := binary.RunWithOptions(t,
				[]string{"release", "--config", absoluteTestFile(t, "testdata/release/independent_create/input.yaml")},
				testastic.WithRunWorkDir(repoDir), testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
			)

			// then: the terminal error identifies the request and offers status-specific guidance
			testastic.Equal(t, 1, result.ExitCode)
			testastic.Equal(t, "", result.Stdout)
			output := errorDiagnostics(result.Stderr)
			testastic.Equal(t, 1, strings.Count(output, "ERROR "))
			testastic.Contains(t, output, "status="+strconv.Itoa(scenario.status))
			testastic.Contains(t, output, "provider=github method=GET path=/api/v3/repos/testorg/testrepo/commits/heads/main")
			testastic.Contains(t, output, "request_id=request-123")
			testastic.Contains(t, output, scenario.hint)
			testastic.NotContains(t, result.Stderr, "private response body")
		})
	}
}

func TestDiagnosticsHTTPRetryAttempts(t *testing.T) {
	t.Parallel()

	// given: a GitHub branch lookup returning 502 twice before succeeding on the third attempt
	repoDir, shas := writeIndependentMonorepoHistory(t)
	fake := fakeprovider.NewGitHub(t, independentGitHubOptions(shas))

	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/commits/heads/main") && attempts.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)

			return
		}

		fake.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)

	configPath := filepath.Join(t.TempDir(), "yeet.yaml")
	configContent := `provider: github
branch: main
repository:
  github:
    host: github.com
    owner: testorg
    repo: testrepo
network:
  retry:
    max_attempts: 4
    min_backoff: 1ms
    max_backoff: 5ms
release:
  pull_request_mode: independent
targets:
  api:
    type: path
    path: api/
    tag_prefix: api-v
    changelog:
      file: api/CHANGELOG.md
  web:
    type: path
    path: web/
    tag_prefix: web-v
    changelog:
      file: web/CHANGELOG.md
`
	testastic.NoError(t, os.WriteFile(configPath, []byte(configContent), 0o600))

	// when: running release dry-run with verbose logging
	result := binary.RunWithOptions(t,
		[]string{"release", "--dry-run", "--verbose", "--config", configPath},
		testastic.WithRunWorkDir(repoDir),
		testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
	)

	// then: verbose HTTP trace logs report sequential attempt numbers across retries
	testastic.Equal(t, 0, result.ExitCode)
	testastic.Equal(t, int32(3), attempts.Load())

	var commitLines []string

	for line := range strings.SplitSeq(ansi.Strip(result.Stderr), "\n") {
		if strings.Contains(line, "DEBUG http request completed") &&
			strings.Contains(line, "path=/api/v3/repos/testorg/testrepo/commits/heads/main") {
			commitLines = append(commitLines, line)
		}
	}

	testastic.Len(t, commitLines, 3)

	if len(commitLines) != 3 {
		return
	}

	testastic.Contains(t, commitLines[0], "status=502")
	testastic.Contains(t, commitLines[0], "attempt=1")
	testastic.Contains(t, commitLines[1], "status=502")
	testastic.Contains(t, commitLines[1], "attempt=2")
	testastic.Contains(t, commitLines[2], "status=200")
	testastic.Contains(t, commitLines[2], "attempt=3")
}
