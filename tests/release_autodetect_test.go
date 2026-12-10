package integration_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

var autodetectHistory = []fixture.RepoCommit{
	{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
	{Message: "feat: add a thing"},
}

func TestReleaseAutoDetect(t *testing.T) {
	t.Parallel()

	t.Run("github https remote auto-detects owner/repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin is an https GitHub URL, plus a fake GitHub server
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/acme/repo.git", "main", autodetectHistory)

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: auto-detect resolves the GitHub coordinates and dry-run succeeds
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/github_https/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("github scp-style ssh remote auto-detects owner/repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin is an scp-style git@ URL
		repoDir, shas := fixture.WriteRepoWithHistory(t, "git@github.com:acme/repo.git", "main", autodetectHistory)

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: scp parser yields the same owner/repo as the https variant
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/github_ssh/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("github insteadOf remote rewrite auto-detects owner/repo and local branch", func(t *testing.T) {
		t.Parallel()

		// given: a git repo using a shorthand origin URL rewritten by url.insteadOf
		repoDir, shas := fixture.WriteRepoWithHistory(t, "gh:acme/repo.git", "main", autodetectHistory)
		fixture.AddInsteadOfRewrite(t, repoDir, "https://github.com/", "gh:")

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running without CI branch env vars so yeet reads branch and remote config locally
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(
				"GITHUB_TOKEN=test-token",
				"GITHUB_URL="+server.URL+"/api/v3/",
				"GITHUB_REF_NAME=",
				"CI_COMMIT_BRANCH=",
				"BRANCH_NAME=",
			),
		)

		// then: yeet rewrites gh: to github.com, detects acme/repo, and reads the local main branch
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/github_https/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("github global insteadOf remote rewrite auto-detects owner/repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo using a shorthand origin URL and a global gitconfig rewriting gh:
		repoDir, shas := fixture.WriteRepoWithHistory(t, "gh:acme/repo.git", "main", autodetectHistory)

		globalConfig := filepath.Join(t.TempDir(), "gitconfig")
		err := os.WriteFile(globalConfig, []byte("[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"), 0o600)
		testastic.NoError(t, err)

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "acme",
			Repo:          "repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running with GIT_CONFIG_GLOBAL pointing to the global rewrite config
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(
				"GITHUB_TOKEN=test-token",
				"GITHUB_URL="+server.URL+"/api/v3/",
				"GITHUB_REF_NAME=",
				"CI_COMMIT_BRANCH=",
				"BRANCH_NAME=",
				"GIT_CONFIG_GLOBAL="+globalConfig,
			),
		)

		// then: yeet applies the global insteadOf rewrite rule and detects acme/repo
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/github_https/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("github insteadOf rewrites from git config sources auto-detect owner/repo", func(t *testing.T) {
		t.Parallel()

		rewriteConfig := "[url \"git@github.com:\"]\n\tinsteadOf = gh:\n"

		testCases := []struct {
			name  string
			setup func(t *testing.T, repoDir string) []string
		}{
			{
				name: "relative GIT_CONFIG_GLOBAL with includeIf gitdir relative to the config file",
				setup: func(t *testing.T, repoDir string) []string {
					t.Helper()

					writeGitConfigFile(t, filepath.Join(repoDir, "rewrite.gitconfig"), rewriteConfig)
					writeGitConfigFile(t, filepath.Join(repoDir, "global.gitconfig"),
						"[includeIf \"gitdir:./\"]\n\tpath = rewrite.gitconfig\n"+
							"[includeIf \"gitdir:./missing/\"]\n\tpath = missing.gitconfig\n")

					return []string{"GIT_CONFIG_GLOBAL=global.gitconfig"}
				},
			},
			{
				name: "global include.path and case-insensitive includeIf under the home directory",
				setup: func(t *testing.T, repoDir string) []string {
					t.Helper()

					homeDir := filepath.Dir(repoDir)
					globalConfig := filepath.Join(t.TempDir(), "gitconfig")

					writeGitConfigFile(t, filepath.Join(homeDir, "rewrite.gitconfig"), rewriteConfig)
					writeGitConfigFile(t, globalConfig,
						"[include]\n\tpath = ~/missing.gitconfig\n"+
							"[includeIf \"gitdir/i:~/\"]\n\tpath = ~/rewrite.gitconfig\n")

					return []string{"HOME=" + homeDir, "USERPROFILE=" + homeDir, "GIT_CONFIG_GLOBAL=" + globalConfig}
				},
			},
			{
				name: "system git config starting with a UTF-8 byte order mark",
				setup: func(t *testing.T, _ string) []string {
					t.Helper()

					systemConfig := filepath.Join(t.TempDir(), "gitconfig")
					writeGitConfigFile(t, systemConfig, "\xef\xbb\xbf"+rewriteConfig)

					return []string{"GIT_CONFIG_NOSYSTEM=0", "GIT_CONFIG_SYSTEM=" + systemConfig}
				},
			},
			{
				name: "GIT_CONFIG_COUNT environment rules",
				setup: func(t *testing.T, _ string) []string {
					t.Helper()

					return []string{
						"GIT_CONFIG_COUNT=2",
						"GIT_CONFIG_KEY_0=core.editor",
						"GIT_CONFIG_VALUE_0=vi",
						"GIT_CONFIG_KEY_1=url.git@github.com:.insteadOf",
						"GIT_CONFIG_VALUE_1=gh:",
					}
				},
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// given: a git repo using a shorthand origin URL and a gh: rewrite from one git config source
				repoDir, shas := fixture.WriteRepoWithHistory(t, "gh:acme/repo.git", "main", autodetectHistory)
				gitConfigEnv := tc.setup(t, repoDir)

				server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
					Owner:         "acme",
					Repo:          "repo",
					LatestTag:     "v1.0.0",
					BoundarySHA:   shas[0],
					BranchHeadSHA: shas[1],
				})

				configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

				// when: running a dry-run release with that git config source in effect
				result := binary.RunWithOptions(t,
					[]string{"release", "--dry-run", "--config", configPath},
					testastic.WithRunWorkDir(repoDir),
					testastic.WithRunEnv(append([]string{
						"GITHUB_TOKEN=test-token",
						"GITHUB_URL=" + server.URL + "/api/v3/",
						"GITHUB_REF_NAME=",
						"CI_COMMIT_BRANCH=",
						"BRANCH_NAME=",
					}, gitConfigEnv...)...),
				)

				// then: yeet applies the rewrite and detects acme/repo
				testastic.Equal(t, 0, result.ExitCode)
				testastic.AssertFile(
					t,
					"testdata/release/github_https/stdout.expected.txt",
					result.Stdout,
				)
			})
		}
	})

	t.Run("gitlab nested-group remote auto-detects full project path", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin points at a nested GitLab group
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://gitlab.com/group/sub/repo.git", "main", autodetectHistory)

		server := fakeprovider.NewGitLab(t, fakeprovider.GitLabOptions{
			Project:       "group/sub/repo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitLabEnv(server, "main")...),
		)

		// then: yeet preserves the full nested project path
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/gitlab_nested_group/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("azuredevops cloud https remote auto-detects org/project/repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin is an Azure DevOps cloud https URL
		repoDir, shas := fixture.WriteRepoWithHistory(
			t, "https://dev.azure.com/contoso/platform/_git/yeet", "main", autodetectHistory)

		server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
			Organization:  "contoso",
			Project:       "platform",
			Repo:          "yeet",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
		)

		// then: the Azure URL parser yields org/project/repo and dry-run succeeds
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/azuredevops_https/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("azuredevops ssh remote auto-detects org/project/repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin is the v3 ssh form
		repoDir, shas := fixture.WriteRepoWithHistory(
			t, "git@ssh.dev.azure.com:v3/contoso/platform/yeet", "main", autodetectHistory)

		server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
			Organization:  "contoso",
			Project:       "platform",
			Repo:          "yeet",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
		)

		// then: the v3 ssh parser resolves the same coordinates as the https form
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/azuredevops_ssh/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("azuredevops ssh remote decodes percent-encoded project and repo", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose v3 ssh origin percent-encodes spaces in project and repo
		repoDir, shas := fixture.WriteRepoWithHistory(
			t, "git@ssh.dev.azure.com:v3/contoso/Fabrikam%20Fiber/Fabrikam%20Fiber", "main", autodetectHistory)

		server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
			Organization:  "contoso",
			Project:       "Fabrikam Fiber",
			Repo:          "Fabrikam Fiber",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
		)

		// then: yeet calls the API with the decoded names and escapes them again in web links
		testastic.Equal(t, 0, result.ExitCode)
		testastic.Contains(t, result.Stdout, "1.0.0 → 1.1.0")
		testastic.Contains(t, result.Stdout, "/contoso/Fabrikam%20Fiber/_git/Fabrikam%20Fiber/")
		testastic.NotContains(t, result.Stdout, "Fabrikam Fiber/_git")
	})

	t.Run("azuredevops legacy visualstudio remote auto-detects coordinates", func(t *testing.T) {
		t.Parallel()

		// given: a git repo whose origin uses the legacy *.visualstudio.com host
		repoDir, shas := fixture.WriteRepoWithHistory(
			t, "https://contoso.visualstudio.com/platform/_git/yeet", "main", autodetectHistory)

		server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
			Organization:  "contoso",
			Project:       "platform",
			Repo:          "yeet",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

		// when: running `yeet release --dry-run` from inside that repo
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
		)

		// then: the legacy host parser still maps to the modern coordinates
		testastic.Equal(t, 0, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/azuredevops_visualstudio/stdout.expected.txt",
			result.Stdout,
		)
	})

	t.Run("azuredevops legacy DefaultCollection and ssh:// URLs auto-detect coordinates", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name      string
			remoteURL string
		}{
			{
				name:      "legacy DefaultCollection https",
				remoteURL: "https://contoso.visualstudio.com/DefaultCollection/platform/_git/yeet",
			},
			{
				name:      "cloud ssh URL with explicit port",
				remoteURL: "ssh://git@ssh.dev.azure.com:22/v3/contoso/platform/yeet",
			},
			{
				name:      "legacy visualstudio scp ssh",
				remoteURL: "contoso@vs-ssh.visualstudio.com:v3/contoso/platform/yeet",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// given: a git repo whose origin uses one of the newly recognized Azure DevOps formats
				repoDir, shas := fixture.WriteRepoWithHistory(t, tc.remoteURL, "main", autodetectHistory)

				server := fakeprovider.NewAzure(t, fakeprovider.AzureOptions{
					Organization:  "contoso",
					Project:       "platform",
					Repo:          "yeet",
					LatestTag:     "v1.0.0",
					BoundarySHA:   shas[0],
					BranchHeadSHA: shas[1],
				})

				configPath := fixture.WriteConfig(t, fixture.ConfigOptions{Branch: "main"})

				// when: running `yeet release --dry-run` from inside that repo
				result := binary.RunWithOptions(t,
					[]string{"release", "--dry-run", "--config", configPath},
					testastic.WithRunWorkDir(repoDir),
					testastic.WithRunEnv(fixture.AzureEnv(server, "main")...),
				)

				// then: auto-detection resolves the same org/project/repo and succeeds
				testastic.Equal(t, 0, result.ExitCode)
				testastic.AssertFile(
					t,
					"testdata/release/azuredevops_visualstudio/stdout.expected.txt",
					result.Stdout,
				)
			})
		}
	})
}

func writeGitConfigFile(t *testing.T, path, content string) {
	t.Helper()

	err := os.WriteFile(path, []byte(content), 0o600)
	testastic.NoError(t, err)
}
