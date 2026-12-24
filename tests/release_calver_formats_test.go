package integration_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/testsupport/fakeprovider"
	"github.com/monkescience/yeet/tests/internal/fixture"
)

func TestReleaseCalVerFormats(t *testing.T) {
	t.Parallel()

	formats := []struct {
		name   string
		format string
		tag    string
	}{
		{name: "YYYY.0M.MICRO", format: "YYYY.0M.MICRO", tag: "v2025.05.0"},
		{name: "YY.M.MICRO", format: "YY.M.MICRO", tag: "v25.5.0"},
		{name: "YYYY.0M.0D.MICRO", format: "YYYY.0M.0D.MICRO", tag: "v2025.05.14.0"},
		{name: "YYYY.M.MICRO", format: "YYYY.M.MICRO", tag: "v2025.5.0"},
		{name: "YYYY.W.MICRO", format: "YYYY.W.MICRO", tag: "v2025.20.0"},
		{name: "YY.M.D.MICRO", format: "YY.M.D.MICRO", tag: "v25.5.14.0"},
	}

	for _, tc := range formats {
		t.Run("github calver "+tc.name, func(t *testing.T) {
			t.Parallel()

			// given: a calver project with the given format
			repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
				[]fixture.RepoCommit{
					{Message: "chore: release", Tag: tc.tag},
					{Message: "feat: add a thing"},
				})

			server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
				Owner:         "testorg",
				Repo:          "testrepo",
				LatestTag:     tc.tag,
				BoundarySHA:   shas[0],
				BranchHeadSHA: shas[1],
			})

			configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
				Provider:     "github",
				Branch:       "main",
				Host:         "github.com",
				Owner:        "testorg",
				Repo:         "testrepo",
				Versioning:   "calver",
				CalVerFormat: tc.format,
			})

			// when: invoking `yeet release --dry-run`
			result := binary.RunWithOptions(t,
				[]string{"release", "--dry-run", "--config", configPath},
				testastic.WithRunWorkDir(repoDir),
				testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
			)

			// then: yeet plans the next calver and exits 0
			testastic.Equal(t, 0, result.ExitCode)
		})
	}
}

func TestReleaseCalVerDefaultFormat(t *testing.T) {
	t.Parallel()

	t.Run("github first release is valid semver", func(t *testing.T) {
		t.Parallel()

		// given: a calver project without a format setting or a previous release
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: bootstrap"},
				{Message: "feat: ship feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "testorg",
			Repo:          "testrepo",
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:   "github",
			Branch:     "main",
			Host:       "github.com",
			Owner:      "testorg",
			Repo:       "testrepo",
			Versioning: "calver",
		})

		// when: invoking `yeet release --dry-run`
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: the planned version has an unpadded month
		testastic.Equal(t, 0, result.ExitCode)
		testastic.True(t, regexp.MustCompile(`Version +→ \d{4}\.[1-9]\d?\.1\n`).MatchString(result.Stdout))
	})

	t.Run("github continues from a zero-padded tag", func(t *testing.T) {
		t.Parallel()

		// given: a calver project without a format setting and with a zero-padded release tag
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "feat: already released feature"},
				{Message: "chore: release", Tag: "v2026.09.3"},
				{Message: "feat: unreleased feature"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "testorg",
			Repo:          "testrepo",
			LatestTag:     "v2026.09.3",
			BoundarySHA:   shas[1],
			BranchHeadSHA: shas[2],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:   "github",
			Branch:     "main",
			Host:       "github.com",
			Owner:      "testorg",
			Repo:       "testrepo",
			Versioning: "calver",
		})

		// when: invoking `yeet release --dry-run`
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: only commits after the padded tag are planned, under an unpadded version
		testastic.Equal(t, 0, result.ExitCode)
		testastic.True(t,
			regexp.MustCompile(`Version +2026\.9\.3 → \d{4}\.[1-9]\d?\.\d+\n`).MatchString(result.Stdout))
		testastic.Contains(t, result.Stdout, "unreleased feature")
		testastic.NotContains(t, result.Stdout, "already released feature")
	})

	t.Run("github combined pull request names the zero-padded tag", func(t *testing.T) {
		t.Parallel()

		// given: a combined release without a format setting, where one target has zero-padded tags
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{
					Message: "chore: release api",
					Tag:     "api/v2026.09.3",
					Files:   map[string]string{"api/auth.go": "package api\n"},
				},
				{
					Message: "feat: share auth client",
					Files:   map[string]string{"api/auth.go": "package api // v2\n", "web/auth.go": "package web\n"},
				},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "testorg",
			Repo:          "testrepo",
			LatestTag:     "api/v2026.09.3",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
			ExpectedCreatedPullRequests: []fakeprovider.GitHubPullRequestExpectation{{
				Title:    "chore: release wave",
				Head:     "yeet/release-main",
				Base:     "main",
				BodyFile: "testdata/release/github_calver_default_names_padded_tag/pull_request.expected.md",
			}},
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider:   "github",
			Branch:     "main",
			Host:       "github.com",
			Owner:      "testorg",
			Repo:       "testrepo",
			Versioning: "calver",
			Targets: []fixture.TargetOptions{
				{Name: "api", Path: "api/", TagPrefix: "api/v"},
				{Name: "web", Path: "web/", TagPrefix: "web/v"},
			},
		})

		// when: invoking `yeet release`
		result := binary.RunWithOptions(t,
			[]string{"release", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: the pull request shows the existing padded tag and unpadded new tags
		testastic.Equal(t, 0, result.ExitCode)
	})
}

func TestReleaseCalVerOptionalMicro(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		tag         string
		versionLine string
	}{
		{name: "date-only tag", tag: "v2025.05.14", versionLine: "Version     2025.05.14 → "},
		{name: "tag with micro", tag: "v2025.05.14.1", versionLine: "Version     2025.05.14.1 → "},
		{name: "tag with explicit micro 0 is ignored", tag: "v2025.05.14.0", versionLine: "Version      → "},
	}

	for _, tc := range testCases {
		t.Run("github "+tc.name, func(t *testing.T) {
			t.Parallel()

			// given: a calver project with an optional micro segment and one tagged release
			repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
				[]fixture.RepoCommit{
					{Message: "chore: release", Tag: tc.tag},
					{Message: "feat: add a thing"},
				})

			server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
				Owner:         "testorg",
				Repo:          "testrepo",
				LatestTag:     tc.tag,
				BoundarySHA:   shas[0],
				BranchHeadSHA: shas[1],
			})

			configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
				Provider:     "github",
				Branch:       "main",
				Host:         "github.com",
				Owner:        "testorg",
				Repo:         "testrepo",
				Versioning:   "calver",
				CalVerFormat: "YYYY.0M.0D[.MICRO]",
			})

			// when: invoking `yeet release --dry-run`
			result := binary.RunWithOptions(t,
				[]string{"release", "--dry-run", "--config", configPath},
				testastic.WithRunWorkDir(repoDir),
				testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
			)

			// then: yeet plans from the tag only when it is a canonical version for the format
			testastic.Equal(t, 0, result.ExitCode)
			testastic.Contains(t, result.Stdout, tc.versionLine)
		})
	}
}

func TestReleaseCalVerDefaultTimezoneIsUTC(t *testing.T) {
	t.Parallel()

	for _, tz := range []string{"Pacific/Kiritimati", "Etc/GMT+12"} {
		t.Run("github calver with TZ="+tz, func(t *testing.T) {
			t.Parallel()

			// given: a daily calver project without a timezone setting, run on a machine far from UTC
			repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
				[]fixture.RepoCommit{
					{Message: "chore: bootstrap"},
					{Message: "feat: ship feature"},
				})

			server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
				Owner:         "testorg",
				Repo:          "testrepo",
				BranchHeadSHA: shas[1],
			})

			configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
				Provider:     "github",
				Branch:       "main",
				Host:         "github.com",
				Owner:        "testorg",
				Repo:         "testrepo",
				Versioning:   "calver",
				CalVerFormat: "YYYY.0M.0D.MICRO",
			})

			// when: invoking `yeet release --dry-run`
			before := time.Now().UTC().Format("2006.01.02")
			result := binary.RunWithOptions(t,
				[]string{"release", "--dry-run", "--config", configPath},
				testastic.WithRunWorkDir(repoDir),
				testastic.WithRunEnv(append(fixture.GitHubEnv(server, "main"), "TZ="+tz)...),
			)
			after := time.Now().UTC().Format("2006.01.02")

			// then: the planned version uses the UTC date, not the machine's local date
			testastic.Equal(t, 0, result.ExitCode)

			if before == after {
				testastic.Contains(t, result.Stdout, " → "+before+".")
			} else {
				testastic.True(t, strings.Contains(result.Stdout, " → "+before+".") ||
					strings.Contains(result.Stdout, " → "+after+"."))
			}
		})
	}
}

func TestReleaseCalVerDayFirstFormatUsesLatestTag(t *testing.T) {
	t.Parallel()

	// given: a day-first calver project whose newest tag sorts lower by leading day token
	repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
		[]fixture.RepoCommit{
			{Message: "chore: release", Tag: "v20.02.2026.1"},
			{Message: "feat: already released feature", Tag: "v05.03.2026.1"},
			{Message: "feat: unreleased feature"},
		})

	server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
		Owner:         "testorg",
		Repo:          "testrepo",
		LatestTag:     "v05.03.2026.1",
		ExtraTags:     []string{"v20.02.2026.1"},
		BoundarySHA:   shas[1],
		TagSHAs:       map[string]string{"v20.02.2026.1": shas[0], "v05.03.2026.1": shas[1]},
		BranchHeadSHA: shas[2],
	})

	configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
		Provider:     "github",
		Branch:       "main",
		Host:         "github.com",
		Owner:        "testorg",
		Repo:         "testrepo",
		Versioning:   "calver",
		CalVerFormat: "0D.0M.YYYY.MICRO",
	})

	// when: invoking `yeet release --dry-run`
	result := binary.RunWithOptions(t,
		[]string{"release", "--dry-run", "--config", configPath},
		testastic.WithRunWorkDir(repoDir),
		testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
	)

	// then: only commits after the chronologically latest tag are planned
	testastic.Equal(t, 0, result.ExitCode)
	testastic.Contains(t, result.Stdout, "unreleased feature")
	testastic.NotContains(t, result.Stdout, "already released feature")
}

func TestReleaseCalVerInvalidFormats(t *testing.T) {
	t.Parallel()

	invalidFormats := []struct {
		name         string
		format       string
		expectedFile string
	}{
		{
			name:         "missing year",
			format:       "M.D",
			expectedFile: "testdata/release/rejects_missing_year/stderr.expected.txt",
		},
		{
			name:         "duplicate year tokens",
			format:       "YYYY.YYYY.MICRO",
			expectedFile: "testdata/release/rejects_duplicate_year_tokens/stderr.expected.txt",
		},
		{
			name:         "unknown token",
			format:       "YYYY.M.FOO",
			expectedFile: "testdata/release/rejects_unknown_token/stderr.expected.txt",
		},
		{
			name:         "removed month alias",
			format:       "YYYY.MM.MICRO",
			expectedFile: "testdata/release/rejects_removed_month_alias/stderr.expected.txt",
		},
		{
			name:         "removed week alias",
			format:       "YYYY.WW.MICRO",
			expectedFile: "testdata/release/rejects_removed_week_alias/stderr.expected.txt",
		},
		{
			name:         "removed day alias",
			format:       "YYYY.M.DD.MICRO",
			expectedFile: "testdata/release/rejects_removed_day_alias/stderr.expected.txt",
		},
		{
			name:         "optional micro after a year only",
			format:       "YYYY[.MICRO]",
			expectedFile: "testdata/release/rejects_optional_micro_after_a_year_only/stderr.expected.txt",
		},
		{
			name:         "brackets around a date token",
			format:       "YYYY.0M[.0D].MICRO",
			expectedFile: "testdata/release/rejects_brackets_around_a_date_token/stderr.expected.txt",
		},
	}

	for _, tc := range invalidFormats {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			t.Parallel()

			// given: a calver config with an invalid format
			configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
				Provider:     "github",
				Branch:       "main",
				Host:         "github.com",
				Owner:        "testorg",
				Repo:         "testrepo",
				Versioning:   "calver",
				CalVerFormat: tc.format,
			})

			// when: invoking `yeet release --dry-run`
			result := binary.RunWithOptions(t,
				[]string{"release", "--dry-run", "--config", configPath},
				testastic.WithRunEnv(
					"GITHUB_REF_NAME=main",
					"GITHUB_TOKEN=test-token",
					"GITHUB_URL=http://127.0.0.1:1/",
				),
			)

			// then: yeet exits 1 with a calver validation error
			testastic.Equal(t, 1, result.ExitCode)
			testastic.AssertFile(t, tc.expectedFile, result.Stderr)
		})
	}
}

func TestReleaseAsPrereleaseRejected(t *testing.T) {
	t.Parallel()

	t.Run("github rejects Release-As pinning a prerelease version", func(t *testing.T) {
		t.Parallel()

		// given: a feat commit pinning Release-As to a prerelease version
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v1.0.0", Tag: "v1.0.0"},
				{Message: "feat: ship\n\nRelease-As: 2.0.0-rc.1"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "testorg",
			Repo:          "testrepo",
			LatestTag:     "v1.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: invoking `yeet release --dry-run`
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet exits 1 saying the version must be stable
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/"+
				"github_rejects_release_as_pinning_a_prerelease_version/stderr.expected.txt",
			result.Stderr,
		)
	})

	t.Run("github rejects Release-As that doesn't advance the version", func(t *testing.T) {
		t.Parallel()

		// given: a feat commit pinning Release-As below the current version
		repoDir, shas := fixture.WriteRepoWithHistory(t, "https://github.com/testorg/testrepo.git", "main",
			[]fixture.RepoCommit{
				{Message: "chore: release v2.0.0", Tag: "v2.0.0"},
				{Message: "feat: ship\n\nRelease-As: 1.0.0"},
			})

		server := fakeprovider.NewGitHub(t, fakeprovider.GitHubOptions{
			Owner:         "testorg",
			Repo:          "testrepo",
			LatestTag:     "v2.0.0",
			BoundarySHA:   shas[0],
			BranchHeadSHA: shas[1],
		})

		configPath := fixture.WriteConfig(t, fixture.ConfigOptions{
			Provider: "github",
			Branch:   "main",
			Host:     "github.com",
			Owner:    "testorg",
			Repo:     "testrepo",
		})

		// when: invoking `yeet release --dry-run`
		result := binary.RunWithOptions(t,
			[]string{"release", "--dry-run", "--config", configPath},
			testastic.WithRunWorkDir(repoDir),
			testastic.WithRunEnv(fixture.GitHubEnv(server, "main")...),
		)

		// then: yeet exits 1 saying the version must be greater
		testastic.Equal(t, 1, result.ExitCode)
		testastic.AssertFile(
			t,
			"testdata/release/"+
				"github_rejects_release_as_that_doesn_t_advance_the_version/stderr.expected.txt",
			result.Stderr,
		)
	})
}
