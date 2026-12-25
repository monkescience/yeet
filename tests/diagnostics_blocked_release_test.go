package integration_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

const (
	blockedReleaseToken       = "blocked-release-credential"
	blockedReleasePrivateBody = "private-provider-response"
	blockedReleaseCommitText  = "private commit subject"
	blockedReleaseManualText  = "private pull request text"
	blockedReleaseFastRetry   = "\nnetwork:\n  retry:\n    max_attempts: 2\n    min_backoff: 1ms\n    max_backoff: 2ms\n"
)

type blockedRelease struct {
	configPath string
	repoDir    string
	env        []string
	golden     string
	args       []string
	detail     string
}

func (b blockedRelease) assert(t *testing.T) string {
	t.Helper()

	var output string

	for _, verbose := range []bool{false, true} {
		args := append([]string{"release", "--no-color", "--config", b.configPath}, b.args...)
		if verbose {
			args = append(args, "--verbose")
		}

		result := binary.RunWithOptions(t, args,
			testastic.WithRunWorkDir(b.repoDir), testastic.WithRunEnv(b.env...))

		testastic.Equal(t, 1, result.ExitCode)
		testastic.Equal(t, "", result.Stdout)

		stderr := ansi.Strip(result.Stderr)
		for _, private := range []string{
			blockedReleaseToken, blockedReleasePrivateBody, blockedReleaseCommitText, blockedReleaseManualText,
		} {
			testastic.NotContains(t, stderr, private)
		}

		testastic.Equal(t, verbose, strings.Contains(stderr, "DEBUG "))

		if verbose {
			testastic.Contains(t, stderr, b.detail)
		}

		output = errorDiagnostics(stderr)
		testastic.AssertFile(t, "testdata/diagnostics/"+b.golden+"/stderr.expected.txt", output)
	}

	return output
}

func interceptProvider(
	t *testing.T,
	fake *httptest.Server,
	intercept func(w http.ResponseWriter, r *http.Request) bool,
) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !intercept(w, r) {
			fake.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)

	return server
}

func writeProviderFailure(t *testing.T, w http.ResponseWriter, status int, message string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err := w.Write([]byte(`{"message":"` + message + `"}`))
	testastic.NoError(t, err)
}

func blockedReleaseRepo(t *testing.T, remoteURL, changelog string) (string, []string) {
	t.Helper()

	files := map[string]string{"main.go": "package main\n"}
	if changelog != "" {
		files["CHANGELOG.md"] = changelog
	}

	return fixture.WriteRepoWithHistory(t, remoteURL, "main", []fixture.RepoCommit{
		{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
		{Message: "feat: " + blockedReleaseCommitText, Files: files},
	})
}

func blockedGitHubOptions(shas []string) fakeprovider.GitHubOptions {
	return fakeprovider.GitHubOptions{
		Owner: "testorg", Repo: "testrepo", LatestTag: "v1.0.0",
		BoundarySHA: shas[0], BranchHeadSHA: shas[1], FailOnMutation: true,
	}
}

func blockedGitHubEnv(server *httptest.Server) []string {
	return append(fixture.GitHubEnv(server, "main"), "GITHUB_TOKEN="+blockedReleaseToken)
}

func releaseManifestBody(manifest string) string {
	return blockedReleaseManualText + "\n\n<!-- yeet-release-manifest\n" + manifest + "\n-->\n"
}

func fastRetryConfig(t *testing.T, path string) string {
	t.Helper()

	content := readTestFile(t, path) + blockedReleaseFastRetry
	testastic.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	return path
}

func TestDiagnosticsTagOnAnotherCommit(t *testing.T) {
	t.Parallel()

	const gitHubRemote = "https://github.com/testorg/testrepo.git"

	for _, scenario := range []struct {
		name            string
		existingRelease bool
		tagMissing      bool
		golden          string
	}{
		{name: "tag_only", golden: "tag_on_another_commit"},
		{name: "tag_and_release", existingRelease: true, golden: "tag_on_another_commit"},
		{name: "release_without_tag", existingRelease: true, tagMissing: true, golden: "tag_without_commit"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a merged release whose tag does not resolve to its merge commit
			repoDir, shas := blockedReleaseRepo(t, gitHubRemote, "## [v1.1.0]\n\n* notes\n")
			opts := blockedGitHubOptions(shas)
			opts.MergedPendingRelease = true
			opts.ExistingRelease = scenario.existingRelease
			server := interceptProvider(t, fakeprovider.NewGitHub(t, opts),
				func(w http.ResponseWriter, r *http.Request) bool {
					if strings.HasSuffix(r.URL.Path, "/git/ref/tags/v1.1.0") {
						writeMixedFinalizationResponse(t, w, `{"ref":"refs/tags/v1.1.0"}`)

						return true
					}

					if !strings.HasSuffix(r.URL.Path, "/commits/tags/v1.1.0") {
						return false
					}

					if scenario.tagMissing {
						writeProviderFailure(t, w, http.StatusUnprocessableEntity, "No commit found for SHA: tags/v1.1.0")
					} else {
						writeMixedFinalizationResponse(t, w,
							`{"sha":"`+shas[0]+`","commit":{"message":"`+blockedReleaseCommitText+`"}}`)
					}

					return true
				})

			// when: finalizing the merged release at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, "github"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     scenario.golden,
			}.assert(t)

			// then: the error names the tag and every commit involved without private text
			testastic.Contains(t, output, "expected_commit="+shas[1])
			testastic.Equal(t, !scenario.tagMissing, strings.Contains(output, " commit="+shas[0]))
		})
	}
}

func TestDiagnosticsManifestMismatch(t *testing.T) {
	t.Parallel()

	const defaultTarget = `{"id":"default","type":"path","tag":"v1.1.0","changelog_file":"CHANGELOG.md"}`

	for _, scenario := range []struct {
		name     string
		manifest string
	}{
		{name: "base_branch", manifest: `{"base_branch":"develop","targets":[` + defaultTarget + `]}`},
		{name: "unit", manifest: `{"unit":"target:api","base_branch":"main","targets":[` + defaultTarget + `]}`},
		{name: "channel", manifest: `{"base_branch":"main","channel":"beta","targets":[` + defaultTarget + `]}`},
		{name: "prerelease", manifest: `{"base_branch":"main","prerelease":true,"targets":[` + defaultTarget + `]}`},
		{name: "target", manifest: `{"base_branch":"main","targets":[` +
			`{"id":"api","type":"path","tag":"v1.1.0","changelog_file":"CHANGELOG.md"}]}`},
		{name: "target_type", manifest: `{"base_branch":"main","targets":[` +
			`{"id":"default","type":"derived","tag":"v1.1.0","changelog_file":"CHANGELOG.md"}]}`},
		{name: "changelog_file", manifest: `{"base_branch":"main","targets":[` +
			`{"id":"default","type":"path","tag":"v1.1.0","changelog_file":"docs/CHANGELOG.md"}]}`},
		{name: "tag_prefix", manifest: `{"base_branch":"main","targets":[` +
			`{"id":"default","type":"path","tag":"api-v1.1.0","changelog_file":"CHANGELOG.md"}]}`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a merged combined release whose manifest was planned with another configuration
			repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
			opts := blockedGitHubOptions(shas)
			opts.MergedPendingRelease = true
			opts.MergedPendingReleaseBody = releaseManifestBody(scenario.manifest)
			server := fakeprovider.NewGitHub(t, opts)

			// when: finalizing the merged release at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, "github"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "manifest_" + scenario.name,
			}.assert(t)

			// then: one error names the pull request, the field, and both values
			testastic.Equal(t, 1, strings.Count(output, "ERROR "))
		})
	}

	for _, scenario := range []struct {
		name     string
		manifest string
	}{
		{name: "independent_unit", manifest: `{"unit":"target:old","base_branch":"main","targets":[` +
			`{"id":"old","type":"path","tag":"old-v1.1.0","changelog_file":"old/CHANGELOG.md"}]}`},
		{name: "independent_branch", manifest: `{"unit":"target:web","base_branch":"main","targets":[` +
			`{"id":"web","type":"path","tag":"web-v2.0.1","changelog_file":"web/CHANGELOG.md"}]}`},
		{name: "independent_configured_targets", manifest: `{"unit":"target:api","base_branch":"main",` +
			`"configured_targets":[{"id":"api","type":"path"},{"id":"old","type":"path"}],"targets":[` +
			`{"id":"api","type":"path","tag":"api-v1.1.0","changelog_file":"api/CHANGELOG.md"}]}`},
		{name: "independent_foreign_target", manifest: `{"unit":"target:api","base_branch":"main",` +
			`"configured_targets":[{"id":"api","type":"path"}],"targets":[` +
			`{"id":"web","type":"path","tag":"web-v2.0.1","changelog_file":"web/CHANGELOG.md"}]}`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a merged independent release whose unit no longer matches the configuration
			repoDir, shas := writeIndependentMonorepoHistory(t)
			opts := independentGitHubOptions(shas)
			opts.FailOnMutation = true
			opts.MergedPendingRelease = true
			opts.MergedPendingReleaseBody = releaseManifestBody(scenario.manifest)
			opts.ExistingOpenReleasePRBranch = "yeet/release-main-target-api-21f150df25"
			server := fakeprovider.NewGitHub(t, opts)

			// when: finalizing the merged release at both verbosities
			output := blockedRelease{
				configPath: absoluteTestFile(t, "testdata/release/independent_create/input.yaml"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "manifest_" + scenario.name,
			}.assert(t)

			// then: one error names the pull request, the field, and both values
			testastic.Equal(t, 1, strings.Count(output, "ERROR "))
		})
	}

	t.Run("open_pull_request", func(t *testing.T) {
		t.Parallel()

		// given: an open release pull request that belongs to a unit missing from the configuration
		repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
		opts := blockedGitHubOptions(shas)
		opts.ExistingOpenReleasePRBody = releaseManifestBody(
			`{"unit":"target:api","base_branch":"main","targets":[` + defaultTarget + `]}`)
		server := fakeprovider.NewGitHub(t, opts)

		// when: planning the next release at both verbosities
		output := blockedRelease{
			configPath: providerAutoMergeConfig(t, "github"),
			repoDir:    repoDir,
			env:        blockedGitHubEnv(server),
			golden:     "manifest_open_pull_request",
		}.assert(t)

		// then: one error names the pull request, the field, and both values
		testastic.Equal(t, 1, strings.Count(output, "ERROR "))
	})

	t.Run("malformed_open_pull_request", func(t *testing.T) {
		t.Parallel()

		// given: an open release pull request whose manifest is not valid JSON
		repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
		opts := blockedGitHubOptions(shas)
		opts.ExistingOpenReleasePRBody = releaseManifestBody("{not-json}")
		server := fakeprovider.NewGitHub(t, opts)

		// when: refreshing the open release at both verbosities
		output := blockedRelease{
			configPath: providerAutoMergeConfig(t, "github"),
			repoDir:    repoDir,
			env:        blockedGitHubEnv(server),
			golden:     "manifest_malformed_open_pull_request",
		}.assert(t)

		// then: the error identifies the pull request instead of blaming a provider response
		testastic.NotContains(t, output, "response is not valid JSON")
	})
}

func TestDiagnosticsChangelogEntryMissing(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name      string
		changelog string
	}{
		{name: "changelog_entry_missing", changelog: "# Changelog\n\n## [v1.0.0]\n\n* " + blockedReleaseCommitText + "\n"},
		{name: "changelog_file_missing"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a merged release whose changelog entry is no longer on the release branch
			repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", scenario.changelog)
			opts := blockedGitHubOptions(shas)
			opts.MergedPendingRelease = true
			server := fakeprovider.NewGitHub(t, opts)

			// when: finalizing the merged release at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, "github"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     scenario.name,
			}.assert(t)

			// then: one error names the tag and the changelog file
			testastic.Contains(t, output, "tag=v1.1.0 file_path=CHANGELOG.md")
		})
	}
}

type blockedProvider struct {
	name       string
	remote     string
	fake       func(t *testing.T, shas []string) *httptest.Server
	env        func(server *httptest.Server, branch string) []string
	token      string
	branchHead func(r *http.Request) bool
}

func blockedProviders() []blockedProvider {
	return []blockedProvider{
		{
			name:   "github",
			remote: "https://github.com/testorg/testrepo.git",
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewGitHub(t, blockedGitHubOptions(shas))
			},
			env:        fixture.GitHubEnv,
			token:      "GITHUB_TOKEN",
			branchHead: func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/commits/heads/") },
		},
		{
			name:   "gitlab",
			remote: "https://gitlab.com/group/service.git",
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
					Project: "group/service", LatestTag: "v1.0.0", BoundarySHA: shas[0], BranchHeadSHA: shas[1],
				})
			},
			env:        fixture.GitLabEnv,
			token:      "GITLAB_TOKEN",
			branchHead: func(r *http.Request) bool { return strings.Contains(r.URL.Path, "/repository/branches/") },
		},
		{
			name:   "azuredevops",
			remote: "https://dev.azure.com/contoso/platform/_git/yeet",
			fake: func(t *testing.T, shas []string) *httptest.Server {
				t.Helper()

				return fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
					Organization: "contoso", Project: "platform", Repo: "yeet",
					LatestTag: "v1.0.0", BoundarySHA: shas[0], BranchHeadSHA: shas[1],
				})
			},
			env:   fixture.AzureEnv,
			token: "AZURE_DEVOPS_EXT_PAT",
			branchHead: func(r *http.Request) bool {
				return strings.HasSuffix(r.URL.Path, "/refs") && strings.HasPrefix(r.URL.Query().Get("filter"), "heads/")
			},
		},
	}
}

func (p blockedProvider) environment(server *httptest.Server) []string {
	return append(p.env(server, "main"), p.token+"="+blockedReleaseToken)
}

func TestDiagnosticsConfiguredBranchMissing(t *testing.T) {
	t.Parallel()

	for _, provider := range blockedProviders() {
		t.Run(provider.name, func(t *testing.T) {
			t.Parallel()

			// given: a provider without the configured branch, answering the way that provider does
			repoDir, shas := blockedReleaseRepo(t, provider.remote, "")
			server := interceptProvider(t, provider.fake(t, shas), func(w http.ResponseWriter, r *http.Request) bool {
				if !provider.branchHead(r) {
					return false
				}

				switch provider.name {
				case "github":
					writeProviderFailure(t, w, http.StatusUnprocessableEntity, "No commit found for SHA: heads/main")
				case "gitlab":
					writeProviderFailure(t, w, http.StatusNotFound, "404 Branch Not Found")
				default:
					writeMixedFinalizationResponse(t, w, `{"count":0,"value":[]}`)
				}

				return true
			})

			// when: releasing at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, provider.name),
				repoDir:    repoDir,
				env:        provider.environment(server),
				golden:     "configured_branch_missing",
			}.assert(t)

			// then: one error names the branch and its config key
			testastic.Contains(t, output, "branch=main config_key=branch")
		})
	}

	t.Run("channel", func(t *testing.T) {
		t.Parallel()

		// given: a prerelease channel whose branch does not exist on the provider
		repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
		server := interceptProvider(t, fakeprovider.NewGitHub(t, blockedGitHubOptions(shas)),
			func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/commits/heads/next") {
					return false
				}

				writeProviderFailure(t, w, http.StatusUnprocessableEntity, "No commit found for SHA: heads/next")

				return true
			})
		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github", Branch: "main", Host: "github.com", Owner: "testorg", Repo: "testrepo",
			Channels: map[string]fixture.ChannelOptions{"beta": {Branch: "next", Prerelease: "beta"}},
		})

		// when: previewing the channel at both verbosities
		output := blockedRelease{
			configPath: configPath,
			repoDir:    repoDir,
			env:        blockedGitHubEnv(server),
			golden:     "configured_channel_branch_missing",
			args:       []string{"--dry-run", "--channel", "beta"},
		}.assert(t)

		// then: the config key points to the channel branch
		testastic.Contains(t, output, "branch=next config_key=release.channels.beta.branch")
	})
}

func TestDiagnosticsProviderUnavailable(t *testing.T) {
	t.Parallel()

	for _, provider := range blockedProviders() {
		for _, scenario := range []struct {
			name   string
			status int
		}{
			{name: "unavailable", status: http.StatusServiceUnavailable},
			{name: "rate_limited", status: http.StatusTooManyRequests},
		} {
			t.Run(provider.name+"/"+scenario.name, func(t *testing.T) {
				t.Parallel()

				// given: a provider that keeps refusing the branch lookup until retries are used up
				repoDir, shas := blockedReleaseRepo(t, provider.remote, "")
				server := interceptProvider(t, provider.fake(t, shas), func(w http.ResponseWriter, r *http.Request) bool {
					if !provider.branchHead(r) {
						return false
					}

					w.Header().Set("X-Request-ID", "request-123")
					writeProviderFailure(t, w, scenario.status, blockedReleasePrivateBody)

					return true
				})

				// when: releasing at both verbosities
				output := blockedRelease{
					configPath: fastRetryConfig(t, providerAutoMergeConfig(t, provider.name)),
					repoDir:    repoDir,
					env:        provider.environment(server),
					golden:     "provider_" + scenario.name + "_" + provider.name,
				}.assert(t)

				// then: one error names the provider and the final HTTP status
				testastic.Contains(t, output, "provider="+provider.name)
			})
		}

		t.Run(provider.name+"/unreachable", func(t *testing.T) {
			t.Parallel()

			// given: a provider that drops every branch lookup connection
			repoDir, shas := blockedReleaseRepo(t, provider.remote, "")
			server := interceptProvider(t, provider.fake(t, shas), func(_ http.ResponseWriter, r *http.Request) bool {
				if provider.branchHead(r) {
					panic(http.ErrAbortHandler)
				}

				return false
			})

			// when: releasing at both verbosities
			output := blockedRelease{
				configPath: fastRetryConfig(t, providerAutoMergeConfig(t, provider.name)),
				repoDir:    repoDir,
				env:        provider.environment(server),
				golden:     "provider_unreachable_" + provider.name,
			}.assert(t)

			// then: one error names the provider even though no HTTP status exists
			testastic.Contains(t, output, "provider="+provider.name)
		})
	}
}

func TestDiagnosticsRedirectRefused(t *testing.T) {
	t.Parallel()

	for _, provider := range blockedProviders() {
		t.Run(provider.name, func(t *testing.T) {
			t.Parallel()

			// given: a provider that redirects the branch lookup to a server on another port
			var received atomic.Int32

			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				received.Add(1)
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(target.Close)

			repoDir, shas := blockedReleaseRepo(t, provider.remote, "")
			server := interceptProvider(t, provider.fake(t, shas), func(w http.ResponseWriter, r *http.Request) bool {
				if !provider.branchHead(r) {
					return false
				}

				http.Redirect(w, r, target.URL+r.URL.RequestURI(), http.StatusTemporaryRedirect)

				return true
			})

			// when: releasing at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, provider.name),
				repoDir:    repoDir,
				env:        provider.environment(server),
				golden:     "provider_redirect_refused_" + provider.name,
			}.assert(t)

			// then: one error names the refused origin and the target receives no request
			testastic.Contains(t, output, "endpoint="+target.URL)
			testastic.Equal(t, int32(0), received.Load())
		})
	}
}

func TestDiagnosticsAutoMergeRateLimited(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name      string
		status    int
		exhausted bool
		message   string
		golden    string
	}{
		{
			name: "forbidden", status: http.StatusForbidden, exhausted: true,
			message: blockedReleasePrivateBody, golden: "provider_rate_limited_auto_merge",
		},
		{
			name: "graphql_headers", status: http.StatusOK, exhausted: true,
			message: blockedReleasePrivateBody, golden: "provider_rate_limited_graphql",
		},
		{
			name: "graphql_message", status: http.StatusOK,
			message: "You have exceeded a secondary rate limit. " + blockedReleasePrivateBody,
			golden:  "provider_rate_limited_graphql",
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a release pull request whose GraphQL auto-merge request hits a rate limit
			repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
			opts := blockedGitHubOptions(shas)
			opts.FailOnMutation = false
			server := interceptProvider(t, fakeprovider.NewGitHub(t, opts), func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/graphql") {
					return false
				}

				if scenario.exhausted {
					exhaustGitHubRateLimit(w)
				}

				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(scenario.status)
				_, err := w.Write([]byte(`{"message":"` + scenario.message + `",` +
					`"errors":[{"message":"` + scenario.message + `"}]}`))
				testastic.NoError(t, err)

				return true
			})

			// when: scheduling the auto-merge at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, "github"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     scenario.golden,
				args:       []string{"--auto-merge", "--auto-merge-mode", "provider"},
			}.assert(t)

			// then: the error reports the rate limit instead of a refused merge
			testastic.Contains(t, output, "ERROR provider rate limit exceeded")
		})
	}
}

func exhaustGitHubRateLimit(w http.ResponseWriter) {
	w.Header().Set("X-Ratelimit-Limit", "5000")
	w.Header().Set("X-Ratelimit-Remaining", "0")
	w.Header().Set("X-Ratelimit-Reset", "4102444800")
}

func TestDiagnosticsRateLimitExhaustedBySuccess(t *testing.T) {
	t.Parallel()

	// given: a successful GitHub branch lookup that uses up the last allowed request
	repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
	server := interceptProvider(t, fakeprovider.NewGitHub(t, blockedGitHubOptions(shas)),
		func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/commits/heads/main") {
				exhaustGitHubRateLimit(w)
			}

			return false
		})

	// when: the next lookup is stopped before it reaches the provider
	output := blockedRelease{
		configPath: providerAutoMergeConfig(t, "github"),
		repoDir:    repoDir,
		env:        blockedGitHubEnv(server),
		golden:     "provider_rate_limited_locally",
	}.assert(t)

	// then: the error reports the rate limit instead of missing permissions
	testastic.Contains(t, output, "ERROR provider rate limit exceeded")
}

func TestDiagnosticsProviderUnavailableDuringCheckoutValidation(t *testing.T) {
	t.Parallel()

	for _, dryRun := range []bool{false, true} {
		name := "release"
		if dryRun {
			name = "dry_run"
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// given: a remote head missing from the checkout and a provider that cannot compare the two
			repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
			opts := blockedGitHubOptions(shas)
			opts.BranchHeadSHA = strings.Repeat("a", len(shas[1]))
			server := interceptProvider(t, fakeprovider.NewGitHub(t, opts),
				func(w http.ResponseWriter, r *http.Request) bool {
					if !strings.Contains(r.URL.Path, "/compare/") {
						return false
					}

					writeProviderFailure(t, w, http.StatusServiceUnavailable, blockedReleasePrivateBody)

					return true
				})

			// when: releasing at both verbosities
			output := blockedRelease{
				configPath: fastRetryConfig(t, providerAutoMergeConfig(t, "github")),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     "provider_unavailable_comparison",
				args:       []string{"--dry-run=" + strconv.FormatBool(dryRun)},
			}.assert(t)

			// then: the error blames the provider instead of the checkout
			testastic.NotContains(t, output, "checkout")
		})
	}
}

func TestDiagnosticsTagCreatedConcurrently(t *testing.T) {
	t.Parallel()

	// given: a tag that appears on another commit while the release is being created
	repoDir, shas := blockedReleaseRepo(t, "https://gitlab.com/group/service.git", "## [v1.1.0]\n\n* notes\n")

	var created atomic.Bool

	fake := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
		Project: "group/service", LatestTag: "v1.0.0",
		BoundarySHA: shas[0], BranchHeadSHA: shas[1], MergedPendingRelease: true,
	})
	server := interceptProvider(t, fake, func(w http.ResponseWriter, r *http.Request) bool {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/releases"):
			created.Store(true)
			writeProviderFailure(t, w, http.StatusConflict, blockedReleasePrivateBody)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/releases/v1.1.0") && created.Swap(false):
			writeMixedFinalizationResponse(t, w, `{"tag_name":"v1.1.0","commit":{"id":"`+shas[0]+`"}}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/releases/v1.1.0"):
			writeProviderFailure(t, w, http.StatusNotFound, "404 Not Found")
		default:
			return false
		}

		return true
	})

	// when: publishing the merged release at both verbosities
	output := blockedRelease{
		configPath: providerAutoMergeConfig(t, "gitlab"),
		repoDir:    repoDir,
		env:        append(fixture.GitLabEnv(server, "main"), "GITLAB_TOKEN="+blockedReleaseToken),
		golden:     "tag_created_concurrently",
	}.assert(t)

	// then: the error names both commits instead of only the failed request
	testastic.Contains(t, output, "commit="+shas[0]+" expected_commit="+shas[1])
}

func TestDiagnosticsUnexpectedOperation(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name string
		path string
	}{
		{name: "unexpected_branch_response", path: "/commits/heads/main"},
		{name: "unexpected_tag_response", path: "/repos/testorg/testrepo/tags"},
		{name: "unexpected_pull_request_response", path: "/repos/testorg/testrepo/pulls"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a provider answering one lookup with a body of the wrong shape
			repoDir, shas := blockedReleaseRepo(t, "https://github.com/testorg/testrepo.git", "")
			server := interceptProvider(t, fakeprovider.NewGitHub(t, blockedGitHubOptions(shas)),
				func(w http.ResponseWriter, r *http.Request) bool {
					if !strings.HasSuffix(r.URL.Path, scenario.path) {
						return false
					}

					writeMixedFinalizationResponse(t, w, `"`+blockedReleasePrivateBody+`"`)

					return true
				})

			// when: releasing at both verbosities
			output := blockedRelease{
				configPath: providerAutoMergeConfig(t, "github"),
				repoDir:    repoDir,
				env:        blockedGitHubEnv(server),
				golden:     scenario.name,
				detail:     " failure=unexpected error_type=*json.UnmarshalTypeError",
			}.assert(t)

			// then: the error names the failed operation and points to verbose output, which adds the error type
			testastic.Contains(t, output, "operation=")
			testastic.Contains(t, output, "--verbose")
		})
	}
}
