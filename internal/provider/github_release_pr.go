package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/logattr"
)

const gitHubMaxPRBodyLength = 65536

var _ forgeMerge[forge.MergeMethod] = (*gitHubMerge)(nil)

func (g *GitHub) CreateReleasePR(ctx context.Context, opts forge.ReleasePROptions) (*forge.PullRequest, error) {
	err := g.labelDefinitions().validateExtras(ctx, opts.Labels.Extra)
	if err != nil {
		return nil, wrapReleasePRLabelsError(err)
	}

	err = g.validateReviewers(ctx, opts.Reviewers)
	if err != nil {
		return nil, err
	}

	g.logger.DebugContext(ctx, "creating pull request",
		slog.String("head", opts.ReleaseBranch),
		slog.String("base", opts.BaseBranch),
	)

	pr, _, err := g.client.PullRequests.Create(ctx, g.repo.Owner, g.repo.Name, github.CreatePullRequest{
		Title: new(opts.Title),
		Body:  new(opts.Body),
		Head:  opts.ReleaseBranch,
		Base:  opts.BaseBranch,
	})
	if err != nil {
		return nil, fmt.Errorf("create pull request: %w", err)
	}

	g.logger.DebugContext(ctx, "created pull request",
		logattr.PullRequestNumber(int64(pr.GetNumber())),
		slog.String("url", pr.GetHTMLURL()),
	)

	if len(opts.Reviewers) > 0 {
		err = g.requestPullRequestReviewers(ctx, pr.GetNumber(), opts.Reviewers)
		if err != nil {
			return nil, err
		}
	}

	return &forge.PullRequest{
		Number:    pr.GetNumber(),
		Reference: gitHubPullRequestReference(pr.GetNumber()),
		Title:     pr.GetTitle(),
		Body:      pr.GetBody(),
		URL:       pr.GetHTMLURL(),
		Branch:    opts.ReleaseBranch,
	}, nil
}

func (g *GitHub) RequestReleasePRReviewers(ctx context.Context, number int, reviewers []string) error {
	if len(reviewers) == 0 {
		return nil
	}

	err := g.validateReviewers(ctx, reviewers)
	if err != nil {
		return err
	}

	return g.requestPullRequestReviewers(ctx, number, reviewers)
}

func (g *GitHub) requestPullRequestReviewers(ctx context.Context, number int, reviewers []string) error {
	_, _, err := g.client.PullRequests.RequestReviewers(ctx, g.repo.Owner, g.repo.Name, number,
		github.ReviewersRequest{Reviewers: reviewers})
	if err != nil {
		return fmt.Errorf("request reviewers %v for pull request #%d: %w", reviewers, number, err)
	}

	g.logger.DebugContext(ctx, "requested reviewers",
		logattr.PullRequestNumber(int64(number)),
		slog.Int("reviewer_count", len(reviewers)),
	)

	return nil
}

func (g *GitHub) validateReviewers(ctx context.Context, reviewers []string) error {
	if len(reviewers) == 0 {
		return nil
	}

	g.logger.DebugContext(ctx, "validating reviewers", slog.Int("reviewer_count", len(reviewers)))

	for _, reviewer := range reviewers {
		if reviewer == "." || reviewer == ".." {
			return &ReviewerError{
				Reviewer: reviewer,
				Problem:  "reviewer is not a valid GitHub username",
				Err:      fmt.Errorf("%w: %q is not a valid GitHub username", forge.ErrReviewerNotFound, reviewer),
			}
		}

		isCollaborator, _, err := g.client.Repositories.IsCollaborator(
			ctx,
			g.repo.Owner,
			g.repo.Name,
			url.PathEscape(reviewer),
		)
		if err != nil {
			return fmt.Errorf("check reviewer %q: %w", reviewer, err)
		}

		if !isCollaborator {
			return &ReviewerError{
				Reviewer: reviewer,
				Problem:  "reviewer is not a repository collaborator",
				Err:      fmt.Errorf("%w: %q is not a repository collaborator", forge.ErrReviewerNotFound, reviewer),
			}
		}
	}

	return nil
}

func (g *GitHub) MaxPRBodyLength() int {
	return gitHubMaxPRBodyLength
}

func (g *GitHub) EnsureReleasePROpen(ctx context.Context, number int) error {
	return g.ensureReleasePRUpdatable(ctx, number, "")
}

func (g *GitHub) ensureReleasePRUpdatable(ctx context.Context, number int, pushedSHA string) error {
	current, _, err := g.client.PullRequests.Get(ctx, g.repo.Owner, g.repo.Name, number)
	if err != nil {
		return fmt.Errorf("check pull request #%d state: %w", number, err)
	}

	isOpen := !current.GetMerged() && strings.EqualFold(current.GetState(), "open")
	mergedAtPushedHead := current.GetMerged() && pushedSHA != "" && current.GetHead().GetSHA() == pushedSHA

	if !isOpen && !mergedAtPushedHead {
		return fmt.Errorf("check pull request #%d state: %w", number, forge.ErrReleasePRNotOpen)
	}

	return nil
}

func (g *GitHub) UpdateReleasePR(ctx context.Context, number int, pushedSHA string, opts forge.ReleasePROptions) error {
	g.logger.DebugContext(ctx, "updating pull request", logattr.PullRequestNumber(int64(number)))

	err := g.ensureReleasePRUpdatable(ctx, number, pushedSHA)
	if err != nil {
		return err
	}

	_, _, err = g.client.PullRequests.Edit(ctx, g.repo.Owner, g.repo.Name, number, &github.PullRequest{
		Title: new(opts.Title),
		Body:  new(opts.Body),
	})
	if err != nil {
		return fmt.Errorf("update pull request #%d: %w", number, err)
	}

	g.logger.DebugContext(ctx, "updated pull request", logattr.PullRequestNumber(int64(number)))

	return nil
}

func (g *GitHub) FindOpenPendingReleasePRs(
	ctx context.Context,
	baseBranch, pendingLabel string,
	expectedBranches ...string,
) ([]*forge.PullRequest, error) {
	if len(expectedBranches) > 1 {
		return collectExpectedBranchPRs(expectedBranches, func(branch string) ([]*forge.PullRequest, error) {
			return g.FindOpenPendingReleasePRs(ctx, baseBranch, pendingLabel, branch)
		})
	}

	expectedBranch := expectedReleaseBranch(g.releaseBranch, baseBranch, expectedBranches)

	return g.findOpenPendingReleasePRs(ctx, baseBranch, pendingLabel, expectedBranch, false)
}

func (g *GitHub) FindOpenPendingReleasePRsForBase(
	ctx context.Context,
	baseBranch, pendingLabel string,
) ([]*forge.PullRequest, error) {
	return g.findOpenPendingReleasePRs(ctx, baseBranch, pendingLabel, "", true)
}

//nolint:funlen // Pagination closures keep trust and lifecycle checks beside candidate mapping.
func (g *GitHub) findOpenPendingReleasePRs(
	ctx context.Context,
	baseBranch, pendingLabel, expectedBranch string,
	anyBranch bool,
) ([]*forge.PullRequest, error) {
	options := &github.PullRequestListOptions{
		State:     "open",
		Base:      baseBranch,
		Sort:      "updated",
		Direction: sortDirectionDesc,
		PerPage:   gitHubPageSize,
	}
	if !anyBranch {
		options.Head = g.repo.Owner + ":" + expectedBranch
	}

	pendingPRs := make([]*forge.PullRequest, 0)

	err := paginate(ctx, "listing open pending release PRs",
		func(page int) ([]*github.PullRequest, int, error) {
			options.Page = page

			prs, resp, err := g.client.PullRequests.List(ctx, g.repo.Owner, g.repo.Name, options)
			if err != nil {
				return nil, 0, fmt.Errorf("list pull requests: %w", err)
			}

			return prs, gitHubNextPage(resp), nil
		},
		func(pr *github.PullRequest) (bool, error) {
			if anyBranch && !g.isTrustedOpenPRRepository(pr) {
				return false, nil
			}

			if !anyBranch && !g.isTrustedReleasePR(pr, baseBranch, expectedBranch) {
				return false, nil
			}

			branch := pr.GetHead().GetRef()

			labels := gitHubLabelNames(pr.Labels)
			if anyBranch && classifyReleasePRLabels(labels, pendingLabel, foldedLabelMatch) != releasePRLabelsPending {
				return false, nil
			}

			needsLabel, err := needsPendingLabel(
				labels,
				pendingLabel,
				foldedLabelMatch,
				gitHubPullRequestReference(pr.GetNumber()),
				branch,
			)
			if err != nil {
				return false, err
			}

			pendingPRs = append(pendingPRs, &forge.PullRequest{
				Number:            pr.GetNumber(),
				Reference:         gitHubPullRequestReference(pr.GetNumber()),
				Title:             pr.GetTitle(),
				Body:              pr.GetBody(),
				URL:               pr.GetHTMLURL(),
				Branch:            branch,
				NeedsPendingLabel: needsLabel,
			})

			return false, nil
		},
	)
	if err != nil {
		return nil, err
	}

	g.logger.DebugContext(ctx, "listed open pending release pull requests",
		slog.String("base", baseBranch),
		slog.String("label", pendingLabel),
		slog.Int("count", len(pendingPRs)),
	)

	return pendingPRs, nil
}

func (g *GitHub) isTrustedOpenPRRepository(pullRequest *github.PullRequest) bool {
	if pullRequest == nil || pullRequest.GetHead() == nil {
		return false
	}

	return isGitHubSameRepository(g.repo, pullRequest.GetHead())
}

func (g *GitHub) FindMergedReleasePRs(
	ctx context.Context,
	baseBranch, pendingLabel string,
	expectedBranches ...string,
) ([]*forge.PullRequest, error) {
	branches := expectedBranches
	if len(branches) == 0 {
		branches = []string{expectedReleaseBranch(g.releaseBranch, baseBranch, nil)}
	}

	return collectExpectedBranchMergedPRs(branches, func(branch string) (*forge.PullRequest, error) {
		return g.FindMergedReleasePR(ctx, baseBranch, pendingLabel, branch)
	})
}

type gitHubMergedCandidate struct {
	listed *github.PullRequest
	full   *github.PullRequest
}

func (g *GitHub) FindMergedReleasePR(
	ctx context.Context,
	baseBranch, pendingLabel string,
	expectedBranches ...string,
) (*forge.PullRequest, error) {
	expectedBranch := expectedReleaseBranch(g.releaseBranch, baseBranch, expectedBranches)

	candidates, err := g.listGitHubMergedCandidates(ctx, baseBranch, expectedBranch)
	if err != nil {
		return nil, err
	}

	best, err := g.resolveLatestGitHubMergedCandidate(ctx, candidates, pendingLabel)
	if err != nil {
		return nil, err
	}

	full := best.full
	if full == nil {
		var getErr error

		full, _, getErr = g.client.PullRequests.Get(ctx, g.repo.Owner, g.repo.Name, best.listed.GetNumber())
		if getErr != nil {
			return nil, fmt.Errorf("get pull request #%d: %w", best.listed.GetNumber(), getErr)
		}
	}

	if !full.GetMerged() || !g.isTrustedReleasePR(full, baseBranch, expectedBranch) {
		return nil, forge.ErrNoPR
	}

	found := &forge.PullRequest{
		Number:         full.GetNumber(),
		Reference:      gitHubPullRequestReference(full.GetNumber()),
		Title:          full.GetTitle(),
		Body:           full.GetBody(),
		URL:            full.GetHTMLURL(),
		Branch:         full.GetHead().GetRef(),
		MergeCommitSHA: full.GetMergeCommitSHA(),
	}

	g.logger.DebugContext(ctx, "found merged release pull request",
		logattr.PullRequestNumber(int64(found.Number)),
		slog.String("url", found.URL),
		slog.String("merge_sha", found.MergeCommitSHA),
	)

	return found, nil
}

func (g *GitHub) listGitHubMergedCandidates(
	ctx context.Context,
	baseBranch, expectedBranch string,
) ([]gitHubMergedCandidate, error) {
	options := &github.PullRequestListOptions{
		State:   "closed",
		Head:    g.repo.Owner + ":" + expectedBranch,
		Base:    baseBranch,
		PerPage: gitHubPageSize,
	}

	candidates := make([]gitHubMergedCandidate, 0)

	err := paginate(ctx, "listing merged release PRs",
		func(page int) ([]*github.PullRequest, int, error) {
			options.Page = page

			prs, resp, err := g.client.PullRequests.List(ctx, g.repo.Owner, g.repo.Name, options)
			if err != nil {
				return nil, 0, fmt.Errorf("list pull requests: %w", err)
			}

			return prs, gitHubNextPage(resp), nil
		},
		func(pr *github.PullRequest) (bool, error) {
			if !g.isTrustedReleasePR(pr, baseBranch, expectedBranch) {
				return false, nil
			}

			candidates = append(candidates, gitHubMergedCandidate{listed: pr})

			return false, nil
		},
	)
	if err != nil {
		return nil, err
	}

	return candidates, nil
}

func (g *GitHub) resolveLatestGitHubMergedCandidate(
	ctx context.Context,
	candidates []gitHubMergedCandidate,
	pendingLabel string,
) (*gitHubMergedCandidate, error) {
	best, err := resolveMergedReleasePR(ctx, candidates, mergedCandidates[gitHubMergedCandidate]{
		mergedAt: func(candidate gitHubMergedCandidate) (time.Time, bool) {
			if candidate.listed.MergedAt == nil {
				return time.Time{}, false
			}

			return gitHubMergedAt(candidate.listed), true
		},
		hydrate: func(ctx context.Context, candidate gitHubMergedCandidate) (gitHubMergedCandidate, bool, error) {
			number := candidate.listed.GetNumber()

			full, _, err := g.client.PullRequests.Get(ctx, g.repo.Owner, g.repo.Name, number)
			if err != nil {
				return candidate, false, fmt.Errorf("get pull request #%d: %w", number, err)
			}

			if !full.GetMerged() {
				return candidate, false, nil
			}

			if full.MergedAt == nil {
				return candidate, false, mergeTimeMissingError(gitHubPullRequestReference(number))
			}

			return gitHubMergedCandidate{listed: full, full: full}, true, nil
		},
		reference: func(candidate gitHubMergedCandidate) string {
			return gitHubPullRequestReference(candidate.listed.GetNumber())
		},
		labelState: func(candidate gitHubMergedCandidate) releasePRLabelState {
			return classifyReleasePRLabels(gitHubLabelNames(candidate.listed.Labels), pendingLabel, foldedLabelMatch)
		},
	})
	if err != nil {
		return nil, err
	}

	return &best, nil
}

func gitHubMergedAt(pr *github.PullRequest) time.Time {
	if pr.MergedAt == nil {
		return time.Time{}
	}

	return pr.MergedAt.Time
}

func (g *GitHub) SetReleasePRLabels(
	ctx context.Context,
	number int,
	labels forge.ReleasePRLabels,
	phase forge.ReleasePRPhase,
) error {
	err := g.labelDefinitions().prepare(ctx, labels, phase)
	if err != nil {
		return wrapReleasePRLabelsError(err)
	}

	change := managedLabelChange(labels, phase)

	return wrapReleasePRLabelsError(g.applyLabels(ctx, number, change.anchor, change.add, change.remove))
}

func (g *GitHub) PreflightReleasePRTagging(ctx context.Context, taggedLabel string) error {
	return wrapReleasePRLabelsError(g.labelDefinitions().validateExisting(ctx, taggedLabel, "tagged"))
}

func (g *GitHub) applyLabels(ctx context.Context, number int, anchor string, add, remove []string) error {
	err := g.addIssueLabels(ctx, number, labelsAnchoredFirst(anchor, add))
	if err != nil {
		return err
	}

	for _, label := range remove {
		err = g.removeIssueLabel(ctx, number, label)
		if err != nil {
			return err
		}
	}

	return nil
}

func (g *GitHub) MergeReleasePR(ctx context.Context, number int, opts forge.MergeReleasePROptions) (string, error) {
	g.logger.DebugContext(ctx, "merging pull request", logattr.PullRequestNumber(int64(number)))

	driver := mergeDriver[forge.MergeMethod]{
		forge:         &gitHubMerge{provider: g, number: number},
		polling:       g.polling,
		logger:        g.logger,
		baseBranch:    opts.BaseBranch,
		releaseBranch: mergeExpectedReleaseBranch(g.releaseBranch, opts.ReleaseBranch),
	}

	return driver.run(ctx, opts)
}

type gitHubMerge struct {
	provider *GitHub
	number   int
}

func (m *gitHubMerge) state(ctx context.Context) (mergeState, error) {
	pullRequest, _, err := m.provider.client.PullRequests.Get(
		ctx,
		m.provider.repo.Owner,
		m.provider.repo.Name,
		m.number,
	)
	if err != nil {
		return mergeState{}, fmt.Errorf("get pull request #%d: %w", m.number, err)
	}

	return gitHubMergeState(m.provider.repo, m.number, pullRequest), nil
}

func (m *gitHubMerge) resolveMethod(ctx context.Context, requested forge.MergeMethod) (forge.MergeMethod, error) {
	return m.provider.resolveGitHubMergeMethod(ctx, requested)
}

func (m *gitHubMerge) execute(ctx context.Context, current mergeState, method forge.MergeMethod) (string, bool, error) {
	mergeOptions := &github.PullRequestOptions{MergeMethod: string(method)}
	if current.HeadSHA != "" {
		mergeOptions.SHA = current.HeadSHA
	}

	result, _, err := m.provider.client.PullRequests.Merge(
		ctx,
		m.provider.repo.Owner,
		m.provider.repo.Name,
		m.number,
		"",
		mergeOptions,
	)
	if err != nil {
		return "", false, fmt.Errorf("merge pull request #%d: %w", m.number, err)
	}

	if !result.GetMerged() {
		return "", false, blockedMergeMessage(
			current.Reference,
			forge.MergeBlockedReasonUnknown,
			"merge not completed",
			result.GetMessage(),
		)
	}

	m.provider.logger.DebugContext(ctx, "merged pull request",
		logattr.PullRequestNumber(int64(m.number)),
		slog.String("method", string(method)),
		slog.String("merge_sha", result.GetSHA()),
	)

	mergeSHA := strings.TrimSpace(result.GetSHA())

	return mergeSHA, mergeSHA == "", nil
}

func gitHubMergeState(repo repoInfo, number int, pullRequest *github.PullRequest) mergeState {
	head := pullRequest.GetHead()
	state := pullRequest.GetState()
	mergeableState := strings.TrimSpace(pullRequest.GetMergeableState())

	return mergeState{
		Reference:        gitHubPullRequestReference(number),
		RawReadiness:     "mergeable_state=" + mergeableState,
		MergeStatus:      mergeableState,
		MergeCommitSHA:   strings.TrimSpace(pullRequest.GetMergeCommitSHA()),
		HeadSHA:          strings.TrimSpace(head.GetSHA()),
		SourceBranch:     head.GetRef(),
		BaseBranch:       pullRequest.GetBase().GetRef(),
		IsOpen:           state == "open",
		IsMerged:         pullRequest.GetMerged(),
		IsClosedUnmerged: state == "closed" && !pullRequest.GetMerged(),
		IsDraft:          pullRequest.GetDraft() || mergeableState == "draft",
		HasConflicts:     isGitHubMergeStateConflicted(mergeableState),
		ReadinessBlocked: isGitHubMergeStateReadinessBlocked(mergeableState),
		SameRepository:   isGitHubSameRepository(repo, head),
	}
}

func (g *GitHub) isTrustedReleasePR(
	pullRequest *github.PullRequest,
	baseBranch string,
	expectedBranches ...string,
) bool {
	if pullRequest == nil || pullRequest.GetHead() == nil {
		return false
	}

	head := pullRequest.GetHead()
	expectedBranch := expectedReleaseBranch(g.releaseBranch, baseBranch, expectedBranches)

	return strings.TrimSpace(head.GetRef()) == strings.TrimSpace(expectedBranch) &&
		isGitHubSameRepository(g.repo, head)
}

func isGitHubSameRepository(repo repoInfo, head *github.PullRequestBranch) bool {
	return strings.EqualFold(strings.TrimSpace(head.GetRepo().GetFullName()), repo.Owner+"/"+repo.Name)
}

func (g *GitHub) labelDefinitions() labelDefinitions {
	return labelDefinitions{
		get: func(ctx context.Context, name string) error {
			_, _, err := g.client.Issues.GetLabel(ctx, g.repo.Owner, g.repo.Name, url.PathEscape(name))
			if err != nil {
				return fmt.Errorf("get label %q: %w", name, err)
			}

			return nil
		},
		create: func(ctx context.Context, name, color, description string) error {
			_, _, err := g.client.Issues.CreateLabel(ctx, g.repo.Owner, g.repo.Name, github.CreateIssueLabelRequest{
				Name:        name,
				Color:       new(color),
				Description: new(description),
			})
			if err != nil {
				return fmt.Errorf("create label %q: %w", name, err)
			}

			return nil
		},
		isNotFound:      isGitHubNotFound,
		isAlreadyExists: isGitHubLabelAlreadyExists,
		cache:           &g.labels,
		normalize:       strings.ToLower,
	}
}

func isGitHubLabelAlreadyExists(err error) bool {
	ghErr, ok := errors.AsType[*github.ErrorResponse](err)
	if !ok || ghErr.Response == nil || ghErr.Response.StatusCode != http.StatusUnprocessableEntity {
		return false
	}

	return slices.ContainsFunc(ghErr.Errors, func(item github.Error) bool {
		return strings.EqualFold(item.Code, "already_exists")
	})
}

func (g *GitHub) addIssueLabels(ctx context.Context, number int, labels []string) error {
	_, _, err := g.client.Issues.AddLabelsToIssue(ctx, g.repo.Owner, g.repo.Name, number, labels)
	if err != nil {
		return fmt.Errorf("add labels to pull request #%d: %w", number, err)
	}

	return nil
}

func (g *GitHub) removeIssueLabel(ctx context.Context, number int, label string) error {
	_, err := g.client.Issues.RemoveLabelForIssue(
		ctx, g.repo.Owner, g.repo.Name, number, url.PathEscape(label),
	)
	if err != nil {
		if isGitHubNotFound(err) {
			return nil
		}

		return fmt.Errorf("remove label %q from pull request #%d: %w", label, number, err)
	}

	return nil
}

func gitHubLabelNames(labels []*github.Label) []string {
	names := make([]string, 0, len(labels))
	for _, label := range labels {
		names = append(names, label.GetName())
	}

	return names
}

func gitHubPullRequestReference(number int) string {
	return fmt.Sprintf("pull request #%d", number)
}

func isGitHubMergeStateReadinessBlocked(state string) bool {
	switch state {
	case "blocked":
		return true
	default:
		return false
	}
}

func isGitHubMergeStateConflicted(state string) bool {
	return state == "dirty"
}

func (g *GitHub) resolveGitHubMergeMethod(ctx context.Context, requested forge.MergeMethod) (forge.MergeMethod, error) {
	repo, _, err := g.client.Repositories.Get(ctx, g.repo.Owner, g.repo.Name)
	if err != nil {
		return "", fmt.Errorf("get repository merge settings: %w", err)
	}

	allowSquash := repo.GetAllowSquashMerge()
	allowRebase := repo.GetAllowRebaseMerge()
	allowMerge := repo.GetAllowMergeCommit()

	if requested == "" {
		requested = forge.MergeMethodAuto
	}

	switch requested {
	case forge.MergeMethodAuto:
		if allowSquash {
			return forge.MergeMethodSquash, nil
		}

		if allowRebase {
			return forge.MergeMethodRebase, nil
		}

		if allowMerge {
			return forge.MergeMethodMerge, nil
		}

		return "", gitHubMergeMethodBlocked("no merge methods enabled in repository settings")
	case forge.MergeMethodSquash:
		if !allowSquash {
			return "", gitHubMergeMethodDisabled(requested)
		}
	case forge.MergeMethodRebase:
		if !allowRebase {
			return "", gitHubMergeMethodDisabled(requested)
		}
	case forge.MergeMethodMerge:
		if !allowMerge {
			return "", gitHubMergeMethodDisabled(requested)
		}
	default:
		return "", &forge.MergeMethodUnsupportedError{Method: requested}
	}

	return requested, nil
}

func gitHubMergeMethodDisabled(requested forge.MergeMethod) error {
	return gitHubMergeMethodBlocked(fmt.Sprintf("merge method %q disabled by repository settings", requested))
}

func gitHubMergeMethodBlocked(detail string) error {
	return blockedMerge("", forge.MergeBlockedReasonMethod, detail)
}
