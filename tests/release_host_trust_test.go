package integration_test

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

func TestReleaseHostTrust(t *testing.T) {
	t.Parallel()

	t.Run("accepts a custom host matching the git remote", func(t *testing.T) {
		t.Parallel()

		// given: an explicit custom host that matches the repository remote.
		repoDir, shas := fixture.WriteRepoWithHistory(
			t,
			"https://github.example/acme/repo.git",
			"main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			},
		)

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.example",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release through the configured provider endpoint.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: host validation succeeds and the release plan is printed.
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(t, "testdata/release/github_https/stdout.expected.txt", result.Stdout)
	})

	t.Run("accepts a custom host matching an ssh git remote with a port", func(t *testing.T) {
		t.Parallel()

		// given: an explicit custom host and an ssh remote on a non-default ssh port.
		repoDir, shas := fixture.WriteRepoWithHistory(
			t,
			"ssh://git@github.example:2222/acme/repo.git",
			"main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: add a thing"},
			},
		)

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.example",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release through the configured provider endpoint.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: the ssh port is ignored during host validation and the release plan is printed.
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(t, "testdata/release/github_https/stdout.expected.txt", result.Stdout)
	})

	t.Run("rejects a custom host that differs from the git remote", func(t *testing.T) {
		t.Parallel()

		// given: an explicit custom host that differs from the repository remote.
		repoDir := fixture.WriteRepo(t, "https://other.example/acme/repo.git")
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.example",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv("GITHUB_TOKEN=test-token"),
		)

		// then: yeet rejects the untrusted host before contacting the provider.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/mismatched_custom_host/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("rejects a defaulted public host when the git remote is self-hosted", func(t *testing.T) {
		t.Parallel()

		// given: provider coordinates without a host and a remote on a self-hosted forge.
		repoDir := fixture.WriteRepo(t, "git@github.example:acme/repo.git")
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv("GITHUB_TOKEN=test-token"),
		)

		// then: yeet refuses to send the token to the public default host.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/defaulted_host_self_hosted_remote/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("rejects a provider host containing a scheme", func(t *testing.T) {
		t.Parallel()

		// given: a provider host configured as a URL instead of a bare hostname.
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "https://github.example",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunEnv("GITHUB_TOKEN=test-token"),
		)

		// then: yeet reports the invalid host format.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/provider_host_with_scheme/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("rejects auto detection for an unsupported forge host", func(t *testing.T) {
		t.Parallel()

		// given: an automatic provider configuration on an unsupported forge host.
		repoDir := fixture.WriteRepo(t, "https://code.example/acme/repo.git")
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
		)

		// then: yeet explains which hosts support automatic detection.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/unsupported_auto_detect_host/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("redacts user info from an invalid remote", func(t *testing.T) {
		t.Parallel()

		// given: an invalid remote URL containing fixture user information.
		const remoteURL = "https://fixture-user:fixture-password@code.example"

		repoDir := fixture.WriteRepo(t, remoteURL)
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
		)

		// then: yeet reports the invalid remote without exposing its user information.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/redacted_invalid_remote/stderr.expected.txt",
			result.Stderr,
		)
		testastic.NotContains(t, result.Stderr, "fixture-password")
	})

	t.Run("reports a missing remote when validating a custom host", func(t *testing.T) {
		t.Parallel()

		// given: a custom host configuration outside a Git repository.
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.example",
			Owner:    "acme",
			Repo:     "repo",
		})

		// when: planning a release.
		result := binary.RunWithOptions(
			t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(t.TempDir()),
			testastic.WithRunEnv("GITHUB_TOKEN=test-token"),
		)

		// then: yeet reports that the host could not be verified against a remote.
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/missing_remote/stderr.expected.txt",
			result.Stderr,
		)
	})
}

func startTrapTLSServer(t *testing.T) (string, string, *atomic.Int32, *atomic.Int32) {
	t.Helper()

	var requests, credentials atomic.Int32

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)

		if r.Header.Get("Authorization") != "" || r.Header.Get("Private-Token") != "" {
			credentials.Add(1)
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	return serverHost(t, server.URL), writeTLSCertFile(t, server), &requests, &credentials
}

func serverHost(t *testing.T, rawURL string) string {
	t.Helper()

	parsed, err := url.Parse(rawURL)
	testastic.NoError(t, err)

	return parsed.Host
}

func writeTLSCertFile(t *testing.T, server *httptest.Server) string {
	t.Helper()

	certPath := filepath.Join(t.TempDir(), "server.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: server.Certificate().Raw,
	})
	testastic.NoError(t, os.WriteFile(certPath, certPEM, 0o600))

	return certPath
}

func TestReleaseHostTrustStrictValidation(t *testing.T) {
	t.Parallel()

	type providerCase struct {
		name      string
		remote    string
		tokenEnv  string
		configFor func(host string) fixture.ConfigOptions
		flagArgs  func(host string) []string
		fake      func(t *testing.T, shas []string) *httptest.Server
		tlsRemote func(host string) string
		golden    string
	}

	providers := []providerCase{
		{
			name:     "github",
			remote:   "https://github.com/acme/repo.git",
			tokenEnv: "GITHUB_TOKEN=host-trust-secret-token",
			configFor: func(host string) fixture.ConfigOptions {
				return fixture.ConfigOptions{
					Provider: "github",
					Branch:   "main",
					Host:     host,
					Owner:    "acme",
					Repo:     "repo",
				}
			},
			flagArgs: func(host string) []string {
				return []string{"--provider", "github", "--host", host, "--owner", "acme", "--repo", "repo"}
			},
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
					Owner:         "acme",
					Repo:          "repo",
					LatestTag:     "v1.0.0",
					BoundarySHA:   shas[0],
					BranchHeadSHA: shas[1],
				})
			},
			tlsRemote: func(host string) string { return "https://" + host + "/acme/repo.git" },
			golden:    "testdata/release/host_port_github/stdout.expected.txt",
		},
		{
			name:     "gitlab",
			remote:   "https://gitlab.com/acme/repo.git",
			tokenEnv: "GITLAB_TOKEN=host-trust-secret-token",
			configFor: func(host string) fixture.ConfigOptions {
				return fixture.ConfigOptions{
					Provider: "gitlab",
					Branch:   "main",
					Host:     host,
					Project:  "acme/repo",
				}
			},
			flagArgs: func(host string) []string {
				return []string{"--provider", "gitlab", "--host", host, "--project", "acme/repo"}
			},
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
					Project:       "acme/repo",
					LatestTag:     "v1.0.0",
					BoundarySHA:   shas[0],
					BranchHeadSHA: shas[1],
				})
			},
			tlsRemote: func(host string) string { return "https://" + host + "/acme/repo.git" },
			golden:    "testdata/release/host_port_gitlab/stdout.expected.txt",
		},
		{
			name:     "azuredevops",
			remote:   "https://dev.azure.com/contoso/platform/_git/yeet",
			tokenEnv: "AZURE_DEVOPS_EXT_PAT=host-trust-secret-token",
			configFor: func(host string) fixture.ConfigOptions {
				return fixture.ConfigOptions{
					Provider:     "azuredevops",
					Branch:       "main",
					Host:         host,
					Organization: "contoso",
					Project:      "platform",
					Repo:         "yeet",
				}
			},
			flagArgs: func(host string) []string {
				return []string{
					"--provider", "azuredevops",
					"--host", host,
					"--project", "platform",
					"--repo", "yeet",
				}
			},
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
					Organization:  "contoso",
					Project:       "platform",
					Repo:          "yeet",
					LatestTag:     "v1.0.0",
					BoundarySHA:   shas[0],
					BranchHeadSHA: shas[1],
				})
			},
			tlsRemote: func(host string) string { return "https://" + host + "/contoso/platform/_git/yeet" },
			golden:    "testdata/release/host_port_azuredevops/stdout.expected.txt",
		},
	}

	maliciousSuffixes := []struct {
		name   string
		suffix string
	}{
		{name: "query", suffix: "?.visualstudio.com"},
		{name: "fragment", suffix: "#.visualstudio.com"},
		{name: "backslash", suffix: `\.visualstudio.com`},
		{name: "percent", suffix: "%2f.visualstudio.com"},
		{name: "userinfo", suffix: "@.visualstudio.com"},
		{name: "path", suffix: "/.visualstudio.com"},
		{name: "double_port", suffix: ":443"},
	}

	for _, provider := range providers {
		for _, source := range []string{"config", "flag"} {
			for _, malformed := range maliciousSuffixes {
				t.Run(provider.name+"/"+source+"/rejects_"+malformed.name, func(t *testing.T) {
					t.Parallel()

					// given: an attacker TLS server whose address is smuggled into host before a trusted suffix.
					trapHost, certPath, requests, credentials := startTrapTLSServer(t)
					maliciousHost := trapHost + malformed.suffix
					repoDir, _ := fixture.WriteRepoWithHistory(
						t,
						provider.remote,
						"main",
						[]fixture.RepoCommit{
							{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
							{Message: "feat: add a thing"},
						},
					)

					var configPath string

					args := []string{"release", "--dry-run"}

					if source == "config" {
						configPath = fixture.WriteConfig(t, provider.configFor(strconv.Quote(maliciousHost)))
						args = append(args, "--config", configPath)
					} else {
						base := provider.configFor("")
						configPath = fixture.WriteConfig(t, base)
						args = append(args, "--config", configPath)
						args = append(args, provider.flagArgs(maliciousHost)...)
					}

					// when: invoking yeet release with a valid provider token and trusted TLS cert.
					result := binary.RunWithOptions(
						t,
						args,
						testastic.WithRunWorkDir(repoDir),
						testastic.WithRunEnv(
							provider.tokenEnv,
							"SSL_CERT_FILE="+certPath,
							"GITHUB_REF_NAME=main",
						),
					)

					// then: yeet fails before sending any request or credential to the attacker server.
					testastic.Equal(t, 1, result.ExitCode)
					testastic.Contains(t, result.Stderr, "ERROR provider host could not be trusted: provider host is invalid")
					testastic.Contains(t, result.Stderr, "provider="+provider.name)
					testastic.Equal(t, int32(0), requests.Load())
					testastic.Equal(t, int32(0), credentials.Load())
				})
			}
		}

		for _, source := range []string{"config", "flag"} {
			t.Run(provider.name+"/"+source+"/accepts_valid_port", func(t *testing.T) {
				t.Parallel()

				// given: a self-hosted TLS provider on a custom port matching the repository remote.
				tlsServer := httptest.NewUnstartedServer(nil)
				t.Cleanup(tlsServer.Close)

				hostWithPort := tlsServer.Listener.Addr().String()

				repoDir, shas := fixture.WriteRepoWithHistory(
					t,
					provider.tlsRemote(hostWithPort),
					"main",
					[]fixture.RepoCommit{
						{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
						{Message: "feat: add a thing"},
					},
				)
				fake := provider.fake(t, shas)
				tlsServer.Config.Handler = fake.Config.Handler
				tlsServer.StartTLS()

				certPath := writeTLSCertFile(t, tlsServer)

				var configPath string

				args := []string{"release", "--dry-run"}

				if source == "config" {
					configPath = fixture.WriteConfig(t, provider.configFor(strconv.Quote(hostWithPort)))
					args = append(args, "--config", configPath)
				} else {
					configPath = fixture.WriteConfig(t, provider.configFor(""))
					args = append(args, "--config", configPath)
					args = append(args, provider.flagArgs(hostWithPort)...)
				}

				// when: planning a release directly against the host:port endpoint without a URL override.
				result := binary.RunWithOptions(
					t,
					args,
					testastic.WithRunWorkDir(repoDir),
					testastic.WithRunEnv(
						provider.tokenEnv,
						"SSL_CERT_FILE="+certPath,
						"GITHUB_REF=refs/heads/main",
						"GITHUB_REF_NAME=main",
					),
				)

				// then: yeet accepts the valid host:port and plans the release.
				testastic.Equal(t, 0, result.ExitCode)
				testastic.AssertFile(t, provider.golden, result.Stdout)
			})
		}
	}
}
