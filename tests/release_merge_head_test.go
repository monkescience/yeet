package integration_test

import (
	"net/http/httptest"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

type mergeHeadScenario struct {
	name      string
	provider  string
	remoteURL string
	mode      string
	requests  int
	env       func(server *httptest.Server, branch string) []string
	server    func(
		t *testing.T, shas []string, replacement fakeprovider.HeadReplacement, requests int,
	) *httptest.Server
}

func gitHubMergeHeadScenario(name, mode string, adjust func(opts *fakeprovider.GitHubOptions)) mergeHeadScenario {
	return mergeHeadScenario{
		name: name, provider: "github", mode: mode, requests: 1,
		remoteURL: "https://github.com/testorg/testrepo.git", env: fixture.GitHubEnv,
		server: func(
			t *testing.T, shas []string, replacement fakeprovider.HeadReplacement, requests int,
		) *httptest.Server {
			t.Helper()

			opts := fakeprovider.GitHubOptions{
				Owner: "testorg", Repo: "testrepo", LatestTag: "v1.0.0",
				BoundarySHA: shas[0], BranchHeadSHA: shas[1], HeadReplacement: replacement,
				AssertAutoMergeRequests: true, ExpectedAutoMergeRequests: requests, ForbidPublication: true,
			}
			adjust(&opts)

			return fakeprovider.NewGitHub(t, opts)
		},
	}
}

func gitLabMergeHeadScenario(name, mode string, adjust func(opts *fakeprovider.GitLabOptions)) mergeHeadScenario {
	return mergeHeadScenario{
		name: name, provider: "gitlab", mode: mode, requests: 1,
		remoteURL: "https://gitlab.com/group/service.git", env: fixture.GitLabEnv,
		server: func(
			t *testing.T, shas []string, replacement fakeprovider.HeadReplacement, requests int,
		) *httptest.Server {
			t.Helper()

			opts := fakeprovider.GitLabOptions{
				Project: "group/service", LatestTag: "v1.0.0",
				BoundarySHA: shas[0], BranchHeadSHA: shas[1], HeadReplacement: replacement,
				AssertAutoMergeRequests: true, ExpectedAutoMergeRequests: requests, ForbidPublication: true,
			}
			adjust(&opts)

			return fakeprovider.NewGitLab(t, opts)
		},
	}
}

func mergeHeadScenarios() []mergeHeadScenario {
	scenarios := []mergeHeadScenario{
		gitHubMergeHeadScenario("github_direct", "direct", func(*fakeprovider.GitHubOptions) {}),
		gitHubMergeHeadScenario("github_provider", "provider", func(*fakeprovider.GitHubOptions) {}),
		gitHubMergeHeadScenario("github_provider_queue", "provider", func(opts *fakeprovider.GitHubOptions) {
			opts.MergeQueue = true
			opts.ExpectedAutoMergeOperation = "enqueuePullRequest"
		}),
		gitLabMergeHeadScenario("gitlab_direct", "direct", func(*fakeprovider.GitLabOptions) {}),
		gitLabMergeHeadScenario("gitlab_provider", "provider", func(*fakeprovider.GitLabOptions) {}),
		gitLabMergeHeadScenario("gitlab_provider_train", "provider", func(opts *fakeprovider.GitLabOptions) {
			opts.MergeTrain = true
		}),
		{
			name: "azuredevops_direct", provider: "azuredevops", mode: "direct",
			remoteURL: "https://dev.azure.com/contoso/platform/_git/yeet", env: fixture.AzureEnv,
			server: func(
				t *testing.T, shas []string, replacement fakeprovider.HeadReplacement, _ int,
			) *httptest.Server {
				t.Helper()

				return fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
					Organization: "contoso", Project: "platform", Repo: "yeet", LatestTag: "v1.0.0",
					BoundarySHA: shas[0], BranchHeadSHA: shas[1], HeadReplacement: replacement,
				})
			},
		},
	}

	for index := range scenarios {
		if scenarios[index].mode == "direct" {
			scenarios[index].requests = 0
		}
	}

	return scenarios
}

func runMergeHeadScenario(
	t *testing.T,
	scenario mergeHeadScenario,
	replacement fakeprovider.HeadReplacement,
	requests int,
) *testastic.RunResult {
	t.Helper()

	repoDir, shas := providerAutoMergeRepo(t, scenario.remoteURL)
	server := scenario.server(t, shas, replacement, requests)

	return binary.RunWithOptions(t,
		[]string{
			"release", "--auto-merge", "--auto-merge-mode", scenario.mode,
			"--config", providerAutoMergeConfig(t, scenario.provider),
		},
		testastic.WithRunWorkDir(repoDir),
		testastic.WithRunEnv(scenario.env(server, "main")...),
	)
}

func TestReleaseRefusesHeadReplacedBeforeMergeCheck(t *testing.T) {
	t.Parallel()

	scenarios := append(mergeHeadScenarios(),
		gitHubMergeHeadScenario("github_provider_scheduled", "provider", func(opts *fakeprovider.GitHubOptions) {
			opts.ExistingOpenReleasePRBody = providerAutoMergeManifest()
			opts.AutoMergeAlreadyEnabled = true
		}),
		gitLabMergeHeadScenario("gitlab_provider_scheduled", "provider", func(opts *fakeprovider.GitLabOptions) {
			opts.ExistingOpenReleasePRBody = providerAutoMergeManifest()
			opts.AutoMergeAlreadyEnabled = true
		}),
	)

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a foreign commit replaces the release branch head right after yeet's push
			const replacement = fakeprovider.HeadReplacedBeforeMergeCheck

			// when: the CLI auto-merges the release pull request
			result := runMergeHeadScenario(t, scenario, replacement, 0)

			// then: yeet names the foreign head and sends no merge request
			testastic.Equal(t, 1, result.ExitCode)
			testastic.AssertFile(t,
				"testdata/release/merge_head_replaced_before_check/"+scenario.name+".stderr.expected.txt",
				result.Stderr,
			)
		})
	}
}

func TestReleaseRefusesHeadReplacedBeforeMergeRequest(t *testing.T) {
	t.Parallel()

	for _, scenario := range mergeHeadScenarios() {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a foreign commit replaces the head between yeet's check and its merge request
			const replacement = fakeprovider.HeadReplacedBeforeMergeRequest

			// when: the CLI auto-merges the release pull request
			result := runMergeHeadScenario(t, scenario, replacement, scenario.requests)

			// then: the provider refuses the pinned commit and yeet reports it without publishing
			testastic.Equal(t, 1, result.ExitCode)
			testastic.AssertFile(t,
				"testdata/release/merge_head_replaced_before_request/"+scenario.name+".stderr.expected.txt",
				result.Stderr,
			)
		})
	}
}

func TestReleaseRefusesHeadReplacedDuringMerge(t *testing.T) {
	t.Parallel()

	// given: GitLab completes an accepted merge later, with a foreign commit as the merged head
	scenario := gitLabMergeHeadScenario("gitlab_direct", "direct", func(opts *fakeprovider.GitLabOptions) {
		opts.AsynchronousMerge = true
	})

	// when: the CLI waits for the merge to finalize
	result := runMergeHeadScenario(t, scenario, fakeprovider.HeadReplacedDuringMerge, 0)

	// then: yeet names the foreign head and publishes nothing
	testastic.Equal(t, 1, result.ExitCode)
	testastic.AssertFile(t,
		"testdata/release/merge_head_replaced_during_merge/gitlab_direct.stderr.expected.txt",
		result.Stderr,
	)
}
