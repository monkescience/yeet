//nolint:testpackage // This test validates unexported release lifecycle behavior.
package release

import (
	"context"
	"strings"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/changelog"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/history"
)

func TestReleaseRefreshWritesBranchFilesBeforeTheManifest(t *testing.T) {
	t.Parallel()

	// given: an open pending release PR and a commit that moves the version on
	cfg := config.Default()

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number: 7,
		URL:    "https://example.com/pr/7",
		Branch: "yeet/release-main",
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add a thing",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: the run refreshes that pull request
	_, err := r.Release(context.Background(), false)

	// then: the open state is verified before files are pushed, and the branch carries
	// the new tags and changelog before the body advertises them, so a merge inside
	// the window publishes the older tag the next run re-plans from instead of one
	// whose commits were never written
	testastic.NoError(t, err)
	testastic.SliceEqual(t, []string{"EnsureReleasePROpen", "UpdateFiles", "UpdateReleasePR"}, stub.sequence.calls)
}

func TestReleaseRefreshPassesThePushedHeadToTheManifestUpdate(t *testing.T) {
	t.Parallel()

	// given: an open pending release PR and a provider that reports the commit it pushed
	cfg := config.Default()

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number: 7,
		URL:    "https://example.com/pr/7",
		Branch: "yeet/release-main",
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add a thing",
	}}
	stub.updateFilesSHA = "70757368656400000000000000000000000000ff"

	r := newTestReleaser(t, cfg, stub)

	// when: the run refreshes that pull request
	_, err := r.Release(t.Context(), false)

	// then: the manifest update receives the pushed head so a merge at that head still gets the new body
	testastic.NoError(t, err)
	testastic.SliceEqual(t, []string{"70757368656400000000000000000000000000ff"}, stub.updatePRPushedSHAs)
}

func TestReleaseRefreshAbortsWhenPRClosedBeforePush(t *testing.T) {
	t.Parallel()

	// given: an open pending release PR that merges or closes before branch files are pushed
	cfg := config.Default()
	cfg.Release.AutoMerge = true
	cfg.Release.AutoMergeMode = config.AutoMergeModeDirect

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number: 7,
		URL:    "https://example.com/pr/7",
		Branch: "yeet/release-main",
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add a thing",
	}}
	stub.ensurePROpenErr = forge.ErrReleasePRNotOpen

	r := newTestReleaser(t, cfg, stub)

	// when: the run attempts to refresh the pull request
	_, err := r.Release(t.Context(), false)

	// then: the refresh aborts with ErrReleasePRNotOpen without pushing commits or updating the PR
	testastic.ErrorIs(t, err, forge.ErrReleasePRNotOpen)
	testastic.Equal(t, 1, stub.ensurePROpenCalls)
	testastic.Equal(t, 0, stub.updateFilesCalls)
	testastic.Equal(t, 0, stub.updatePRCalls)
	testastic.Equal(t, 0, stub.mergePRCalls)
	testastic.Equal(t, 0, len(stub.autoMergeNumbers))
}

func TestReleaseAdoptionAbortsWhenUnlabeledPRClosedBeforeMutating(t *testing.T) {
	t.Parallel()

	// given: an unlabeled release PR that closes or merges before adoption mutates reviewers or labels
	cfg := config.Default()
	cfg.Release.Reviewers = []string{"alice"}

	stub := newProviderStub()
	stub.openPending = []*forge.PullRequest{{
		Number:            7,
		URL:               "https://example.com/pr/7",
		Branch:            "yeet/release-main",
		NeedsPendingLabel: true,
	}}
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "feat: add a thing",
	}}
	stub.ensurePROpenErr = forge.ErrReleasePRNotOpen

	r := newTestReleaser(t, cfg, stub)

	// when: the run attempts to adopt and refresh the pull request
	_, err := r.Release(t.Context(), false)

	// then: adoption aborts with ErrReleasePRNotOpen without requesting reviewers, labeling, or pushing
	testastic.ErrorIs(t, err, forge.ErrReleasePRNotOpen)
	testastic.Equal(t, 1, stub.ensurePROpenCalls)
	testastic.Equal(t, 0, stub.requestReviewersCalls)
	testastic.Equal(t, 0, len(stub.markPendingCalls))
	testastic.Equal(t, 0, stub.updateFilesCalls)
	testastic.Equal(t, 0, stub.updatePRCalls)
}

func TestReleaseRefreshAbortsWhenPRClosedMidRefresh(t *testing.T) {
	t.Parallel()

	for _, mode := range []config.AutoMergeMode{
		config.AutoMergeModeProvider,
		config.AutoMergeModeDirect,
	} {
		t.Run(string(mode), func(t *testing.T) {
			t.Parallel()

			// given: an open pending release PR that merges or closes before UpdateReleasePR runs
			cfg := config.Default()
			cfg.Release.AutoMerge = true
			cfg.Release.AutoMergeMode = mode

			stub := newProviderStub()
			stub.openPending = []*forge.PullRequest{{
				Number: 7,
				URL:    "https://example.com/pr/7",
				Branch: "yeet/release-main",
			}}
			stub.commits = []history.CommitEntry{{
				Hash:    "abcdef1234567890",
				Message: "feat: add a thing",
			}}
			stub.updatePRErr = forge.ErrReleasePRNotOpen

			r := newTestReleaser(t, cfg, stub)

			// when: the run attempts to refresh the pull request
			_, err := r.Release(t.Context(), false)

			// then: the refresh aborts with ErrReleasePRNotOpen without triggering auto-merge
			testastic.ErrorIs(t, err, forge.ErrReleasePRNotOpen)
			testastic.Equal(t, 1, stub.updatePRCalls)
			testastic.Equal(t, 0, stub.mergePRCalls)
			testastic.Equal(t, 0, len(stub.autoMergeNumbers))
		})
	}
}

func TestReleaseRejectsOversizedPRBodyBeforeUpdatingFiles(t *testing.T) {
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

	// when: creating a release pull request
	_, err := r.Release(t.Context(), false)

	// then: validation fails before the release branch or pull request is created
	testastic.ErrorIs(t, err, config.ErrInvalidConfig)
	testastic.Equal(t, 0, stub.updateFilesCalls)
	testastic.Equal(t, 0, stub.createPRCalls)
}

func TestReleaseUsesConfiguredBranchTemplate(t *testing.T) {
	t.Parallel()

	// given: a custom branch convention and one releasable commit
	cfg := config.Default()
	cfg.Release.BranchTemplate = "automation/{{ .Branch }}/release"

	stub := newProviderStub()
	stub.commits = []history.CommitEntry{{
		Hash:    "abcdef1234567890",
		Message: "fix: patch bug",
	}}

	r := newTestReleaser(t, cfg, stub)

	// when: creating the release pull request
	_, err := r.Release(t.Context(), false)

	// then: branch writes and the pull request use the same rendered branch
	testastic.NoError(t, err)
	testastic.Equal(t, 1, len(stub.createPROptions))
	testastic.Equal(t, "automation/main/release", stub.createPROptions[0].ReleaseBranch)
	testastic.Equal(t, "automation/main/release", stub.updates[0].branch)
}

func TestPreserveTargetChangelogEdits(t *testing.T) {
	t.Parallel()

	t.Run("drops a child target section absent from this release wave", func(t *testing.T) {
		t.Parallel()

		// given: a release branch entry written by a wave that released both children
		cfg := config.Default()
		cfg.Targets = map[string]config.Target{
			"api":  {Type: config.TargetTypePath, Path: "services/api", TagPrefix: "api-v"},
			"web":  {Type: config.TargetTypePath, Path: "apps/web", TagPrefix: "web-v"},
			"root": {Type: config.TargetTypeDerived, Includes: []string{"api", "web"}, TagPrefix: "v"},
		}

		branch := "yeet/release-main"
		stub := newProviderStub()
		stub.files[providerFileKey(branch, "CHANGELOG.md")] = strings.TrimSpace(`
# Changelog

## v3.1.0 (2026-03-01)

### api

### Features

- add token rotation (abcdef1)

### web

### Bug Fixes

- patch dashboard (1234567)
`)

		r := newTestReleaser(t, cfg, stub)
		workflow := r.lifecycle

		web := derivedChild{
			target: r.core.targets["web"],
			sections: changelog.ParseEntry(
				"## web-v2.1.5 (2026-03-02)\n\n### Bug Fixes\n\n- patch dashboard again (89abcde)\n",
			).Sections,
		}

		plan := TargetPlan{
			ID:              "root",
			Type:            config.TargetTypeDerived,
			NextTag:         "v3.1.0",
			IncludedTargets: []string{"web"},
			Entry: derivedChangelogEntry(
				newTargetChangelogEntry(
					t.Context(), r.core.targets["root"], "v3.1.0", "", nil, r.core.timestamp(), r.core.metadata,
				),
				r.core.targets["root"].Includes,
				[]derivedChild{web},
				"",
				"v3.1.0",
				r.core.metadata,
			),
		}
		plan.PREntry = plan.Entry

		// when: refreshing the release PR against the previous wave's entry
		edits, found, err := workflow.preserveTargetChangelogEdits(t.Context(), branch, "CHANGELOG.md", "v3.1.0", plan)

		// then: the child that did not release again leaves no stale heading behind
		testastic.NoError(t, err)
		testastic.True(t, found)
		testastic.NotContains(t, changelog.Render(edits.Entry), "### api")
		testastic.NotContains(t, changelog.Render(edits.PREntry), "### api")
	})

	t.Run("skips obsolete release-branch symlink when refreshing against newly configured real file", func(t *testing.T) {
		t.Parallel()

		// given: an open release PR whose manifest points at an obsolete symlinked changelog on the release branch
		// while the repository config now points at the real changelog file on main
		cfg := config.Default()
		cfg.Changelog.File = "docs/CHANGELOG.md"

		manifestBody, err := releaseManifestMarker(releaseManifest{
			BaseBranch: cfg.Branch,
			Targets: []releaseManifestEntry{{
				ID:            "default",
				Type:          string(config.TargetTypePath),
				Tag:           "v0.1.0",
				ChangelogFile: "CHANGELOG.md",
			}},
		})
		testastic.NoError(t, err)

		stub := newProviderStub()
		stub.files[providerFileKey(cfg.Branch, "docs/CHANGELOG.md")] = "# Changelog\n"
		stub.fileErrors = map[string]error{
			providerFileKey("yeet/release-main", "CHANGELOG.md"): &forge.FileSymlinkError{
				Path:   "CHANGELOG.md",
				Target: "# Changelog\n",
			},
		}
		stub.openPending = []*forge.PullRequest{{
			Number: 7,
			URL:    "https://example.com/pr/7",
			Branch: "yeet/release-main",
			Body:   manifestBody,
		}}
		stub.commits = []history.CommitEntry{{
			Hash:    "abcdef1234567890",
			Message: "feat: add a thing",
		}}

		r := newTestReleaser(t, cfg, stub)

		// when: refreshing the open release PR after switching config to the real changelog file
		_, err = r.Release(t.Context(), false)

		// then: yeet skips the obsolete release-branch symlink and rebuilds the branch using docs/CHANGELOG.md
		testastic.NoError(t, err)
		testastic.Equal(t, 1, stub.updateFilesCalls)
		testastic.Equal(t, 1, stub.updatePRCalls)
		testastic.Contains(t, stub.files[providerFileKey("yeet/release-main", "docs/CHANGELOG.md")], "add a thing")
	})
}
