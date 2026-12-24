package provider

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/go-github/v93/github"
	"github.com/monkescience/yeet/internal/forge"
)

func (g *GitHub) ListTagRefs(ctx context.Context) ([]forge.TagRef, error) {
	refs, err := foldTagRefs(ctx, g.tagPages, func(tag *github.RepositoryTag) (string, string, bool) {
		if tag == nil || tag.GetCommit() == nil {
			return "", "", false
		}

		return tag.GetName(), tag.GetCommit().GetSHA(), true
	})
	if err != nil {
		return nil, err
	}

	g.logger.DebugContext(ctx, "listed tags", slog.Int("count", len(refs)))

	return refs, nil
}

func (g *GitHub) GetBranchHead(ctx context.Context, branch string) (string, error) {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return "", fmt.Errorf("%w: empty branch", forge.ErrRefNotFound)
	}

	sha, err := g.resolveCommitSHA(ctx, "heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("get branch head %q: %w", branch, err)
	}

	return sha, nil
}

func (g *GitHub) IsAncestor(ctx context.Context, ancestorSHA, descendantSHA string) (bool, error) {
	comparison, _, err := g.client.Repositories.CompareCommits(
		ctx,
		g.repo.Owner,
		g.repo.Name,
		ancestorSHA,
		descendantSHA,
		&github.ListOptions{PerPage: 1},
	)
	if err != nil {
		if isGitHubNotFound(err) {
			return false, fmt.Errorf("%w: compare %q with %q", forge.ErrRefNotFound, ancestorSHA, descendantSHA)
		}

		return false, fmt.Errorf("compare %q with %q: %w", ancestorSHA, descendantSHA, err)
	}

	switch comparison.GetStatus() {
	case "ahead", "identical":
		return true, nil
	default:
		return false, nil
	}
}

func (g *GitHub) tagPages(ctx context.Context, handle func(*github.RepositoryTag) (bool, error)) error {
	options := &github.ListOptions{PerPage: gitHubPageSize}

	return paginate(ctx, "listing tags",
		func(page int) ([]*github.RepositoryTag, int, error) {
			options.Page = page

			pageTags, resp, err := g.client.Repositories.ListTags(ctx, g.repo.Owner, g.repo.Name, options)
			if err != nil {
				return nil, 0, fmt.Errorf("list tags: %w", err)
			}

			return pageTags, gitHubNextPage(resp), nil
		},
		handle,
	)
}

func (g *GitHub) resolveCommitSHA(ctx context.Context, ref string) (string, error) {
	commit, _, err := g.client.Repositories.GetCommit(
		ctx,
		g.repo.Owner,
		g.repo.Name,
		escapeGitHubRefPath(ref),
		nil,
	)
	if err != nil {
		if isGitHubNotFound(err) || isGitHubUnknownRef(err) {
			return "", fmt.Errorf("%w: ref %q", forge.ErrRefNotFound, ref)
		}

		return "", fmt.Errorf("get commit for ref %q: %w", ref, err)
	}

	sha := commit.GetSHA()
	if sha == "" {
		return "", fmt.Errorf("%w: ref %q", forge.ErrEmptyCommitSHA, ref)
	}

	return sha, nil
}
