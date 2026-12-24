//nolint:testpackage // This test validates unexported release behavior.
package release

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/changelog"
	"github.com/monkescience/yeet/internal/commit"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/history"
)

func (r *releaser) Release(ctx context.Context, dryRun bool) (*Result, error) {
	return releaseSelectedTargets(ctx, r, dryRun, nil)
}

func releaseSelectedTargets(
	ctx context.Context,
	r *releaser,
	dryRun bool,
	selectedTargetIDs []string,
) (*Result, error) {
	selection, err := selectTargets(r.core, selectedTargetIDs)
	if err != nil {
		return nil, err
	}

	return r.releaseTargets(ctx, dryRun, selection)
}

func TestReleaseSemVerPreMajorBumps(t *testing.T) {
	t.Parallel()

	t.Run("breaking changes do not jump to 1.0.0", func(t *testing.T) {
		t.Parallel()

		// given: a pre-1.0.0 semver release with one breaking commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat(api)!: remove deprecated endpoint",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: version bumps to next minor instead of 1.0.0
		testastic.NoError(t, err)
		testastic.NotEqual(t, (*RenderedRelease)(nil), result.Text)
		testastic.Equal(t, "chore: release 0.5.0", result.Text.PROptions.Title)
		testastic.Contains(t, result.Text.PROptions.Body, "v0.5.0")
		testastic.Equal(t, "0.4.2", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "0.5.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v0.5.0", result.Plans[0].NextTag)
	})

	t.Run("feature commits bump patch before 1.0.0", func(t *testing.T) {
		t.Parallel()

		// given: a pre-1.0.0 semver release with one feature commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: version bumps patch instead of minor
		testastic.NoError(t, err)
		testastic.Equal(t, "0.4.2", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "0.4.3", result.Plans[0].NextVersion)
		testastic.Equal(t, "v0.4.3", result.Plans[0].NextTag)
	})
}

func TestReleaseSemVerPreMajorOptionsDisabled(t *testing.T) {
	t.Parallel()

	t.Run("breaking changes jump to 1.0.0 when both options disabled", func(t *testing.T) {
		t.Parallel()

		// given: a pre-1.0.0 release with both pre-major options disabled
		cfg := config.Default()
		cfg.PreMajorBreakingBumpsMinor = false
		cfg.PreMajorFeaturesBumpPatch = false

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat(api)!: remove deprecated endpoint",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: breaking change bumps major normally
		testastic.NoError(t, err)
		testastic.Equal(t, "0.4.2", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "1.0.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.0.0", result.Plans[0].NextTag)
	})

	t.Run("features bump minor when both options disabled", func(t *testing.T) {
		t.Parallel()

		// given: a pre-1.0.0 release with both pre-major options disabled
		cfg := config.Default()
		cfg.PreMajorBreakingBumpsMinor = false
		cfg.PreMajorFeaturesBumpPatch = false

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: feature bumps minor normally
		testastic.NoError(t, err)
		testastic.Equal(t, "0.4.2", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "0.5.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v0.5.0", result.Plans[0].NextTag)
	})

	t.Run("breaking bumps major but features still bump patch when only breaking disabled", func(t *testing.T) {
		t.Parallel()

		// given: only pre_major_breaking_bumps_minor disabled
		cfg := config.Default()
		cfg.PreMajorBreakingBumpsMinor = false

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: features still bump patch
		testastic.NoError(t, err)
		testastic.Equal(t, "0.4.3", result.Plans[0].NextVersion)
	})
}

func TestReleaseUsesLatestTag(t *testing.T) {
	t.Parallel()

	// given: a repository with tags but no provider release objects
	cfg := config.Default()

	stub := newProviderStub()
	stub.tagList = []string{"v1.2.3"}
	stub.commitsByRef = map[string][]history.CommitEntry{
		"v1.2.3": {{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}},
	}

	r := newTestReleaser(t, cfg, stub)

	// when: calculating a release
	result, err := r.Release(context.Background(), true)

	// then: the latest version tag is used as the baseline and commit boundary
	testastic.NoError(t, err)
	testastic.Equal(t, "1.2.3", result.Plans[0].CurrentVersion)
	testastic.Equal(t, "1.2.4", result.Plans[0].NextVersion)
	testastic.Equal(t, 1, len(stub.singleRefProbes()))
	testastic.Equal(t, "v1.2.3", stub.singleRefProbes()[0])
}

func TestNewHistorySource(t *testing.T) {
	t.Parallel()

	t.Run("the injected history source serves every history call", func(t *testing.T) {
		t.Parallel()

		// given: provider deps and a separate history source with its own data
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"default": {Type: config.TargetTypePath, Path: ".", TagPrefix: "v"},
		}

		deps := newProviderStub()
		deps.tagList = []string{"v9.9.9"}

		historySource := newProviderStub()
		historySource.tagList = []string{"v2.0.0"}
		historySource.commitsByRef = map[string][]history.CommitEntry{
			"v2.0.0": {{Hash: "abcdef1234567890", Message: "feat: new feature"}},
		}

		r, err := newStubReleaserWithSource(context.Background(), cfg, deps, historySource)
		testastic.NoError(t, err)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: the history source answered every history call and deps none
		testastic.NoError(t, err)
		testastic.Equal(t, "2.0.0", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "2.1.0", result.Plans[0].NextVersion)
		testastic.Equal(t, 0, deps.getCommitsSinceRefsCalls)
		testastic.True(t, historySource.getCommitsSinceRefsCalls > 0)
	})

	t.Run("nil history source is rejected", func(t *testing.T) {
		t.Parallel()

		// given: provider deps without a history source
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"default": {Type: config.TargetTypePath, Path: ".", TagPrefix: "v"},
		}

		// when: constructing the releaser with a nil history source
		_, err := newStubReleaserWithSource(context.Background(), cfg, newProviderStub(), nil)

		// then: construction fails
		testastic.ErrorIs(t, err, errNilHistorySource)
	})
}

func TestReleaserInjectsPublisherIntoLifecycle(t *testing.T) {
	t.Parallel()

	// given: a provider used to construct one release run
	stub := newProviderStub()
	r := newTestReleaser(t, config.Default(), stub)

	// when: inspecting the lifecycle's publication collaborator
	publisher := r.lifecycle.publisher

	// then: it uses the same provider adapter injected into the run
	testastic.True(t, publisher.publisher == stub)
}

func TestPrereleaseChannels(t *testing.T) {
	t.Parallel()

	t.Run("calver target plans a release", func(t *testing.T) {
		t.Parallel()

		september := time.Date(2026, time.September, 10, 12, 0, 0, 0, time.UTC)
		november := time.Date(2026, time.November, 10, 12, 0, 0, 0, time.UTC)
		december := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)

		testCases := []struct {
			name     string
			channel  string
			now      time.Time
			tags     []string
			boundary string
			current  string
			next     string
		}{
			{name: "without tags", channel: "beta", now: november, next: "2026.11.1-beta.1"},
			{
				name: "stable run after a zero-padded tag in the period", now: september,
				tags: []string{"v2026.09.3"}, boundary: "v2026.09.3",
				current: "2026.9.3", next: "2026.9.4",
			},
			{
				name: "after the first beta tag of the period", channel: "beta", now: november,
				tags: []string{"v2026.10.3", "v2026.11.1-beta.1"}, boundary: "v2026.11.1-beta.1",
				current: "2026.11.1-beta.1", next: "2026.11.1-beta.2",
			},
			{
				name: "stable run after the first betas of the period", now: november,
				tags: []string{"v2026.10.3", "v2026.11.1-beta.2"}, boundary: "v2026.10.3",
				current: "2026.10.3", next: "2026.11.1",
			},
			{
				name: "after a stable tag in the period", channel: "beta", now: november,
				tags: []string{"v2026.11.1"}, boundary: "v2026.11.1",
				current: "2026.11.1", next: "2026.11.2-beta.1",
			},
			{
				name: "after a beta tag in the period", channel: "beta", now: november,
				tags: []string{"v2026.11.1", "v2026.11.2-beta.1"}, boundary: "v2026.11.2-beta.1",
				current: "2026.11.2-beta.1", next: "2026.11.2-beta.2",
			},
			{
				name: "after a beta tag in an earlier period", channel: "beta", now: december,
				tags: []string{"v2026.11.1", "v2026.11.2-beta.1"}, boundary: "v2026.11.2-beta.1",
				current: "2026.11.2-beta.1", next: "2026.12.1-beta.1",
			},
			{
				name: "stable run after betas takes their base", now: november,
				tags: []string{"v2026.11.1", "v2026.11.2-beta.3"}, boundary: "v2026.11.1",
				current: "2026.11.1", next: "2026.11.2",
			},
		}

		for _, testCase := range testCases {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()

				// given: a calver target with a beta channel, its tags and a fixed release time
				cfg := config.Default()
				cfg.Versioning = config.VersioningCalVer
				cfg.Targets = map[string]config.Target{
					"default": {Type: config.TargetTypePath, Path: ".", TagPrefix: "v"},
				}
				cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
					"beta": {Branch: "beta", Prerelease: "beta"},
				}

				stub := newProviderStub()
				stub.tagList = testCase.tags
				entries := []history.CommitEntry{{Hash: "abcdef1234567890", Message: "feat: add export command"}}
				stub.commits = entries

				if testCase.boundary != "" {
					stub.commitsByRef = map[string][]history.CommitEntry{testCase.boundary: entries}
				}

				branch := cfg.Branch
				options := Options{}

				if testCase.channel != "" {
					branch = cfg.Release.Channels[testCase.channel].Branch
					options.Channel = new(testCase.channel)
				}

				run, err := resolveRun(cfg, branch, options)
				testastic.NoError(t, err)

				core, err := newReleaseCoreAt(t.Context(), cfg, stub, run, testCase.now)
				testastic.NoError(t, err)

				r, err := newReleaser(core, sourceFromTestDeps(branch, stub), stub)
				testastic.NoError(t, err)

				// when: planning the release
				result, err := r.Release(t.Context(), true)

				// then: the plan uses the calver base of the period and the channel counter
				testastic.NoError(t, err)
				testastic.Len(t, result.Plans, 1)
				testastic.Equal(t, testCase.current, result.Plans[0].CurrentVersion)
				testastic.Equal(t, testCase.next, result.Plans[0].NextVersion)
				testastic.Equal(t, "v"+testCase.next, result.Plans[0].NextTag)
			})
		}
	})

	t.Run("stable release ignores prerelease refs", func(t *testing.T) {
		t.Parallel()

		// given: a stable release with a newer prerelease tag present
		cfg := config.Default()

		stub := newProviderStub()
		stub.tagList = []string{"v1.2.3", "v1.3.0-beta.1"}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v1.2.3": {{
				Hash:    "abcdef1234567890",
				Message: "fix: patch bug",
			}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating the stable release
		result, err := r.Release(context.Background(), true)

		// then: the prerelease tag is ignored as a stable baseline
		testastic.NoError(t, err)
		testastic.Equal(t, "1.2.3", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "1.2.4", result.Plans[0].NextVersion)
	})

	t.Run("first channel release appends prerelease identifier", func(t *testing.T) {
		t.Parallel()

		// given: a beta channel on the beta branch
		cfg := config.Default()
		cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
			"beta": {Branch: "beta", Prerelease: "beta"},
		}

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub, Options{Channel: new("beta")})

		// when: calculating a prerelease
		result, err := r.Release(context.Background(), true)

		// then: the next version is a beta prerelease
		testastic.NoError(t, err)
		testastic.Equal(t, "1.2.3", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "1.3.0-beta.1", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.3.0-beta.1", result.Plans[0].NextTag)
	})

	t.Run("channel release increments existing prerelease", func(t *testing.T) {
		t.Parallel()

		// given: a beta channel with an existing beta tag
		cfg := config.Default()
		cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
			"beta": {Branch: "beta", Prerelease: "beta"},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v1.2.3", "v1.3.0-beta.1"}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v1.3.0-beta.1": {{
				Hash:    "abcdef1234567890",
				Message: "fix: patch bug",
			}},
		}

		r := newTestReleaser(t, cfg, stub, Options{Channel: new("beta")})

		// when: calculating the next beta release
		result, err := r.Release(context.Background(), true)

		// then: the prerelease counter increments for the same base version
		testastic.NoError(t, err)
		testastic.Equal(t, "1.3.0-beta.1", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "1.3.0-beta.2", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.3.0-beta.2", result.Plans[0].NextTag)
	})

	t.Run("derived target keeps prerelease identifier from child bump", func(t *testing.T) {
		t.Parallel()

		// given: a beta channel with a derived target whose release comes from a child feature
		cfg := config.Default()
		cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
			"beta": {Branch: "beta", Prerelease: "beta"},
		}
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add token rotation",
			Paths:   []string{"services/api/main.go"},
		}}

		r := newTestReleaser(t, cfg, stub, Options{Channel: new("beta")})

		// when: calculating the beta release wave
		result, err := r.Release(context.Background(), true)

		// then: both child and derived versions stay in the beta channel
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api-v1.3.0-beta.1", result.Plans[0].NextTag)
		testastic.Equal(t, "v3.1.0-beta.1", result.Plans[1].NextTag)
	})

	t.Run("channel release writes channel changelog", func(t *testing.T) {
		// given: a beta channel release with a version file
		cfg := config.Default()
		cfg.VersionFiles = []config.VersionFile{{Path: "VERSION"}}
		cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
			"beta": {Branch: "beta", Prerelease: "beta"},
		}

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.files[providerFileKey("beta", "VERSION")] = "version = \"1.2.3\" # x-yeet-version\n"
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub, Options{Channel: new("beta")})

		// when: creating the prerelease PR
		_, err := r.Release(context.Background(), false)

		// then: only the beta changelog is updated
		testastic.NoError(t, err)

		updatedFiles := make(map[string]string, len(stub.updates))
		for _, update := range stub.updates {
			updatedFiles[update.path] = update.content
		}

		testastic.AssertFile(
			t,
			"testdata/prerelease_channels/channel_release_writes_channel_changelog/changelog_beta.expected.md",
			updatedFiles["CHANGELOG.beta.md"],
		)
		testastic.AssertFile(
			t,
			"testdata/prerelease_channels/channel_release_writes_channel_changelog/version.expected.txt",
			updatedFiles["VERSION"],
		)
	})

	t.Run("auto-merged channel release creates provider prerelease", func(t *testing.T) {
		t.Parallel()

		// given: auto-merge enabled for a beta channel
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect
		cfg.Release.Channels = map[string]config.ReleaseChannelConfig{
			"beta": {Branch: "beta", Prerelease: "beta"},
		}

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add export command",
		}}

		r := newTestReleaser(t, cfg, stub, Options{Channel: new("beta")})

		// when: running the prerelease flow end-to-end
		result, err := r.Release(context.Background(), false)

		// then: provider release creation is marked as a prerelease
		testastic.NoError(t, err)
		testastic.Equal(t, "v1.3.0-beta.1", result.Releases[0].Release.TagName)
		testastic.Equal(t, 1, len(stub.createReleaseOpts))
		testastic.True(t, stub.createReleaseOpts[0].Prerelease)
	})
}

func TestReleaseFallsBackToReachableTagWhenPreferredRefIsOffBranch(t *testing.T) {
	t.Parallel()

	// given: a preferred release ref that is not reachable from the configured branch
	cfg := config.Default()

	stub := newProviderStub()
	stub.tagList = []string{"v1.2.3", "v2.0.0"}
	stub.commitsErrByRef["v2.0.0"] = &forge.CommitBoundaryNotFoundError{Ref: "v2.0.0", Branch: cfg.Branch}
	stub.commitsByRef = map[string][]history.CommitEntry{
		"v1.2.3": {{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}},
	}

	r := newTestReleaser(t, cfg, stub)

	// when: calculating a release
	result, err := r.Release(context.Background(), true)

	// then: the latest reachable stable tag on the branch is used instead
	testastic.NoError(t, err)
	testastic.Equal(t, "1.2.3", result.Plans[0].CurrentVersion)
	testastic.Equal(t, "1.2.4", result.Plans[0].NextVersion)
	testastic.Equal(t, 2, len(stub.singleRefProbes()))
	testastic.Equal(t, "v2.0.0", stub.singleRefProbes()[0])
	testastic.Equal(t, "v1.2.3", stub.singleRefProbes()[1])
}

func TestReleasePrefersNewerReachableTagOverOlderPublishedRelease(t *testing.T) {
	t.Parallel()

	// given: the latest published release is older than a newer stable tag on the release branch
	cfg := config.Default()

	stub := newProviderStub()
	stub.tagList = []string{"v1.2.4", "v1.2.3"}
	stub.commitsByRef = map[string][]history.CommitEntry{
		"v1.2.4": {{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}},
	}

	r := newTestReleaser(t, cfg, stub)

	// when: calculating a release
	result, err := r.Release(context.Background(), true)

	// then: the newer reachable tag becomes the baseline even without a matching release object
	testastic.NoError(t, err)
	testastic.Equal(t, "1.2.4", result.Plans[0].CurrentVersion)
	testastic.Equal(t, "1.2.5", result.Plans[0].NextVersion)
	testastic.Equal(t, 1, len(stub.singleRefProbes()))
	testastic.Equal(t, "v1.2.4", stub.singleRefProbes()[0])
}

func TestReleaseChoosesHighestStableTagFromFallbackList(t *testing.T) {
	t.Parallel()

	// given: no published release and an unsorted provider tag list
	cfg := config.Default()

	stub := newProviderStub()
	stub.tagList = []string{"v1.2.3", "v1.10.0", "preview-build", "v1.9.9"}
	stub.commitsByRef = map[string][]history.CommitEntry{
		"v1.10.0": {{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}},
	}

	r := newTestReleaser(t, cfg, stub)

	// when: calculating a release
	result, err := r.Release(context.Background(), true)

	// then: the highest stable semver tag is used instead of trusting provider order
	testastic.NoError(t, err)
	testastic.Equal(t, "1.10.0", result.Plans[0].CurrentVersion)
	testastic.Equal(t, "1.10.1", result.Plans[0].NextVersion)
	testastic.Equal(t, 1, len(stub.singleRefProbes()))
	testastic.Equal(t, "v1.10.0", stub.singleRefProbes()[0])
}

func TestReleaseAsFooter(t *testing.T) {
	t.Parallel()

	t.Run("forces explicit version without releasable commit", func(t *testing.T) {
		t.Parallel()

		// given: a semver release with only a chore commit and Release-As footer
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: trigger stable release\n\nRelease-As: 1.0.0",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: explicit version override is used
		testastic.NoError(t, err)
		testastic.Equal(t, "0.4.2", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "1.0.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.0.0", result.Plans[0].NextTag)
		testastic.Equal(t, commit.BumpMajor, result.Plans[0].BumpType)
	})

	t.Run("supports arbitrary semver override", func(t *testing.T) {
		t.Parallel()

		// given: a semver release with Release-As footer for minor update
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch issue\n\nRelease-As: 1.4.0",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: exact semver override is used
		testastic.NoError(t, err)
		testastic.Equal(t, "1.4.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.4.0", result.Plans[0].NextTag)
		testastic.Equal(t, commit.BumpMinor, result.Plans[0].BumpType)
	})

	t.Run("footer key matching is case-insensitive", func(t *testing.T) {
		t.Parallel()

		// given: a semver release with lowercase release-as footer key
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nrelease-as: 1.3.0",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: footer key is recognized regardless of casing
		testastic.NoError(t, err)
		testastic.Equal(t, "1.3.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "v1.3.0", result.Plans[0].NextTag)
	})

	t.Run("rejects non-strict override value", func(t *testing.T) {
		t.Parallel()

		// given: a commit with semver missing patch segment
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nRelease-As: 1.3",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		_, err := r.Release(context.Background(), true)

		// then: non-strict semver values are rejected
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errInvalidReleaseAs)
	})

	t.Run("rejects v-prefixed override value", func(t *testing.T) {
		t.Parallel()

		// given: a commit with v-prefixed release-as value
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nRelease-As: v1.3.0",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		_, err := r.Release(context.Background(), true)

		// then: values must be strict semver without v-prefix
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errInvalidReleaseAs)
	})

	t.Run("fails on conflicting override values", func(t *testing.T) {
		t.Parallel()

		// given: two commits with different Release-As values
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{
			{
				Hash:    "abcdef1234567890",
				Message: "chore: request release\n\nRelease-As: 1.0.0",
			},
			{
				Hash:    "1234567890abcdef",
				Message: "chore: request different release\n\nRelease-As: 1.1.0",
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		_, err := r.Release(context.Background(), true)

		// then: conflict is rejected
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errConflictingReleaseAs)
	})

	t.Run("fails on invalid override value", func(t *testing.T) {
		t.Parallel()

		// given: a commit with malformed Release-As value
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.4.2"}
		stub.tagList = []string{"v0.4.2"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nRelease-As: not-a-version",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		_, err := r.Release(context.Background(), true)

		// then: invalid value is rejected
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errInvalidReleaseAs)
	})

	t.Run("fails when override is not greater than current version", func(t *testing.T) {
		t.Parallel()

		// given: a commit requesting the same version as current release
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nRelease-As: 1.2.3",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		_, err := r.Release(context.Background(), true)

		// then: non-incrementing override is rejected
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errInvalidReleaseAs)
	})

	t.Run("honours semver override on a derived target when a child bumps higher", func(t *testing.T) {
		t.Parallel()

		// given: a semver derived target with a patch Release-As chore commit and a child with a feature
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "services/api/CHANGELOG.md"},
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		entries := []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			{
				Hash:    "1234567890abcdef",
				Message: "chore: request release\n\nRelease-As: 1.0.1",
				Paths:   []string{"README.md"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v1.0.0", "api-v1.0.0"}
		stub.commitsByRef = map[string][]history.CommitEntry{"v1.0.0": entries, "api-v1.0.0": entries}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(t.Context(), true)

		// then: the derived target takes the requested version, not the child bump
		testastic.NoError(t, err)
		testastic.Len(t, result.Plans, 2)
		testastic.Equal(t, "api", result.Plans[0].ID)
		testastic.Equal(t, "1.1.0", result.Plans[0].NextVersion)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.Equal(t, "1.0.1", result.Plans[1].NextVersion)
		testastic.Equal(t, commit.BumpPatch, result.Plans[1].BumpType)
	})

	t.Run("ignores override for calver", func(t *testing.T) {
		t.Parallel()

		// given: a calver repo with only a Release-As chore commit
		cfg := config.Default()
		cfg.Versioning = config.VersioningCalVer

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "chore: request release\n\nRelease-As: 1.0.0",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: calculating a release
		result, err := r.Release(context.Background(), true)

		// then: release-as footer is ignored for calver
		testastic.NoError(t, err)
		testastic.Equal(t, 0, len(result.Plans))
	})
}

func TestDerivedCalVerReleaseAsWarning(t *testing.T) {
	// given: a calver derived target with a Release-As chore commit and a child with a feature
	logs := captureWarnings(t)

	cfg := config.Default()
	cfg.Versioning = config.VersioningCalVer
	cfg.Targets = map[string]config.Target{
		"api": {
			Type:      config.TargetTypePath,
			Path:      "services/api",
			TagPrefix: "api-v",
			Changelog: config.ChangelogConfig{File: "services/api/CHANGELOG.md"},
		},
		"root": {
			Type:         config.TargetTypeDerived,
			Path:         ".",
			TagPrefix:    "v",
			ExcludePaths: []string{"services/api"},
			Includes:     []string{"api"},
		},
	}

	stub := newProviderStub()
	stub.commits = []history.CommitEntry{
		{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
		{
			Hash:    "1234567890abcdef",
			Message: "chore: request release\n\nRelease-As: 1.0.1",
			Paths:   []string{"README.md"},
		},
	}

	r := newTestReleaser(t, cfg, stub)

	// when: calculating a release
	result, err := r.Release(t.Context(), true)

	// then: both targets release and the ignored footer is reported once
	testastic.NoError(t, err)
	testastic.Len(t, result.Plans, 2)
	testastic.Equal(t, 1, strings.Count(logs.String(), "ignoring unsupported release override"))
}

func TestReleaseAfterFinalizeMergedRelease(t *testing.T) {
	t.Parallel()

	changelogBody := readTestFile(t, "testdata/release_after_finalize_merged_release/changelog.input.md")

	t.Run("invalid target does not finalize a merged release", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR and an unknown selected target
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         2,
			URL:            "https://example.com/pr/2",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)

		r := newTestReleaser(t, cfg, stub)

		// when: running a non-dry release for the unknown target
		result, err := releaseSelectedTargets(context.Background(), r, false, []string{"missing"})

		// then: target validation fails before provider reads or mutations
		testastic.ErrorIs(t, err, errUnknownTarget)

		var selection *SelectionError

		testastic.True(t, errors.As(err, &selection))
		testastic.Equal(t, "missing", selection.Target)
		testastic.Equal(t, "", selection.IncludedBy)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 0, stub.findMergedPRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("does not create PR when no commits exist after finalized tag", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR with no commits after its tag
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         3,
			URL:            "https://example.com/pr/3",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.1.0": {},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: merged release is finalized and no new release PR is created
		testastic.NoError(t, err)
		testastic.True(t, len(result.Releases) > 0)
		testastic.Equal(t, "v0.1.0", result.Releases[0].Release.TagName)
		testastic.Equal(t, 0, len(result.Plans))
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.SliceEqual(t, []string{"v0.1.0"}, stub.singleRefProbes())
	})

	t.Run("creates PR when commits exist after finalized tag", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR and new commits after its tag
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         4,
			URL:            "https://example.com/pr/4",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.1.0": {{Hash: "abcdef1234567890", Message: "fix: patch after release"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: merged release is finalized and a new release PR is created for fresh commits
		testastic.NoError(t, err)
		testastic.True(t, len(result.Releases) > 0)
		testastic.Equal(t, "v0.1.0", result.Releases[0].Release.TagName)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 1, stub.createPRCalls)
		testastic.NotEqual(t, (*forge.PullRequest)(nil), result.PullRequest)
		testastic.SliceEqual(t, []string{"v0.1.0"}, stub.singleRefProbes())
	})

	t.Run("plans past a published tag the forge tag list has not caught up to", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR for v0.1.0 and a forge whose tag list still
		//        predates that publish when the run reads it again
		cfg := config.Default()

		stub := newProviderStub()
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         7,
			URL:            "https://example.com/pr/7",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.0.9": {
				{Hash: "abcdef1234567890", Message: "feat: released change\n\nRelease-As: 0.1.0"},
				{Hash: "fedcba0987654321", Message: "fix: patch after release"},
			},
			"v0.1.0": {{Hash: "fedcba0987654321", Message: "fix: patch after release"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: the next wave starts from the tag this run published, not the one before it
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Releases))
		testastic.Equal(t, "v0.1.0", result.Releases[0].Release.TagName)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "0.1.0", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "v0.1.1", result.Plans[0].NextTag)
	})

	t.Run("reports the finalized release and the auto-merged wave from one run", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR, fresh commits after its tag, and auto-merge enabled
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect

		stub := newProviderStub()
		stub.mergePRSHA = "second-merged-sha"
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         4,
			URL:            "https://example.com/pr/4",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.1.0": {{Hash: "abcdef1234567890", Message: "fix: patch after release"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: neither release is dropped from the result
		testastic.NoError(t, err)

		tags := make([]string, 0, len(result.Releases))
		for _, release := range result.Releases {
			tags = append(tags, release.Release.TagName)
		}

		testastic.SliceEqual(t, []string{"v0.1.0", "v0.1.1"}, tags)
	})

	t.Run("finalizes a merged release the unfinalized window cannot analyze", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR whose own override conflicts with a newer one after its tag
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         6,
			URL:            "https://example.com/pr/6",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.0.9": {
				{Hash: "abcdef1234567890", Message: "feat: released change\n\nRelease-As: 0.1.0"},
				{Hash: "fedcba0987654321", Message: "fix: later patch\n\nRelease-As: 0.2.0"},
			},
			"v0.1.0": {
				{Hash: "fedcba0987654321", Message: "fix: later patch\n\nRelease-As: 0.2.0"},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: finalization clears the conflict instead of wedging every rerun
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Releases))
		testastic.Equal(t, "v0.1.0", result.Releases[0].Release.TagName)
		testastic.Equal(t, "0.2.0", result.Plans[0].NextVersion)
		testastic.Equal(t, 1, stub.createPRCalls)
	})

	t.Run("reports the analysis failure when no merged release can clear it", func(t *testing.T) {
		t.Parallel()

		// given: conflicting overrides after the latest tag and no merged release PR
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.commits = []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: change\n\nRelease-As: 0.1.0"},
			{Hash: "fedcba0987654321", Message: "fix: patch\n\nRelease-As: 0.2.0"},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: the conflict surfaces instead of being swallowed by the finalization probe
		testastic.ErrorIs(t, err, errConflictingReleaseAs)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
	})
}

func TestReleaseValidatesRenderedTextBeforeMutation(t *testing.T) {
	t.Parallel()

	t.Run("dry run enforces the provider body limit", func(t *testing.T) {
		t.Parallel()

		// given: provider limits that the configured header cannot satisfy
		cfg := config.Default()
		cfg.Release.PRBodyHeader = strings.Repeat("h", 4001)
		cfg.Release.PRBodyFooter = ""

		stub := newProviderStub()
		stub.maxPRBodyLength = 4000
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: rendering the dry-run result
		result, err := r.Release(t.Context(), true)

		// then: the dry run fails before any provider mutation just like a real run
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 0, stub.updateFilesCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
	})

	t.Run("dry run rejects an empty title for actual release data", func(t *testing.T) {
		t.Parallel()

		// given: a stable release whose title template only renders for a channel
		cfg := config.Default()
		cfg.Release.PRTitle = "{{ if .Channel }}release {{ .Channel }}{{ end }}"

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: analyzing the release without mutations
		result, err := r.Release(context.Background(), true)

		// then: actual template output is validated during the dry run without mutations
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("rejects an empty provider release name before creating a PR", func(t *testing.T) {
		t.Parallel()

		// given: a stable release whose provider name template renders empty
		cfg := config.Default()
		cfg.Release.NameTemplate = "{{ if .Channel }}release {{ .Tag }}{{ end }}"

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: running the release with mutations enabled
		result, err := r.Release(context.Background(), false)

		// then: prerequisite finalization discovery runs before planning validation, without mutations
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
	})

	t.Run("merged release finalizes before a later planning validation fails", func(t *testing.T) {
		t.Parallel()

		// given: an unfinalized merged release and a template that is empty for the stable channel
		cfg := config.Default()
		cfg.Release.PRTitle = "{{ if .Channel }}release {{ .Channel }}{{ end }}"
		changelogBody := readTestFile(t, "testdata/release_after_finalize_merged_release/changelog.input.md")

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v0.0.9"}
		stub.tagList = []string{"v0.0.9"}
		stub.mergedPR = &forge.PullRequest{
			Number:         5,
			URL:            "https://example.com/pr/5",
			Body:           testManifestBody(t, "v0.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(changelogBody)
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v0.0.9": {{Hash: "abcdef1234567890", Message: "fix: release patch"}},
			"v0.1.0": {{Hash: "fedcba0987654321", Message: "fix: later patch"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running the release with invalid actual template output
		result, err := r.Release(context.Background(), false)

		// then: prerequisite finalization completes before the invalid new plan is rejected
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.Equal(t, 0, stub.createPRCalls)
	})
}

func TestReleaseFailsWhenPreviousReleaseIsNotReachableFromBranch(t *testing.T) {
	t.Parallel()

	// given: the latest release ref exists but is not on the configured release branch
	cfg := config.Default()

	stub := newProviderStub()
	stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
	stub.tagList = []string{"v1.2.3"}
	stub.commitsErr = &forge.CommitBoundaryNotFoundError{Ref: "v1.2.3", Branch: cfg.Branch}

	r := newTestReleaser(t, cfg, stub)

	// when: running release end-to-end
	result, err := r.Release(context.Background(), false)

	// then: release stops before creating a PR, tag, or release
	testastic.Error(t, err)
	testastic.Equal(t, (*Result)(nil), result)
	testastic.ErrorIs(t, err, forge.ErrCommitBoundaryNotFound)
	testastic.Equal(
		t,
		"previous release ref \"v1.2.3\" is not reachable from release branch \"main\" for target "+
			"\"default\". Verify the latest tag or release and branch ancestry: commit boundary not found: "+
			"ref \"v1.2.3\" is not reachable from branch \"main\"",
		err.Error(),
	)
	testastic.Equal(t, 0, stub.createPRCalls)
	testastic.Equal(t, 0, stub.createReleaseCalls)
	testastic.Equal(t, 0, len(stub.markPendingCalls))
	testastic.Equal(t, 1, len(stub.singleRefProbes()))
	testastic.Equal(t, "v1.2.3", stub.singleRefProbes()[0])
}

func TestReleaseAutoMerge(t *testing.T) {
	t.Parallel()

	t.Run("merges release PR and finalizes release in same run", func(t *testing.T) {
		t.Parallel()

		// given: auto-merge enabled with one releasable commit
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect
		cfg.Release.NameTemplate = "{{ .Target }} {{ .Version }}"

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: release PR is merged, tagged, and release is created immediately
		testastic.NoError(t, err)
		testastic.NotEqual(t, (*forge.PullRequest)(nil), result.PullRequest)
		testastic.True(t, len(result.Releases) > 0)
		testastic.Equal(t, result.Plans[0].NextTag, result.Releases[0].Release.TagName)
		testastic.Equal(t, 1, stub.createPRCalls)
		testastic.Equal(t, 1, stub.mergePRCalls)
		testastic.Equal(t, 1, len(stub.mergePRNumbers))
		testastic.Equal(t, result.PullRequest.Number, stub.mergePRNumbers[0])
		testastic.Equal(t, 1, len(stub.mergePROptions))
		testastic.Equal(t, cfg.Branch, stub.mergePROptions[0].BaseBranch)
		testastic.Equal(t, forge.MergeMethodAuto, stub.mergePROptions[0].Method)
		testastic.Equal(t, result.PullRequest.Branch, stub.mergePROptions[0].ReleaseBranch)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, "default 1.2.4", stub.createReleaseOpts[0].Name)
		testastic.Equal(t, 1, len(stub.markPendingCalls))
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.Equal(t, result.PullRequest.Number, stub.markTaggedCalls[0])
		testastic.Equal(t, 1, stub.findMergedPRCalls)
	})

	t.Run("creates release at merged commit", func(t *testing.T) {
		t.Parallel()

		// given: auto-merge enabled and the base branch may advance after the merge
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		stub.mergePRSHA = "merged-sha"

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		_, err := r.Release(context.Background(), false)

		// then: tag creation uses the merged commit instead of the moving base branch
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(stub.createReleaseOpts))
		testastic.Equal(t, "merged-sha", stub.createReleaseOpts[0].Ref)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
	})

	t.Run("passes configured merge method to provider", func(t *testing.T) {
		t.Parallel()

		// given: auto-merge enabled with explicit merge method
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect
		cfg.Release.AutoMergeMethod = config.AutoMergeMethodSquash

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		_, err := r.Release(context.Background(), false)

		// then: configured merge method is forwarded to provider
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.mergePRCalls)
		testastic.Equal(t, 1, len(stub.mergePROptions))
		testastic.Equal(t, forge.MergeMethodSquash, stub.mergePROptions[0].Method)
	})

	t.Run("returns error when auto-merge is blocked", func(t *testing.T) {
		t.Parallel()

		// given: auto-merge enabled but provider refuses merge
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		stub.mergePRErr = fmt.Errorf("%w: required checks pending", forge.ErrMergeBlocked)

		r := newTestReleaser(t, cfg, stub)

		// when: running release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: release fails after PR creation and no tag/release is created
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrMergeBlocked)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.Equal(t, 1, stub.createPRCalls)
		testastic.Equal(t, 1, stub.mergePRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.markPendingCalls))
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("preflights tagging before merge and publication", func(t *testing.T) {
		t.Parallel()

		// given: an auto-merged release whose tagged-label preflight fails
		cfg := config.Default()
		cfg.Release.AutoMerge = true
		cfg.Release.AutoMergeMode = config.AutoMergeModeDirect

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		stub.preflightErr = fmt.Errorf("%w: tagged label missing", forge.ErrReleasePRLabelMissing)

		r := newTestReleaser(t, cfg, stub)

		// when: running the release end-to-end
		result, err := r.Release(context.Background(), false)

		// then: the tagged label is preflighted before merge, release lookup, or publication
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrReleasePRLabelMissing)
		testastic.Equal(t, (*Result)(nil), result)
		testastic.SliceEqual(t, []string{cfg.Release.Labels.Tagged}, stub.preflightCalls)
		testastic.Equal(t, 0, stub.mergePRCalls)
		testastic.Equal(t, 0, stub.getReleaseByTagCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})
}

func TestReleaseReusesSinglePendingPR(t *testing.T) {
	t.Parallel()

	// given: one open pending PR on the release branch
	cfg := config.Default()
	cfg.Release.PRTitle = "release {{ .Tag }}"

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number: 7,
		URL:    "https://example.com/pr/7",
		Branch: "yeet/release-main",
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat!: introduce breaking release flow",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: computing a new version while a pending PR already exists
	result, err := r.Release(context.Background(), false)

	// then: pending PR is updated instead of creating a second release PR
	testastic.NoError(t, err)
	testastic.Equal(t, "0.1.0", result.Plans[0].NextVersion)
	testastic.Equal(t, 0, stub.createPRCalls)
	testastic.Equal(t, 1, stub.updatePRCalls)
	testastic.Equal(t, 0, len(stub.markPendingCalls))
	testastic.Equal(t, "release v0.1.0", stub.updatePROptions[0].Title)
	testastic.Equal(t, "yeet/release-main", result.PullRequest.Branch)
	testastic.AssertFile(
		t,
		"testdata/release_reuses_single_pending_p_r/pull_request_body.expected.md",
		result.PullRequest.Body,
	)
}

func TestReleaseAdoptsUnlabelledPendingPR(t *testing.T) {
	t.Parallel()

	// given: an open release PR that a previous run created but never labelled
	cfg := config.Default()

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number:            7,
		URL:               "https://example.com/pr/7",
		Branch:            "yeet/release-main",
		NeedsPendingLabel: true,
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add feature",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: releasing while that unlabelled PR is open
	result, err := r.Release(context.Background(), false)

	// then: the PR is relabelled and reused instead of wedging or creating a second one
	testastic.NoError(t, err)
	testastic.Equal(t, 0, stub.createPRCalls)
	testastic.Equal(t, 1, stub.updatePRCalls)
	testastic.SliceEqual(t, []int{7}, stub.markPendingCalls)
	testastic.SliceEqual(t, pendingPhaseOnly(), stub.releasePRStub.setLabelPhases)
	testastic.Equal(t, "yeet/release-main", result.PullRequest.Branch)
	testastic.False(t, result.PullRequest.NeedsPendingLabel)
}

func TestReleaseAdoptsUnlabelledPendingPRRequestsReviewers(t *testing.T) {
	t.Parallel()

	t.Run("requests reviewers before labelling when adopting an unlabelled PR", func(t *testing.T) {
		t.Parallel()

		// given: an unlabelled open PR left behind when CreateReleasePR failed to request reviewers
		cfg := config.Default()
		cfg.Release.Reviewers = []string{"alice", "bob"}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{{
			Number:            7,
			URL:               "https://example.com/pr/7",
			Branch:            "yeet/release-main",
			NeedsPendingLabel: true,
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add feature",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: releasing while that unlabelled PR is open
		result, err := r.Release(t.Context(), false)

		// then: reviewers are requested before the PR is marked pending and refreshed
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.requestReviewersCalls)
		testastic.SliceEqual(t, []int{7}, stub.requestReviewersNumber)
		testastic.SliceEqual(t, []string{"alice", "bob"}, stub.requestReviewersLists[0])
		testastic.SliceEqual(t, []int{7}, stub.markPendingCalls)
		testastic.SliceEqual(t, pendingPhaseOnly(), stub.releasePRStub.setLabelPhases)
		testastic.False(t, result.PullRequest.NeedsPendingLabel)
		testastic.SliceEqual(t, []string{
			"EnsureReleasePROpen",
			"RequestReleasePRReviewers",
			"EnsureReleasePROpen",
			"UpdateFiles",
			"UpdateReleasePR",
		}, stub.sequence.calls)
	})

	t.Run("does not label the PR when requesting reviewers fails during adoption", func(t *testing.T) {
		t.Parallel()

		// given: an unlabelled open PR where requesting reviewers still fails
		cfg := config.Default()
		cfg.Release.Reviewers = []string{"token-owner"}

		reviewerErr := errors.New("review cannot be requested from pull request author")
		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{{
			Number:            7,
			URL:               "https://example.com/pr/7",
			Branch:            "yeet/release-main",
			NeedsPendingLabel: true,
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add feature",
		}}
		stub.requestReviewersErr = reviewerErr

		r := newTestReleaser(t, cfg, stub)

		// when: attempting to adopt and refresh the unlabelled PR
		_, err := r.Release(t.Context(), false)

		// then: the run fails and leaves the PR unlabelled so the failure is never masked
		testastic.ErrorIs(t, err, reviewerErr)
		testastic.Equal(t, 1, stub.requestReviewersCalls)
		testastic.Equal(t, 0, len(stub.markPendingCalls))
		testastic.Equal(t, 0, stub.updatePRCalls)
	})

	t.Run("labels the PR when the provider drops a requested reviewer during adoption", func(t *testing.T) {
		t.Parallel()

		// given: an unlabelled open PR where the provider keeps only some of the requested reviewers
		cfg := config.Default()
		cfg.Release.Reviewers = []string{"alice", "bob"}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{{
			Number:            7,
			URL:               "https://example.com/pr/7",
			Branch:            "yeet/release-main",
			NeedsPendingLabel: true,
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add feature",
		}}
		stub.requestReviewersErr = fmt.Errorf("%w: [bob]", forge.ErrReviewerNotApplied)

		r := newTestReleaser(t, cfg, stub)

		// when: adopting and refreshing the unlabelled PR
		result, err := r.Release(t.Context(), false)

		// then: the PR is still labelled pending and refreshed so later runs do not fail forever
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.requestReviewersCalls)
		testastic.SliceEqual(t, []int{7}, stub.markPendingCalls)
		testastic.Equal(t, 1, stub.updatePRCalls)
		testastic.False(t, result.PullRequest.NeedsPendingLabel)
	})

	t.Run("does not re-request reviewers on an already labelled PR", func(t *testing.T) {
		t.Parallel()

		// given: a pending PR that already carries the pending label
		cfg := config.Default()
		cfg.Release.Reviewers = []string{"alice"}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{{
			Number: 7,
			URL:    "https://example.com/pr/7",
			Branch: "yeet/release-main",
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add feature",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the already labelled PR
		_, err := r.Release(t.Context(), false)

		// then: reviewers are not requested again
		testastic.NoError(t, err)
		testastic.Equal(t, 0, stub.requestReviewersCalls)
		testastic.Equal(t, 1, stub.updatePRCalls)
	})
}

func TestReleasePRCarriesReviewers(t *testing.T) {
	t.Parallel()

	// given: a config with release reviewers and a releasable commit
	cfg := config.Default()
	cfg.Release.Reviewers = []string{"alice", "bob"}

	stub := newProviderStub()
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add feature",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: creating a release PR
	_, err := r.Release(context.Background(), false)

	// then: the create options carry the configured reviewers
	testastic.NoError(t, err)
	testastic.Equal(t, 1, stub.createPRCalls)
	testastic.SliceEqual(t, []string{"alice", "bob"}, stub.createPROptions[0].Reviewers)
}

func TestReleasePRCarriesConfiguredLabels(t *testing.T) {
	t.Parallel()

	// given: custom lifecycle and create-only labels
	cfg := config.Default()
	cfg.Release.Labels = config.ReleaseLabelsConfig{
		Pending: "release: waiting",
		Tagged:  "release: complete",
		Yeet:    true,
		Extra:   []string{"release", "automated"},
	}

	stub := newProviderStub()
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "fix: add labels",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: creating a release PR
	_, err := r.Release(context.Background(), false)

	// then: the configured labels reach creation and the pending phase
	testastic.NoError(t, err)
	testastic.SliceEqual(t, pendingPhaseOnly(), stub.releasePRStub.setLabelPhases)
	testastic.Equal(t, cfg.Release.Labels.Pending, stub.createPROptions[0].Labels.Pending)
	testastic.Equal(t, cfg.Release.Labels.Tagged, stub.createPROptions[0].Labels.Tagged)
	testastic.True(t, stub.createPROptions[0].Labels.Yeet)
	testastic.SliceEqual(t, cfg.Release.Labels.Extra, stub.createPROptions[0].Labels.Extra)
	testastic.Equal(t, 1, len(stub.markPendingLabels))
	testastic.Equal(t, cfg.Release.Labels.Pending, stub.markPendingLabels[0].Pending)
	testastic.Equal(t, cfg.Release.Labels.Tagged, stub.markPendingLabels[0].Tagged)
	testastic.True(t, stub.markPendingLabels[0].Yeet)
	testastic.SliceEqual(t, cfg.Release.Labels.Extra, stub.markPendingLabels[0].Extra)
}

func TestReleaseFailsOnMultiplePendingPRs(t *testing.T) {
	t.Parallel()

	// given: more than one open pending release PR
	cfg := config.Default()

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{
		{Number: 1, URL: "https://example.com/pr/1", Branch: "yeet/release-main"},
		{Number: 2, URL: "https://example.com/pr/2", Branch: "yeet/release-main"},
	}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "fix: patch bug",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: attempting to create or update release PRs
	_, err := r.Release(context.Background(), false)

	// then: release fails fast with actionable pending PR details
	testastic.Error(t, err)
	testastic.ErrorIs(t, err, ErrMultiplePendingReleasePRs)
	testastic.Equal(
		t,
		"multiple pending release PRs found: pull request #1 https://example.com/pr/1, "+
			"pull request #2 https://example.com/pr/2",
		err.Error(),
	)

	var pending *PendingReleaseError

	testastic.True(t, errors.As(err, &pending))
	testastic.SliceEqual(t, []string{"pull request #1", "pull request #2"}, pending.References)
	testastic.SliceEqual(t, []string{"https://example.com/pr/1", "https://example.com/pr/2"}, pending.URLs)
	testastic.Equal(t, 0, stub.createPRCalls)
	testastic.Equal(t, 0, stub.updatePRCalls)
}

func TestReleaseSubjectFormatting(t *testing.T) {
	t.Parallel()

	t.Run("default subject omits branch and tag prefix", func(t *testing.T) {
		t.Parallel()

		// given: default config and one releasable commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: PR title and commit subject use unscoped release subject
		testastic.NoError(t, err)
		testastic.Equal(t, "chore: release "+result.Plans[0].NextVersion, result.PullRequest.Title)
		testastic.Equal(t, 1, stub.updateFilesCalls)
		testastic.Equal(t, "chore: release "+result.Plans[0].NextVersion, stub.updateFilesMessages[0])
		testastic.Equal(t, 1, len(stub.markPendingCalls))
		testastic.AssertFile(
			t,
			"testdata/release_subject_formatting/default_subject_omits_branch_and_tag_prefix/pull_request_body.expected.md",
			result.PullRequest.Body,
		)
		testastic.AssertFile(
			t,
			"testdata/release_subject_formatting/default_subject_omits_branch_and_tag_prefix/plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)

		releaseBranch := "yeet/release-main"
		updatedChangelog := stub.files[providerFileKey(releaseBranch, cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_subject_formatting/default_subject_omits_branch_and_tag_prefix/"+
				"release_branch_changelog.expected.md",
			updatedChangelog,
		)
	})

	t.Run("custom PR and commit subjects are independent", func(t *testing.T) {
		t.Parallel()

		// given: distinct templates and one releasable commit
		cfg := config.Default()
		cfg.Release.PRTitle = "PR {{ .Tag }}"
		cfg.Release.CommitSubject = "commit {{ .Branch }} {{ .Version }}"

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: provider title and branch commit use their respective templates
		testastic.NoError(t, err)
		testastic.NotEqual(t, (*RenderedRelease)(nil), result.Text)
		testastic.Equal(t, result.PullRequest.Title, result.Text.PROptions.Title)
		testastic.Equal(t, result.PullRequest.Body, result.Text.PROptions.Body)
		testastic.Equal(t, "commit main "+result.Plans[0].NextVersion, result.Text.CommitSubject)
		testastic.Equal(t, "PR "+result.Plans[0].NextTag, result.PullRequest.Title)
		testastic.Equal(t, "commit main "+result.Plans[0].NextVersion, stub.updateFilesMessages[0])
	})

	t.Run("rejects an empty commit subject before creating a pull request", func(t *testing.T) {
		t.Parallel()

		// given: a commit subject template that is empty for the stable channel
		cfg := config.Default()
		cfg.Release.CommitSubject = "{{ if .Channel }}release {{ .Channel }}{{ end }}"

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release pull request
		_, err := r.Release(context.Background(), false)

		// then: rendered subject validation fails before any provider mutation
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, 0, stub.updateFilesCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
		testastic.Equal(t, 0, len(stub.markPendingCalls))
	})

	t.Run("rejects an empty commit subject before updating a pull request", func(t *testing.T) {
		t.Parallel()

		// given: an existing release pull request and a template that renders empty
		cfg := config.Default()
		cfg.Release.CommitSubject = "{{ if .Channel }}release {{ .Channel }}{{ end }}"

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{{
			Number: 7,
			URL:    "https://example.com/pr/7",
			Branch: "yeet/release-main",
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the existing release pull request
		_, err := r.Release(context.Background(), false)

		// then: rendered subject validation fails before remote content changes
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, 0, stub.updatePRCalls)
		testastic.Equal(t, 0, stub.updateFilesCalls)
	})

	t.Run("custom header and footer wrap PR body only", func(t *testing.T) {
		t.Parallel()

		// given: custom PR body header/footer and one releasable commit
		cfg := config.Default()
		cfg.Release.PRBodyHeader = "## Release checklist\n- [ ] smoke test"
		cfg.Release.PRBodyFooter = "Please review"

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: PR body includes custom wrapper text while changelog content stays clean
		testastic.NoError(t, err)
		testastic.AssertFile(
			t,
			"testdata/release_subject_formatting/custom_header_and_footer_wrap_p_r_body_only/pull_request_body.expected.md",
			result.PullRequest.Body,
		)
		testastic.AssertFile(
			t,
			"testdata/release_subject_formatting/custom_header_and_footer_wrap_p_r_body_only/plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
	})
}

func TestReleaseChangelogSourceOfTruth(t *testing.T) {
	t.Parallel()

	t.Run("reads a shared release branch changelog once", func(t *testing.T) {
		t.Parallel()

		// given: two release plans sharing one changelog on an existing release branch
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
		}

		stub := newProviderStub()
		existing := &forge.PullRequest{Branch: "yeet/release-main"}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"reads_a_shared_release_branch_changelog_once/existing_changelog.input.md",
		))
		stub.files[providerFileKey(existing.Branch, "CHANGELOG.md")] = existingChangelog

		r := newTestReleaser(t, cfg, stub)
		workflow := r.lifecycle
		result := &Result{Plans: []TargetPlan{
			{ID: "api", NextTag: "api-v1.2.3", Entry: changelog.ParseEntry("## api-v1.2.3 (2026-03-01)")},
			{ID: "web", NextTag: "web-v2.3.4", Entry: changelog.ParseEntry("## web-v2.3.4 (2026-03-01)")},
		}}

		// when: preserving edits for both release plans
		_, err := workflow.preserveExistingChangelogEdits(t.Context(), existing, result.Plans)

		// then: the shared branch and path are fetched once
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.getFileCallsByKey[providerFileKey(existing.Branch, "CHANGELOG.md")])
	})

	t.Run("caches a missing shared release branch changelog", func(t *testing.T) {
		t.Parallel()

		// given: two release plans sharing a missing changelog on an existing release branch
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
		}

		stub := newProviderStub()
		existing := &forge.PullRequest{Branch: "yeet/release-main"}
		r := newTestReleaser(t, cfg, stub)
		workflow := r.lifecycle
		result := &Result{Plans: []TargetPlan{
			{ID: "api", NextTag: "api-v1.2.3"},
			{ID: "web", NextTag: "web-v2.3.4"},
		}}

		// when: preserving edits for both release plans
		_, err := workflow.preserveExistingChangelogEdits(t.Context(), existing, result.Plans)

		// then: the shared missing branch and path are fetched once
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.getFileCallsByKey[providerFileKey(existing.Branch, "CHANGELOG.md")])
	})

	t.Run("preserves manual edits written before the changelog path changed", func(t *testing.T) {
		t.Parallel()

		// given: a release branch written when the changelog lived at a different path
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"default": {
				Type:      config.TargetTypePath,
				Path:      ".",
				TagPrefix: "v",
				Changelog: config.ChangelogConfig{File: "docs/CHANGELOG.md"},
			},
		}

		stub := newProviderStub()
		existing := &forge.PullRequest{
			Branch: "yeet/release-main",
			Body:   testManifestBody(t, "v1.2.3", "CHANGELOG.md"),
		}
		stub.files[providerFileKey(existing.Branch, "CHANGELOG.md")] = strings.TrimSpace(`
# Changelog

## v1.2.3 (2026-03-01)

### Features

- add a feature (abc1234)

### Upgrade notes

- rotate the signing key by hand
`)

		r := newTestReleaser(t, cfg, stub)
		workflow := r.lifecycle
		result := &Result{Plans: []TargetPlan{{
			ID:      "default",
			NextTag: "v1.2.3",
			Entry:   changelog.ParseEntry("## v1.2.3 (2026-03-01)\n\n### Features\n\n- add a feature (abc1234)"),
		}}}

		// when: preserving edits after the configured changelog path moved
		plans, err := workflow.preserveExistingChangelogEdits(t.Context(), existing, result.Plans)

		// then: the manual section recorded at the manifest path survives
		testastic.NoError(t, err)
		testastic.True(t, strings.Contains(changelog.Render(plans[0].Entry), "rotate the signing key by hand"))
	})

	t.Run("new release PR includes changelog guidance without editable notes markers", func(t *testing.T) {
		t.Parallel()

		// given: one releasable commit and no existing release PR
		cfg := config.Default()

		stub := newProviderStub()
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: the PR body tells users to edit the changelog and has no editable notes block
		testastic.NoError(t, err)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"new_release_p_r_includes_changelog_guidance_without_editable_notes_markers/"+
				"pull_request_body.expected.md",
			result.PullRequest.Body,
		)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"new_release_p_r_includes_changelog_guidance_without_editable_notes_markers/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)

		updatedChangelog := stub.files[providerFileKey("yeet/release-main", cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"new_release_p_r_includes_changelog_guidance_without_editable_notes_markers/"+
				"updated_changelog.expected.md",
			updatedChangelog,
		)
	})

	t.Run("existing release PR body notes are ignored when updating changelog", func(t *testing.T) {
		t.Parallel()

		// given: an existing pending release PR with old manually edited markdown notes
		cfg := config.Default()

		manualNotes := strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_p_r_body_notes_are_ignored_when_updating_changelog/"+
				"manual_notes.input.md",
		))

		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.4",
			Body: "## Release\n\n<!-- BEGIN_YEET_RELEASE_NOTES -->\n" +
				manualNotes +
				"\n<!-- END_YEET_RELEASE_NOTES -->\n",
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: updating the existing release PR
		result, err := r.Release(context.Background(), false)

		// then: old PR body notes do not affect the generated changelog entry
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.updatePRCalls)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_p_r_body_notes_are_ignored_when_updating_changelog/"+
				"pull_request_body.expected.md",
			result.PullRequest.Body,
		)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_p_r_body_notes_are_ignored_when_updating_changelog/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)

		updatedChangelog := stub.files[providerFileKey("yeet/release-main", cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_p_r_body_notes_are_ignored_when_updating_changelog/"+
				"updated_changelog.expected.md",
			updatedChangelog,
		)
	})

	t.Run("existing release branch changelog manual section is preserved on rerun", func(t *testing.T) {
		t.Parallel()

		// given: an existing pending release PR whose release branch changelog was manually edited
		cfg := config.Default()
		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.4",
			Body:   "## Release\n\nPreview only.",
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_changelog_manual_section_is_preserved_on_rerun/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: updating the existing release PR
		result, err := r.Release(context.Background(), false)

		// then: manual changelog-only content remains in the updated changelog entry
		testastic.NoError(t, err)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_changelog_manual_section_is_preserved_on_rerun/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)

		updatedChangelog := stub.files[providerFileKey("yeet/release-main", cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_changelog_manual_section_is_preserved_on_rerun/"+
				"updated_changelog.expected.md",
			updatedChangelog,
		)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_changelog_manual_section_is_preserved_on_rerun/"+
				"pull_request_body.expected.md",
			result.PullRequest.Body,
		)
	})

	t.Run("existing release branch freeform blocks are preserved on rerun", func(t *testing.T) {
		t.Parallel()

		// given: an existing release branch changelog containing freeform blocks
		cfg := config.Default()
		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.4",
			Body:   "## Release\n\nPreview only.",
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		fixtureDir := "testdata/release_changelog_source_of_truth/" +
			"existing_release_branch_freeform_blocks_are_preserved_on_rerun/"
		stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)] = strings.TrimSpace(
			readTestFile(t, fixtureDir+"existing_changelog.input.md"),
		)

		r := newTestReleaser(t, cfg, stub)

		// when: updating the existing release pull request
		result, err := r.Release(context.Background(), false)

		// then: the freeform blocks remain in the plan, pull request body, and branch changelog
		testastic.NoError(t, err)
		testastic.AssertFile(t, fixtureDir+"plan_0_changelog.expected.md", changelog.Render(result.Plans[0].Entry))
		testastic.AssertFile(t, fixtureDir+"pull_request_body.expected.md", result.PullRequest.Body)
		testastic.AssertFile(
			t,
			fixtureDir+"updated_changelog.expected.md",
			stub.files[providerFileKey("yeet/release-main", cfg.Changelog.File)],
		)
	})

	t.Run("existing release branch manual section is preserved when planned tag changes", func(t *testing.T) {
		t.Parallel()

		// given: a patch release PR with manual notes and a new feature commit that raises the planned version
		cfg := config.Default()
		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.4",
			Body:   testManifestBody(t, "v1.2.4", cfg.Changelog.File),
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add release automation",
		}}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_manual_section_is_preserved_when_planned_tag_changes/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the existing release PR
		result, err := r.Release(context.Background(), false)

		// then: the old manifest tag locates and preserves manual notes in the new minor release entry
		testastic.NoError(t, err)
		testastic.Equal(t, "v1.3.0", result.Plans[0].NextTag)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_manual_section_is_preserved_when_planned_tag_changes/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
		testastic.AssertFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"existing_release_branch_manual_section_is_preserved_when_planned_tag_changes/"+
				"updated_changelog.expected.md",
			stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)],
		)
	})

	t.Run("released manifest tag does not seed the next entry with published sections", func(t *testing.T) {
		t.Parallel()

		// given: a pending release PR whose manifest tag was already published
		cfg := config.Default()
		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.4",
			Body:   testManifestBody(t, "v1.2.4", cfg.Changelog.File),
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.4"}
		stub.tagList = []string{"v1.2.4"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)] = strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"released_manifest_tag_does_not_seed_the_next_entry_with_published_sections/"+
				"existing_changelog.input.md",
		))

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the existing release PR
		result, err := r.Release(context.Background(), false)

		// then: sections belonging to the published entry stay out of the new one
		testastic.NoError(t, err)
		testastic.Equal(t, "v1.2.5", result.Plans[0].NextTag)
		testastic.False(t, strings.Contains(changelog.Render(result.Plans[0].Entry), "BREAKING CHANGES"))
		testastic.False(t, strings.Contains(changelog.Render(result.Plans[0].Entry), "Features"))
	})

	t.Run("generated section headings are not preserved as manual edits", func(t *testing.T) {
		t.Parallel()

		// given: a release branch entry for the planned tag carrying sections this release does not produce
		cfg := config.Default()
		existingPR := &forge.PullRequest{
			Number: 42,
			Title:  "chore: release 1.2.5",
			Body:   testManifestBody(t, "v1.2.5", cfg.Changelog.File),
			URL:    "https://example.com/pr/42",
			Branch: "yeet/release-main",
		}

		stub := newProviderStub()
		stub.openPending = []*forge.PullRequest{existingPR}
		stub.latestRelease = &forge.Release{TagName: "v1.2.4"}
		stub.tagList = []string{"v1.2.4"}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "fix: patch bug",
		}}
		stub.files[providerFileKey(existingPR.Branch, cfg.Changelog.File)] = strings.TrimSpace(readTestFile(
			t,
			"testdata/release_changelog_source_of_truth/"+
				"generated_section_headings_are_not_preserved_as_manual_edits/"+
				"existing_changelog.input.md",
		))

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the existing release PR
		result, err := r.Release(context.Background(), false)

		// then: only headings the generator cannot produce survive
		testastic.NoError(t, err)
		testastic.Equal(t, "v1.2.5", result.Plans[0].NextTag)
		testastic.False(t, strings.Contains(changelog.Render(result.Plans[0].Entry), "BREAKING CHANGES"))
		testastic.False(t, strings.Contains(changelog.Render(result.Plans[0].Entry), "### Features"))
		testastic.True(t, strings.Contains(changelog.Render(result.Plans[0].Entry), "### Upgrade Notes"))
	})
}

func TestReleasePRBodyCompareURLUsesHeadCommit(t *testing.T) {
	t.Parallel()

	t.Run("github compare link uses latest commit sha in PR body", func(t *testing.T) {
		t.Parallel()

		// given: GitHub repo with existing release and one new commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.repoURL = "https://github.example.com/owner/repo"
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}

		const headSHA = "abcdef1234567890abcdef1234567890abcdef12"

		stub.commits = []history.CommitEntry{{
			Hash:    headSHA,
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: changelog keeps tag-to-tag compare while PR body links tag-to-head sha
		testastic.NoError(t, err)
		testastic.NotEqual(t, (*forge.PullRequest)(nil), result.PullRequest)

		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"github_compare_link_uses_latest_commit_sha_in_p_r_body/plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"github_compare_link_uses_latest_commit_sha_in_p_r_body/pull_request_body.expected.md",
			result.PullRequest.Body,
		)

		releaseBranch := "yeet/release-main"
		updatedChangelog := stub.files[providerFileKey(releaseBranch, cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"github_compare_link_uses_latest_commit_sha_in_p_r_body/release_branch_changelog.expected.md",
			updatedChangelog,
		)
	})

	t.Run("gitlab compare link uses latest commit sha in PR body", func(t *testing.T) {
		t.Parallel()

		// given: GitLab repo with existing release and one new commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.repoURL = "https://gitlab.example.com/group/repo"
		stub.pathPrefix = "/-"
		stub.latestRelease = &forge.Release{TagName: "v1.2.3"}
		stub.tagList = []string{"v1.2.3"}

		const headSHA = "1234567890abcdef1234567890abcdef12345678"

		stub.commits = []history.CommitEntry{{
			Hash:    headSHA,
			Message: "fix: patch bug",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR
		result, err := r.Release(context.Background(), false)

		// then: changelog keeps tag-to-tag compare while PR body links tag-to-head sha
		testastic.NoError(t, err)
		testastic.NotEqual(t, (*forge.PullRequest)(nil), result.PullRequest)

		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"gitlab_compare_link_uses_latest_commit_sha_in_p_r_body/plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"gitlab_compare_link_uses_latest_commit_sha_in_p_r_body/pull_request_body.expected.md",
			result.PullRequest.Body,
		)

		releaseBranch := "yeet/release-main"
		updatedChangelog := stub.files[providerFileKey(releaseBranch, cfg.Changelog.File)]
		testastic.AssertFile(
			t,
			"testdata/release_p_r_body_compare_u_r_l_uses_head_commit/"+
				"gitlab_compare_link_uses_latest_commit_sha_in_p_r_body/release_branch_changelog.expected.md",
			updatedChangelog,
		)
	})
}

func TestFinalizeMergedReleasePR(t *testing.T) {
	t.Parallel()

	t.Run("normalizes a compatible manifest changelog path before reading it", func(t *testing.T) {
		t.Parallel()

		// given: a legacy merged manifest with an equivalent noncanonical changelog path
		cfg := config.Default()
		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           testManifestBody(t, "v1.2.3", "./CHANGELOG.md"),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_release_from_latest_changelog_entry_and_marks_p_r_tagged/"+
				"existing_changelog.input.md",
		))

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the legacy merged release
		releases, err := r.finalizeMergedReleasePRs(t.Context())

		// then: finalization reads the canonical repository path and publishes the release
		testastic.NoError(t, err)
		testastic.Len(t, releases, 1)
		testastic.Equal(t, 1, stub.getFileCallsByKey[providerFileKey(cfg.Branch, cfg.Changelog.File)])
		testastic.Equal(t, 0, stub.getFileCallsByKey[providerFileKey(cfg.Branch, "./CHANGELOG.md")])
	})

	t.Run("validates release names before provider preflight", func(t *testing.T) {
		t.Parallel()

		// given: a merged release whose provider name template renders empty
		cfg := config.Default()
		cfg.Release.NameTemplate = "{{ if .Channel }}release {{ .Tag }}{{ end }}"
		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the merged release
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: name validation fails before provider preflight, release lookup, or publication
		testastic.ErrorIs(t, err, config.ErrInvalidConfig)
		testastic.Equal(t, 0, len(stub.preflightCalls))
		testastic.Equal(t, 0, stub.getReleaseByTagCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
	})

	t.Run("preflights tagging before release lookup and publication", func(t *testing.T) {
		t.Parallel()

		// given: a merged release whose tagged-label preflight fails
		cfg := config.Default()
		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.releasesByTag["v1.2.3"] = &forge.Release{
			TagName: "v1.2.3",
			URL:     "https://example.com/releases/v1.2.3",
		}
		stub.preflightErr = fmt.Errorf("%w: tagged label missing", forge.ErrReleasePRLabelMissing)

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the merged release
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the tagged label is preflighted before release lookup or publication
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrReleasePRLabelMissing)
		testastic.SliceEqual(t, []string{cfg.Release.Labels.Tagged}, stub.preflightCalls)
		testastic.Equal(t, 0, stub.getReleaseByTagCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("rejects merged pull request without merge commit", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR whose provider has not reported the final merge commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number: 42,
			URL:    "https://example.com/pr/42",
			Body:   testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch: "yeet/release-main",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_release_from_latest_changelog_entry_and_marks_p_r_tagged/"+
				"existing_changelog.input.md",
		))

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the merged release PR
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: finalization stops before resolving a mutable branch or publishing a release
		testastic.ErrorIs(t, err, forge.ErrEmptyCommitSHA)
		testastic.Equal(t, 0, stub.getReleaseByTagCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("reads a shared changelog once for multiple releases", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR with two tags sharing one base-branch changelog
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
				Changelog: config.ChangelogConfig{File: "CHANGELOG.md"},
			},
		}

		manifest, err := releaseManifestMarker(releaseManifest{
			BaseBranch: cfg.Branch,
			Targets: []releaseManifestEntry{
				{ID: "api", Type: string(config.TargetTypePath), Tag: "api-v1.2.3", ChangelogFile: "CHANGELOG.md"},
				{ID: "web", Type: string(config.TargetTypePath), Tag: "web-v2.3.4", ChangelogFile: "CHANGELOG.md"},
			},
		})
		testastic.NoError(t, err)

		deps := newProviderStub()
		deps.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           manifest,
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		source := newProviderStub()
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"reads_a_shared_changelog_once_for_multiple_releases/"+
				"existing_changelog.input.md",
		))
		source.files[providerFileKey(cfg.Branch, "CHANGELOG.md")] = existingChangelog

		r, err := newStubReleaserWithSource(t.Context(), cfg, deps, source)
		testastic.NoError(t, err)

		// when: finalizing both releases
		releases, err := r.finalizeMergedReleasePRs(t.Context())

		// then: each release gets its entry from one shared changelog read
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(releases))
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"reads_a_shared_changelog_once_for_multiple_releases/release_0_body.expected.md",
			releases[0].Release.Body,
		)
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"reads_a_shared_changelog_once_for_multiple_releases/release_1_body.expected.md",
			releases[1].Release.Body,
		)
		testastic.Equal(t, 0, deps.getFileCallsByKey[providerFileKey(cfg.Branch, "CHANGELOG.md")])
		testastic.Equal(t, 1, source.getFileCallsByKey[providerFileKey(cfg.Branch, "CHANGELOG.md")])
	})

	t.Run("creates release from latest changelog entry and marks PR tagged", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR and changelog entry on main
		cfg := config.Default()
		cfg.Release.NameTemplate = "{{ .Target }} {{ .Version }}"
		cfg.Release.Labels = config.ReleaseLabelsConfig{
			Pending: "release: waiting",
			Tagged:  "release: complete",
			Extra:   []string{"automated"},
		}

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_release_from_latest_changelog_entry_and_marks_p_r_tagged/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: release is created from matching changelog entry and PR is marked tagged
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, "v1.2.3", releases[0].Release.TagName)
		testastic.Equal(t, 1, stub.getReleaseByTagCalls)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.createReleaseOpts))
		testastic.Equal(t, "merged-sha", stub.createReleaseOpts[0].Ref)
		testastic.Equal(t, "default 1.2.3", stub.createReleaseOpts[0].Name)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.Equal(t, 42, stub.markTaggedCalls[0])
		testastic.SliceEqual(t, taggedPhaseOnly(), stub.releasePublishingStub.setLabelPhases)
		testastic.Equal(t, 1, len(stub.markTaggedLabels))
		testastic.Equal(t, cfg.Release.Labels.Pending, stub.markTaggedLabels[0].Pending)
		testastic.Equal(t, cfg.Release.Labels.Tagged, stub.markTaggedLabels[0].Tagged)
		testastic.SliceEqual(t, cfg.Release.Labels.Extra, stub.markTaggedLabels[0].Extra)
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_release_from_latest_changelog_entry_and_marks_p_r_tagged/"+
				"release_0_body.expected.md",
			releases[0].Release.Body,
		)
	})

	t.Run("ignores merged PR body release notes when changelog was not updated", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR with old manual notes that were not committed to CHANGELOG.md
		cfg := config.Default()

		manualNotes := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"ignores_merged_p_r_body_release_notes_when_changelog_was_not_updated/"+
				"manual_notes.input.md",
		))

		manifest := testManifestBody(t, "v1.2.3", cfg.Changelog.File)
		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number: 42,
			URL:    "https://example.com/pr/42",
			Body: "## Release\n\n<!-- BEGIN_YEET_RELEASE_NOTES -->\n" +
				manualNotes +
				"\n<!-- END_YEET_RELEASE_NOTES -->\n\n" + manifest,
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"ignores_merged_p_r_body_release_notes_when_changelog_was_not_updated/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: provider release notes come only from the matching changelog entry
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"ignores_merged_p_r_body_release_notes_when_changelog_was_not_updated/"+
				"release_0_body.expected.md",
			releases[0].Release.Body,
		)
	})

	t.Run("includes manual changelog notes in provider release", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR with manual notes committed to CHANGELOG.md
		cfg := config.Default()
		manifest := gitLabNormalizeYeetMarkers(testManifestBody(t, "v1.2.3", cfg.Changelog.File))

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         42,
			URL:            "https://example.com/pr/42",
			Body:           "## Release\n\n" + manifest,
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"includes_manual_changelog_notes_in_provider_release/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the release is created with the manual changelog notes
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"includes_manual_changelog_notes_in_provider_release/release_0_body.expected.md",
			releases[0].Release.Body,
		)
		testastic.Equal(t, 1, stub.createReleaseCalls)
	})

	t.Run("ignores malformed old PR body notes block", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR with a start notes marker but no end marker
		cfg := config.Default()
		manifest := testManifestBody(t, "v1.2.3", cfg.Changelog.File)

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number: 42,
			URL:    "https://example.com/pr/42",
			Body: "## Release\n\n<!-- BEGIN_YEET_RELEASE_NOTES -->\n" +
				"### Upgrade notes\n\nRestart workers after deploying.\n\n" + manifest,
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"ignores_malformed_old_p_r_body_notes_block/existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: old malformed release notes markers do not block changelog-based finalization
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.AssertFile(
			t,
			"testdata/finalize_merged_release_p_r/ignores_malformed_old_p_r_body_notes_block/release_0_body.expected.md",
			releases[0].Release.Body,
		)
	})

	t.Run("rejects manifest from unexpected release branch", func(t *testing.T) {
		t.Parallel()

		// given: a merged pending release PR from a branch other than the configured release branch
		cfg := config.Default()

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         33,
			URL:            "https://example.com/pr/33",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-v1.2.3",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"rejects_manifest_from_unexpected_release_branch/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the untrusted merged release PR
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: finalization fails before creating or marking a release
		testastic.ErrorIs(t, err, errInvalidReleaseManifest)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("skips creation when latest release already exists", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR already tagged in provider releases
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{
			TagName:   "v1.2.3",
			CommitSHA: "MERGED-SHA",
			URL:       "https://example.com/releases/v1.2.3",
		}
		stub.tagList = []string{"v1.2.3"}
		stub.mergedPR = &forge.PullRequest{
			Number:         9,
			URL:            "https://example.com/pr/9",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: existing release is reused and PR is still marked tagged
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, "v1.2.3", releases[0].Release.TagName)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.Equal(t, 9, stub.markTaggedCalls[0])
	})

	t.Run("reuses exact release for non-latest tag", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR for an older tag that already has a release
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.2.4", URL: "https://example.com/releases/v1.2.4"}
		stub.tagList = []string{"v1.2.4"}
		stub.releasesByTag["v1.2.3"] = &forge.Release{
			TagName:   "v1.2.3",
			CommitSHA: "merged-sha",
			URL:       "https://example.com/releases/v1.2.3",
		}
		stub.mergedPR = &forge.PullRequest{
			Number:         10,
			URL:            "https://example.com/pr/10",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the exact existing release is reused instead of checking only the latest release
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, "v1.2.3", releases[0].Release.TagName)
		testastic.Equal(t, "https://example.com/releases/v1.2.3", releases[0].Release.URL)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
		testastic.Equal(t, 10, stub.markTaggedCalls[0])
	})

	t.Run("rejects existing release at another commit", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR whose existing tag resolves elsewhere
		cfg := config.Default()
		stub := newProviderStub()
		stub.releasesByTag["v1.2.3"] = &forge.Release{
			TagName:   "v1.2.3",
			CommitSHA: "different-sha",
			URL:       "https://example.com/releases/v1.2.3",
		}
		stub.mergedPR = &forge.PullRequest{
			Number:         10,
			URL:            "https://example.com/pr/10",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the release
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the mismatch is returned before the PR is marked tagged
		testastic.ErrorIs(t, err, forge.ErrReleaseTagMismatch)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("accepts concurrent same commit release creation", func(t *testing.T) {
		t.Parallel()

		// given: release creation fails after another actor publishes the same commit
		cfg := config.Default()
		stub := newProviderStub()
		stub.createReleaseErr = errors.New("concurrent create conflict")
		stub.releaseOnCreateError = &forge.Release{
			TagName:   "v1.2.3",
			CommitSHA: "merged-sha",
			URL:       "https://example.com/releases/v1.2.3",
		}
		stub.mergedPR = &forge.PullRequest{
			Number:         10,
			URL:            "https://example.com/pr/10",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = "# Changelog\n\n## v1.2.3\n\nRelease notes."
		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the release
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the recovered same-commit release is accepted
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, 2, stub.getReleaseByTagCalls)
		testastic.Equal(t, 1, len(stub.markTaggedCalls))
	})

	t.Run("rejects concurrent conflicting release creation", func(t *testing.T) {
		t.Parallel()

		// given: release creation fails after another actor publishes another commit
		cfg := config.Default()
		createErr := errors.New("concurrent create conflict")
		stub := newProviderStub()
		stub.createReleaseErr = createErr
		stub.releaseOnCreateError = &forge.Release{
			TagName:   "v1.2.3",
			CommitSHA: "different-sha",
			URL:       "https://example.com/releases/v1.2.3",
		}
		stub.mergedPR = &forge.PullRequest{
			Number:         10,
			URL:            "https://example.com/pr/10",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = "# Changelog\n\n## v1.2.3\n\nRelease notes."
		r := newTestReleaser(t, cfg, stub)

		// when: finalizing the release
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the original creation failure is preserved and the PR stays pending
		testastic.ErrorIs(t, err, createErr)
		testastic.Equal(t, 2, stub.getReleaseByTagCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
	})

	t.Run("creates missing release when tag already exists", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR whose tag already exists without a release object
		cfg := config.Default()

		stub := newProviderStub()
		stub.tags["v1.2.3"] = true
		stub.mergedPR = &forge.PullRequest{
			Number:         11,
			URL:            "https://example.com/pr/11",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_missing_release_when_tag_already_exists/"+
				"existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: the provider owns the single tag lookup and reuses the existing tag
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, "v1.2.3", releases[0].Release.TagName)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.createReleaseOpts))
		testastic.Equal(t, "merged-sha", stub.createReleaseOpts[0].Ref)
	})

	t.Run("creates missing tag from merged commit ref", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR with a known merged commit SHA and no existing tag
		cfg := config.Default()

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         13,
			URL:            "https://example.com/pr/13",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		existingChangelog := strings.TrimSpace(readTestFile(
			t,
			"testdata/finalize_merged_release_p_r/"+
				"creates_missing_tag_from_merged_commit_ref/existing_changelog.input.md",
		))
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = existingChangelog

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: tag creation uses the merged commit ref instead of the current branch head
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(releases))
		testastic.Equal(t, "v1.2.3", releases[0].Release.TagName)
		testastic.Equal(t, 1, stub.createReleaseCalls)
		testastic.Equal(t, 1, len(stub.createReleaseOpts))
		testastic.Equal(t, "merged-sha", stub.createReleaseOpts[0].Ref)
	})

	t.Run("returns no-pr error when no merged pending release PR exists", func(t *testing.T) {
		t.Parallel()

		// given: no merged pending release PR
		r := newTestReleaser(t, config.Default(), newProviderStub())

		// when: finalizing merged release PR
		releases, err := r.finalizeMergedReleasePRs(context.Background())

		// then: nothing is finalized
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrNoPR)
		testastic.Equal(t, 0, len(releases))
	})

	t.Run("fails when PR has no release manifest marker", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR without manifest marker
		cfg := config.Default()

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number: 25,
			URL:    "https://example.com/pr/25",
			Branch: "yeet/release-main",
		}

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: manifest marker requirement is enforced
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, errInvalidReleaseManifest)
		testastic.Equal(t, 0, stub.createReleaseCalls)
	})

	t.Run("fails when matching changelog entry is missing", func(t *testing.T) {
		t.Parallel()

		// given: merged pending release PR but changelog lacks target tag entry
		cfg := config.Default()

		stub := newProviderStub()
		stub.mergedPR = &forge.PullRequest{
			Number:         12,
			URL:            "https://example.com/pr/12",
			Body:           testManifestBody(t, "v1.2.3", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha",
		}
		stub.files[providerFileKey(cfg.Branch, cfg.Changelog.File)] = "# Changelog\n\n## v1.2.2 (2026-02-20)"

		r := newTestReleaser(t, cfg, stub)

		// when: finalizing merged release PR
		_, err := r.finalizeMergedReleasePRs(context.Background())

		// then: missing entry is reported
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, changelog.ErrEntryNotFound)
	})
}

func TestReleaseTargetsMonorepo(t *testing.T) {
	t.Parallel()

	t.Run("plans path and derived targets from changed paths", func(t *testing.T) {
		t.Parallel()

		// given: a monorepo config with one path target and one derived root target
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "services/api/CHANGELOG.md"},
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			{Hash: "1234567890abcdef", Message: "fix: tidy repo metadata", Paths: []string{"README.md"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: the path target and derived target are both planned independently
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api", result.Plans[0].ID)
		testastic.Equal(t, 1, result.Plans[0].CommitCount)
		testastic.Equal(t, "api-v1.3.0", result.Plans[0].NextTag)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.Equal(t, "v3.1.0", result.Plans[1].NextTag)
	})

	t.Run("selected child target releases derived target with its own direct commits", func(t *testing.T) {
		t.Parallel()

		// given: a monorepo config with selected api target and an unselected root direct commit
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api", "apps/web"},
				Includes:     []string{"api", "web"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "web-v2.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			{Hash: "1234567890abcdef", Message: "feat: refresh landing page", Paths: []string{"README.md"}},
			{Hash: "fedcba0987654321", Message: "fix: patch dashboard", Paths: []string{"apps/web/src/app.tsx"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning only the api target
		result, err := releaseSelectedTargets(context.Background(), r, true, []string{"api"})

		// then: root releases every included change and its own direct commits since its tag
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api", result.Plans[0].ID)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.Equal(t, "v3.1.0", result.Plans[1].NextTag)
		testastic.Equal(t, 3, result.Plans[1].CommitCount)
		testastic.SliceEqual(t, []string{"api", "web"}, result.Plans[1].IncludedTargets)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_child_target_releases_derived_target_with_its_own_direct_commits/"+
				"plan_1_changelog.expected.md",
			changelog.Render(result.Plans[1].Entry),
		)
	})

	t.Run("selected derived target analyzes included child targets without emitting them", func(t *testing.T) {
		t.Parallel()

		// given: a derived target selected on its own with changes only in an included child target
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api", "apps/web"},
				Includes:     []string{"api", "web"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "web-v2.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning only the derived root target
		result, err := releaseSelectedTargets(context.Background(), r, true, []string{"root"})

		// then: root still releases based on child changes, but child targets are not emitted as top-level plans
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "root", result.Plans[0].ID)
		testastic.Equal(t, "v3.1.0", result.Plans[0].NextTag)
		testastic.Equal(t, 1, result.Plans[0].CommitCount)
		testastic.SliceEqual(t, []string{"api"}, result.Plans[0].IncludedTargets)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_target_analyzes_included_child_targets_without_emitting_them/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
	})

	t.Run("selected derived target PR compare link uses newest child sha", func(t *testing.T) {
		t.Parallel()

		// given: a derived root target selected on its own with child commits ordered newest-first on a later include
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api", "apps/web"},
				Includes:     []string{"api", "web"},
			},
		}

		stub := newProviderStub()
		stub.repoURL = "https://github.example.com/owner/repo"
		stub.tagList = []string{"v3.0.0", "web-v2.0.0", "api-v1.2.0"}

		const (
			webSHA = "fedcba0987654321fedcba0987654321fedcba09"
			apiSHA = "abcdef1234567890abcdef1234567890abcdef12"
		)

		stub.commits = []history.CommitEntry{
			{
				Hash:    webSHA,
				Message: "fix: patch dashboard",
				Paths:   []string{"apps/web/src/app.tsx"},
			},
			{
				Hash:    apiSHA,
				Message: "feat: add token rotation",
				Paths:   []string{"services/api/main.go"},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR for only the derived root target
		result, err := releaseSelectedTargets(context.Background(), r, false, []string{"root"})

		// then: the derived target compare link points at the newest included child commit
		// instead of include order or the unreleased tag
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "root", result.Plans[0].ID)
		testastic.Equal(t, 2, result.Plans[0].CommitCount)

		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_target_p_r_compare_link_uses_newest_child_sha/"+
				"plan_0_pr_changelog.expected.md",
			changelog.Render(result.Plans[0].PREntry),
		)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_target_p_r_compare_link_uses_newest_child_sha/"+
				"pull_request_body.expected.md",
			result.PullRequest.Body,
		)
	})

	t.Run("selected derived target PR compare link prefers newer child sha over older direct sha", func(t *testing.T) {
		t.Parallel()

		// given: a derived root target with both direct commits and newer child commits
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.repoURL = "https://github.example.com/owner/repo"
		stub.tagList = []string{"v3.0.0", "api-v1.2.0"}

		const (
			apiSHA  = "abcdef1234567890abcdef1234567890abcdef12"
			rootSHA = "fedcba0987654321fedcba0987654321fedcba09"
		)

		stub.commits = []history.CommitEntry{
			{
				Hash:    apiSHA,
				Message: "feat: add token rotation",
				Paths:   []string{"services/api/main.go"},
			},
			{
				Hash:    rootSHA,
				Message: "fix: tidy repo metadata",
				Paths:   []string{"README.md"},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: creating a release PR for only the derived root target
		result, err := releaseSelectedTargets(context.Background(), r, false, []string{"root"})

		// then: the release compares to its tag and the preview compares to the newest included commit
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "root", result.Plans[0].ID)
		testastic.Equal(t, apiSHA, result.Plans[0].PRCompareRef)
		testastic.Equal(t, stub.repoURL+"/compare/v3.0.0...v3.1.0", result.Plans[0].Entry.CompareURL)
		testastic.Equal(t, stub.repoURL+"/compare/v3.0.0..."+apiSHA, result.Plans[0].PREntry.CompareURL)

		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_target_p_r_compare_link_prefers_newer_child_sha_over_older_direct_sha/"+
				"plan_0_pr_changelog.expected.md",
			changelog.Render(result.Plans[0].PREntry),
		)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_target_p_r_compare_link_prefers_newer_child_sha_over_older_direct_sha/"+
				"pull_request_body.expected.md",
			result.PullRequest.Body,
		)
	})

	t.Run("selected derived and child targets emit only explicitly selected path targets", func(t *testing.T) {
		t.Parallel()

		// given: an explicitly selected child target plus its derived root target
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"web": {
				Type:      config.TargetTypePath,
				Path:      "apps/web",
				TagPrefix: "web-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api", "apps/web"},
				Includes:     []string{"api", "web"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "web-v2.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			{Hash: "1234567890abcdef", Message: "fix: patch dashboard", Paths: []string{"apps/web/src/app.tsx"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning the selected child target and its derived parent together
		result, err := releaseSelectedTargets(context.Background(), r, true, []string{"root", "api"})

		// then: api is emitted explicitly, root is emitted as selected, and unselected web is only used for analysis
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api", result.Plans[0].ID)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.SliceEqual(t, []string{"api", "web"}, result.Plans[1].IncludedTargets)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"selected_derived_and_child_targets_emit_only_explicitly_selected_path_targets/"+
				"plan_1_changelog.expected.md",
			changelog.Render(result.Plans[1].Entry),
		)
	})

	t.Run("derived target skips child changes it already released", func(t *testing.T) {
		t.Parallel()

		// given: root already released api feature X as v3.1.0, while api itself is still untagged for X
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.1.0", "v3.0.0", "api-v1.2.0"}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"api-v1.2.0": {
				{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: only api releases X, and root does not release it a second time
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "api", result.Plans[0].ID)
		testastic.Equal(t, "api-v1.3.0", result.Plans[0].NextTag)
	})

	t.Run("derived target keeps child changes the child released first", func(t *testing.T) {
		t.Parallel()

		// given: api released feature X as api-v1.3.0 before root, and root then got its own fix
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "api-v1.3.0", "api-v1.2.0"}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v3.0.0": {
				{Hash: "1234567890abcdef", Message: "fix: tidy repo metadata", Paths: []string{"README.md"}},
				{Hash: "abcdef1234567890", Message: "feat: add token rotation", Paths: []string{"services/api/main.go"}},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: root still releases api feature X with its own fix
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "root", result.Plans[0].ID)
		testastic.Equal(t, "v3.1.0", result.Plans[0].NextTag)
		testastic.Equal(t, 2, result.Plans[0].CommitCount)
		testastic.SliceEqual(t, []string{"api"}, result.Plans[0].IncludedTargets)
		testastic.AssertFile(
			t,
			"testdata/release_targets_monorepo/"+
				"derived_target_keeps_child_changes_the_child_released_first/"+
				"plan_0_changelog.expected.md",
			changelog.Render(result.Plans[0].Entry),
		)
	})

	t.Run("derived target does not release for a child release commit alone", func(t *testing.T) {
		t.Parallel()

		// given: root released api feature X as v3.1.0, then api released X with a release commit
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
				Changelog: config.ChangelogConfig{File: "services/api/CHANGELOG.md"},
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.1.0", "v3.0.0", "api-v1.3.0", "api-v1.2.0"}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v3.1.0": {
				{Hash: "2222222222222222", Message: "chore: release 1.3.0", Paths: []string{"services/api/CHANGELOG.md"}},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: nothing releases
		testastic.NoError(t, err)
		testastic.Equal(t, 0, len(result.Plans))
	})

	t.Run("derived target releases a child fix that only changes a version file", func(t *testing.T) {
		t.Parallel()

		// given: api's only change is a fix to its version file
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:         config.TargetTypePath,
				Path:         "services/api",
				TagPrefix:    "api-v",
				VersionFiles: []config.VersionFile{{Path: "services/api/Chart.yaml"}},
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{
				Hash:    "abcdef1234567890",
				Message: "fix(deps): update redis chart to 18.2.0",
				Paths:   []string{"services/api/Chart.yaml"},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: root releases the fix with api
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api-v1.2.1", result.Plans[0].NextTag)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.Equal(t, "v3.0.1", result.Plans[1].NextTag)
		testastic.SliceEqual(t, []string{"api"}, result.Plans[1].IncludedTargets)
	})

	t.Run("derived target bumps from child commit types, not child Release-As", func(t *testing.T) {
		t.Parallel()

		// given: api requests 2.0.0 with Release-As and also has a fix, both in root's range
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api": {
				Type:      config.TargetTypePath,
				Path:      "services/api",
				TagPrefix: "api-v",
			},
			"root": {
				Type:         config.TargetTypeDerived,
				Path:         ".",
				TagPrefix:    "v",
				ExcludePaths: []string{"services/api"},
				Includes:     []string{"api"},
			},
		}

		stub := newProviderStub()
		stub.tagList = []string{"v3.0.0", "api-v1.2.0"}
		stub.commits = []history.CommitEntry{
			{
				Hash:    "abcdef1234567890",
				Message: "chore: request a stable api\n\nRelease-As: 2.0.0",
				Paths:   []string{"services/api/main.go"},
			},
			{Hash: "1234567890abcdef", Message: "fix: patch token check", Paths: []string{"services/api/auth.go"}},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: planning a release wave
		result, err := r.Release(context.Background(), true)

		// then: api takes the requested version, while root bumps by the fix alone
		testastic.NoError(t, err)
		testastic.Equal(t, 2, len(result.Plans))
		testastic.Equal(t, "api-v2.0.0", result.Plans[0].NextTag)
		testastic.Equal(t, "root", result.Plans[1].ID)
		testastic.Equal(t, "v3.0.1", result.Plans[1].NextTag)
		testastic.SliceEqual(t, []string{"api"}, result.Plans[1].IncludedTargets)
	})
}

func TestReleaseDryRunAccountsForUntaggedMergedPR(t *testing.T) {
	t.Parallel()

	t.Run("plans no new release when no commits follow untagged merged PR", func(t *testing.T) {
		t.Parallel()

		// given: a merged release PR waiting to be tagged and no newer commits
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.0.0"}
		stub.tagList = []string{"v1.0.0"}
		stub.mergedPR = &forge.PullRequest{
			Number:         10,
			URL:            "https://example.com/pr/10",
			Body:           testManifestBody(t, "v1.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha-110",
		}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v1.0.0": {{Hash: "merged-sha-110", Message: "feat: release feature"}},
			"v1.1.0": {},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release in dry-run mode
		result, err := r.Release(t.Context(), true)

		// then: no new plan is emitted, pending tag is recorded, and zero mutations occur
		testastic.NoError(t, err)
		testastic.Equal(t, 0, len(result.Plans))
		testastic.Equal(t, 0, len(result.Releases))
		testastic.SliceEqual(t, []forge.TagRef{{Name: "v1.1.0", CommitSHA: "merged-sha-110"}}, result.PendingTags)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
		testastic.SliceEqual(t, []string{"v1.1.0"}, stub.singleRefProbes())
	})

	t.Run("plans the next version from untagged merged PR boundary", func(t *testing.T) {
		t.Parallel()

		// given: an untagged merged PR for v1.1.0 and a subsequent fix commit
		cfg := config.Default()

		stub := newProviderStub()
		stub.latestRelease = &forge.Release{TagName: "v1.0.0"}
		stub.tagList = []string{"v1.0.0"}
		stub.mergedPR = &forge.PullRequest{
			Number:         11,
			URL:            "https://example.com/pr/11",
			Body:           testManifestBody(t, "v1.1.0", cfg.Changelog.File),
			Branch:         "yeet/release-main",
			MergeCommitSHA: "merged-sha-110",
		}
		stub.commitsByRef = map[string][]history.CommitEntry{
			"v1.0.0": {
				{Hash: "post-merge-sha", Message: "fix: patch after merge"},
				{Hash: "merged-sha-110", Message: "feat: release feature"},
			},
			"v1.1.0": {
				{Hash: "post-merge-sha", Message: "fix: patch after merge"},
			},
		}

		r := newTestReleaser(t, cfg, stub)

		// when: running release in dry-run mode
		result, err := r.Release(t.Context(), true)

		// then: dry run plans v1.1.1 instead of re-planning v1.1.0 without mutations
		testastic.NoError(t, err)
		testastic.Equal(t, 1, len(result.Plans))
		testastic.Equal(t, "1.1.0", result.Plans[0].CurrentVersion)
		testastic.Equal(t, "v1.1.1", result.Plans[0].NextTag)
		testastic.Equal(t, 0, len(result.Releases))
		testastic.SliceEqual(t, []forge.TagRef{{Name: "v1.1.0", CommitSHA: "merged-sha-110"}}, result.PendingTags)
		testastic.Equal(t, 1, stub.findMergedPRCalls)
		testastic.Equal(t, 0, stub.createReleaseCalls)
		testastic.Equal(t, 0, stub.createPRCalls)
		testastic.Equal(t, 0, len(stub.markTaggedCalls))
		testastic.SliceEqual(t, []string{"v1.1.0"}, stub.singleRefProbes())
	})
}
