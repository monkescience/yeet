package release

import (
	"context"

	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/history"
)

type versionHistoryProvider interface {
	ListTags(ctx context.Context) ([]forge.TagRef, error)
	GetCommitsSinceRefs(
		ctx context.Context,
		refs []string,
		includePaths bool,
		knownTags []forge.TagRef,
	) (history.CommitHistory, error)
}

type releaseSource interface {
	versionHistoryProvider
	BaseSHA() string
	GetFile(ctx context.Context, path string) (string, error)
}

type repoMetadataProvider interface {
	RepoURL() string
	PathPrefix() string
	CompareURL(fromRef, toRef string) string
}

type releasePRProvider interface {
	FindOpenPendingReleasePRs(
		ctx context.Context,
		baseBranch, pendingLabel string,
		expectedBranches ...string,
	) ([]*forge.PullRequest, error)
	FindOpenPendingReleasePRsForBase(
		ctx context.Context,
		baseBranch, pendingLabel string,
	) ([]*forge.PullRequest, error)
	CreateReleasePR(ctx context.Context, opts forge.ReleasePROptions) (*forge.PullRequest, error)
	RequestReleasePRReviewers(ctx context.Context, number int, reviewers []string) error
	EnsureReleasePROpen(ctx context.Context, number int) error
	UpdateReleasePR(ctx context.Context, number int, pushedSHA string, opts forge.ReleasePROptions) error
	EnsureAutoMerge(ctx context.Context, number int, opts forge.MergeReleasePROptions) error
	MergeReleasePR(ctx context.Context, number int, opts forge.MergeReleasePROptions) (string, error)
	releasePRLabelSetter
	MaxPRBodyLength() int
}

type releasePRLabelSetter interface {
	SetReleasePRLabels(
		ctx context.Context,
		number int,
		labels forge.ReleasePRLabels,
		phase forge.ReleasePRPhase,
	) error
}

type releasePRTaggingPreflighter interface {
	PreflightReleasePRTagging(ctx context.Context, taggedLabel string) error
}

type releaseFileProvider interface {
	GetFile(ctx context.Context, branch, path string) (string, error)
	UpdateFiles(
		ctx context.Context,
		branch, baseSHA string,
		files map[string]forge.FileUpdate,
		message string,
	) (string, error)
}

type releasePublishingProvider interface {
	FindMergedReleasePR(
		ctx context.Context,
		baseBranch, pendingLabel string,
		expectedBranches ...string,
	) (*forge.PullRequest, error)
	FindMergedReleasePRs(
		ctx context.Context,
		baseBranch, pendingLabel string,
		expectedBranches ...string,
	) ([]*forge.PullRequest, error)
	GetReleaseByTag(ctx context.Context, tag string) (*forge.Release, error)
	CreateRelease(ctx context.Context, opts forge.ReleaseOptions) (*forge.Release, error)
	releasePRLabelSetter
	releasePRTaggingPreflighter
}

type releaseForge interface {
	releasePRProvider
	releaseFileProvider
	releasePublishingProvider
}
