package release

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/monkescience/yeet/internal/changelog"
	"github.com/monkescience/yeet/internal/config"
	"github.com/monkescience/yeet/internal/forge"
)

type releaseUnitLifecycle struct {
	core          *releaseCore
	text          *releaseText
	forge         releaseForge
	branchUpdater *releaseBranchUpdater
	publisher     *releasePublisher
	changelogs    *changelogFileCache
	labels        labelLifecycle
}

type releaseUnitBatchOutcome struct {
	units    []releaseUnitOutcome
	releases []FinalizedRelease
}

type releaseUnitOutcome struct {
	unit        string
	plans       []TargetPlan
	text        *RenderedRelease
	pullRequest *forge.PullRequest
	pushedSHA   string
	releases    []FinalizedRelease
	err         error
}

func newReleaseUnitLifecycle(
	core *releaseCore,
	text *releaseText,
	source releaseSource,
	forge releaseForge,
	publisher *releasePublisher,
) *releaseUnitLifecycle {
	return &releaseUnitLifecycle{
		core:          core,
		text:          text,
		forge:         forge,
		branchUpdater: newReleaseBranchUpdater(core, source, forge),
		publisher:     publisher,
		changelogs:    newChangelogFileCache(),
		labels:        newLabelLifecycle(core.cfg, forge),
	}
}

func (l *releaseUnitLifecycle) finalize(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	var outcome releaseUnitBatchOutcome

	var err error

	if l.core.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
		outcome, err = l.finalizeIndependent(ctx, units)
	} else {
		outcome, err = l.finalizeCombined(ctx, units)
	}

	if err != nil {
		return outcome, err
	}

	for _, release := range outcome.releases {
		slog.InfoContext(ctx, "finalized release",
			slog.String("target", release.TargetID),
			slog.String("tag", release.Release.TagName),
			slog.String("url", release.Release.URL),
		)
	}

	return outcome, nil
}

func (l *releaseUnitLifecycle) preview(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	outcome, err := l.renderUnits(ctx, units)
	if err != nil {
		return outcome, err
	}

	l.logReleaseAnalysis(ctx, units)

	return outcome, nil
}

func (l *releaseUnitLifecycle) renderUnits(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	outcome := releaseUnitBatchOutcome{
		units: make([]releaseUnitOutcome, 0, len(units)),
	}

	for _, unit := range units {
		text, err := l.render(ctx, unit.Plans, unit.ReleaseBranch, unit.ID)
		if err != nil {
			return releaseUnitBatchOutcome{}, err
		}

		outcome.units = append(outcome.units, releaseUnitOutcome{
			unit:  unit.ID,
			plans: slices.Clone(unit.Plans),
			text:  text,
		})
	}

	return outcome, nil
}

func (l *releaseUnitLifecycle) apply(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	outcome, err := l.renderUnits(ctx, units)
	if err != nil {
		return outcome, operationFailed("render release", err)
	}

	err = l.preflight(ctx, units)
	if err != nil {
		return outcome, operationFailed("check open release pull requests", err)
	}

	l.logReleaseAnalysis(ctx, units)

	reconciliationErr := operationFailed("reconcile release pull requests", l.reconcile(ctx, units, &outcome))
	autoMergeErr := operationFailed("merge and publish release", l.autoMergeUnits(ctx, &outcome))

	return outcome, errors.Join(reconciliationErr, autoMergeErr)
}

func (l *releaseUnitLifecycle) logReleaseAnalysis(ctx context.Context, units []releaseUnit) {
	targetCount := 0
	for _, unit := range units {
		targetCount += len(unit.Plans)
	}

	if targetCount == 0 {
		slog.DebugContext(ctx, "no releasable commits found")

		return
	}

	slog.DebugContext(ctx, "release analysis complete", slog.Int("targets", targetCount))
}

func (l *releaseUnitLifecycle) preflight(ctx context.Context, units []releaseUnit) error {
	err := l.validateNoIncompatibleOpenReleasePR(ctx)
	if err != nil {
		return err
	}

	return l.validateExistingUnitManifests(ctx, units)
}

func (l *releaseUnitLifecycle) validateNoIncompatibleOpenReleasePR(ctx context.Context) error {
	configuredUnits, err := configuredReleaseUnits(l.core)
	if err != nil {
		return err
	}

	pullRequests, err := l.forge.FindOpenPendingReleasePRsForBase(
		ctx,
		l.core.run.baseBranch,
		l.core.cfg.Release.Labels.Pending,
	)
	if err != nil {
		return operationFailed("find open release pull requests", fmt.Errorf("find incompatible release PRs: %w", err))
	}

	if l.core.cfg.Release.PullRequestMode != config.PullRequestModeIndependent {
		return validateCombinedOpenReleasePRs(pullRequests, configuredUnits)
	}

	return validateIndependentOpenReleasePRs(pullRequests, configuredUnits)
}

func validateCombinedOpenReleasePRs(pullRequests []*forge.PullRequest, configuredUnits []releaseUnit) error {
	errList := make([]error, 0)
	combinedBranches := make(map[string]struct{}, len(configuredUnits))

	for _, unit := range configuredUnits {
		if unit.ID == combinedReleaseUnitID {
			combinedBranches[unit.ReleaseBranch] = struct{}{}
		}
	}

	for _, pullRequest := range pullRequests {
		if _, current := combinedBranches[strings.TrimSpace(pullRequest.Branch)]; current {
			manifest, manifestErr := releaseManifestFromPullRequest(pullRequest)
			if manifestErr != nil {
				continue
			}

			manifestUnitID := strings.TrimSpace(manifest.Unit)
			if manifestUnitID == "" || manifestUnitID == combinedReleaseUnitID {
				continue
			}
		}

		errList = append(errList, incompatiblePendingReleaseError(pullRequest, configuredUnits))
	}

	return errors.Join(errList...)
}

func validateIndependentOpenReleasePRs(pullRequests []*forge.PullRequest, configuredUnits []releaseUnit) error {
	errList := make([]error, 0)
	currentBranches := make(map[string]struct{}, len(configuredUnits))

	for _, unit := range configuredUnits {
		if unit.ID != combinedReleaseUnitID {
			currentBranches[unit.ReleaseBranch] = struct{}{}
		}
	}

	for _, pullRequest := range pullRequests {
		if _, current := currentBranches[strings.TrimSpace(pullRequest.Branch)]; current {
			manifest, manifestErr := releaseManifestFromPullRequest(pullRequest)
			if manifestErr != nil {
				continue
			}

			manifestUnitID := strings.TrimSpace(manifest.Unit)
			if manifestUnitID != "" && slices.ContainsFunc(configuredUnits, func(unit releaseUnit) bool {
				return unit.ID != combinedReleaseUnitID && unit.ID == manifestUnitID
			}) {
				continue
			}
		}

		errList = append(errList, incompatiblePendingReleaseError(pullRequest, configuredUnits))
	}

	return errors.Join(errList...)
}

func incompatiblePendingReleaseError(pullRequest *forge.PullRequest, configuredUnits []releaseUnit) error {
	unit, _, matchErr := matchReleaseUnit(pullRequest, configuredUnits)

	var mismatch *ManifestMismatch
	if manifest, ok := errors.AsType[*ManifestError](matchErr); ok {
		mismatch = manifest.Mismatch
	}

	problem := "release manifest does not match the current configuration"
	unitID := ""

	if matchErr == nil {
		problem = "release unit is no longer configured"
		unitID = unit.ID
		matchErr = fmt.Errorf("%w: stale release unit %q", errInvalidReleaseManifest, unit.ID)
	}

	const remedy = "merge it under the old configuration, or close or relabel it"

	return &PendingReleaseError{
		References: []string{pullRequestReference(pullRequest)},
		URLs:       []string{pullRequest.URL},
		Unit:       unitID,
		Branch:     strings.TrimSpace(pullRequest.Branch),
		Problem:    problem,
		Hint:       remedy,
		Mismatch:   mismatch,
		cause: fmt.Errorf(
			"%w: incompatible release %s %s: %v, %s",
			ErrMultiplePendingReleasePRs,
			pullRequestReference(pullRequest),
			pullRequest.URL,
			matchErr,
			remedy,
		),
	}
}

func (l *releaseUnitLifecycle) validateExistingUnitManifests(
	ctx context.Context,
	units []releaseUnit,
) error {
	if l.core.cfg.Release.PullRequestMode != config.PullRequestModeIndependent {
		return nil
	}

	errList := make([]error, 0)

	for _, unit := range units {
		pullRequests, err := l.findPendingPRs(ctx, unit)
		if err != nil {
			errList = append(errList, l.unitError(unit.ID, "manifest preflight", err))

			continue
		}

		if len(pullRequests) != 1 {
			continue
		}

		manifest, err := releaseManifestFromPullRequest(pullRequests[0])
		if err == nil {
			_, err = l.core.validateReleaseManifest(pullRequests[0], manifest, unit)
		}

		if err != nil {
			errList = append(errList, l.unitError(unit.ID, "manifest preflight", err))
		}
	}

	return errors.Join(errList...)
}

func (l *releaseUnitLifecycle) reconcile(
	ctx context.Context,
	units []releaseUnit,
	outcome *releaseUnitBatchOutcome,
) error {
	errs := make([]error, 0)

	for index, unit := range units {
		if l.core.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
			slog.DebugContext(ctx, "reconciling release unit",
				slog.String("unit", unit.ID),
			)
		}

		unitOutcome := &outcome.units[index]
		reconciled, err := l.createOrUpdate(ctx, unit, unitOutcome.text)
		unitOutcome.pullRequest = reconciled.pullRequest
		unitOutcome.pushedSHA = reconciled.pushedSHA
		unitOutcome.plans = reconciled.plans

		if reconciled.text != nil {
			unitOutcome.text = reconciled.text
		}

		if err == nil {
			continue
		}

		unitErr := l.unitError(unit.ID, "reconciliation", err)
		unitOutcome.err = unitErr
		errs = append(errs, unitErr)
	}

	return errors.Join(errs...)
}

func (l *releaseUnitLifecycle) autoMergeUnits(
	ctx context.Context,
	outcome *releaseUnitBatchOutcome,
) error {
	if !l.core.run.autoMerge.enabled {
		return nil
	}

	errs := make([]error, 0)

	for index := range outcome.units {
		unitOutcome := &outcome.units[index]
		if unitOutcome.err != nil {
			continue
		}

		if l.core.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
			slog.DebugContext(ctx, "auto-merging release unit",
				slog.String("unit", unitOutcome.unit),
			)
		}

		published, err := l.autoMerge(
			ctx,
			unitOutcome.pullRequest,
			unitOutcome.pushedSHA,
			unitOutcome.plans,
			unitOutcome.text.ReleaseNames,
		)
		unitOutcome.releases = append(unitOutcome.releases, published...)
		outcome.releases = append(outcome.releases, published...)

		if err == nil {
			continue
		}

		unitErr := l.unitError(unitOutcome.unit, "auto-merge", err)
		unitOutcome.err = unitErr
		errs = append(errs, unitErr)
	}

	return errors.Join(errs...)
}

type mergedReleaseUnit struct {
	unit        releaseUnit
	unitIndex   int
	pullRequest *forge.PullRequest
	err         error
}

func (l *releaseUnitLifecycle) collectCombinedMergedUnits(
	ctx context.Context,
	units []releaseUnit,
) []mergedReleaseUnit {
	lookups := make([]mergedReleaseUnit, 0, len(units))

	for index, unit := range units {
		mergedPR, err := l.publisher.findMergedReleasePR(ctx, unit)
		if errors.Is(err, forge.ErrNoPR) {
			continue
		}

		lookups = append(lookups, mergedReleaseUnit{
			unit:        unit,
			unitIndex:   index,
			pullRequest: mergedPR,
			err:         err,
		})
	}

	return lookups
}

func (l *releaseUnitLifecycle) collectIndependentMergedUnits(
	ctx context.Context,
	units []releaseUnit,
) ([]mergedReleaseUnit, []error) {
	pullRequests, err := l.forge.FindMergedReleasePRs(
		ctx,
		l.core.run.baseBranch,
		l.core.cfg.Release.Labels.Pending,
		unitReleaseBranches(units)...,
	)

	errList := make([]error, 0)
	if err != nil {
		errList = append(errList, operationFailed("find merged release pull requests",
			fmt.Errorf("find independent merged release PRs: %w", err)))
	}

	matched := make([]mergedReleaseUnit, 0, len(pullRequests))

	for _, pullRequest := range pullRequests {
		unit, unitIndex, matchErr := matchReleaseUnit(pullRequest, units)
		if matchErr != nil {
			errList = append(errList, matchErr)

			continue
		}

		matched = append(matched, mergedReleaseUnit{
			unit:        unit,
			unitIndex:   unitIndex,
			pullRequest: pullRequest,
		})
	}

	return matched, errList
}

func (l *releaseUnitLifecycle) finalizeCombined(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	outcome := releaseUnitBatchOutcome{
		units: make([]releaseUnitOutcome, len(units)),
	}

	for index, unit := range units {
		outcome.units[index].unit = unit.ID
	}

	lookups := l.collectCombinedMergedUnits(ctx, units)
	if len(lookups) == 0 {
		slog.DebugContext(ctx, "no merged release pull request to finalize",
			slog.String("base", l.core.run.baseBranch),
			slog.String("label", l.core.cfg.Release.Labels.Pending),
		)

		return outcome, forge.ErrNoPR
	}

	errs := make([]error, 0)

	for _, lookup := range lookups {
		unitOutcome := &outcome.units[lookup.unitIndex]
		if lookup.err != nil {
			unitOutcome.err = lookup.err
			errs = append(errs, lookup.err)

			continue
		}

		releases, err := l.publisher.finalizeMergedPullRequest(ctx, lookup.pullRequest, lookup.unit)
		unitOutcome.releases = append(unitOutcome.releases, releases...)
		outcome.releases = append(outcome.releases, releases...)

		if err != nil {
			unitOutcome.err = err
			errs = append(errs, err)
		}
	}

	return outcome, errors.Join(errs...)
}

func (l *releaseUnitLifecycle) finalizeIndependent(
	ctx context.Context,
	units []releaseUnit,
) (releaseUnitBatchOutcome, error) {
	outcome := releaseUnitBatchOutcome{
		units: make([]releaseUnitOutcome, len(units)),
	}

	for index, unit := range units {
		outcome.units[index].unit = unit.ID
	}

	matched, errList := l.collectIndependentMergedUnits(ctx, units)

	for _, item := range matched {
		slog.DebugContext(ctx, "finalizing release unit",
			slog.String("unit", item.unit.ID),
		)

		releases, finalizeErr := l.publisher.finalizeMergedPullRequest(ctx, item.pullRequest, item.unit)
		outcome.releases = append(outcome.releases, releases...)
		unitOutcome := &outcome.units[item.unitIndex]
		unitOutcome.releases = append(unitOutcome.releases, releases...)

		if finalizeErr == nil {
			continue
		}

		unitErr := l.unitError(item.unit.ID, "finalization", finalizeErr)
		unitOutcome.err = errors.Join(unitOutcome.err, unitErr)
		errList = append(errList, unitErr)
	}

	return outcome, errors.Join(errList...)
}

func (l *releaseUnitLifecycle) pendingFinalizationTags(
	ctx context.Context,
	units []releaseUnit,
) ([]forge.TagRef, error) {
	var (
		tags []forge.TagRef
		err  error
	)

	if l.core.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
		tags, err = l.pendingIndependentFinalizationTags(ctx, units)
	} else {
		tags, err = l.pendingCombinedFinalizationTags(ctx, units)
	}

	if err != nil {
		return nil, err
	}

	return tags, nil
}

func (l *releaseUnitLifecycle) pendingCombinedFinalizationTags(
	ctx context.Context,
	units []releaseUnit,
) ([]forge.TagRef, error) {
	var tags []forge.TagRef

	errs := make([]error, 0)

	for _, lookup := range l.collectCombinedMergedUnits(ctx, units) {
		if lookup.err != nil {
			errs = append(errs, lookup.err)

			continue
		}

		unitTags, err := l.publisher.pendingTagRefsForPullRequest(lookup.pullRequest, lookup.unit)
		if err != nil {
			errs = append(errs, err)

			continue
		}

		tags = append(tags, unitTags...)
	}

	return tags, errors.Join(errs...)
}

func (l *releaseUnitLifecycle) pendingIndependentFinalizationTags(
	ctx context.Context,
	units []releaseUnit,
) ([]forge.TagRef, error) {
	matched, errList := l.collectIndependentMergedUnits(ctx, units)

	var tags []forge.TagRef

	for _, item := range matched {
		unitTags, tagErr := l.publisher.pendingTagRefsForPullRequest(item.pullRequest, item.unit)
		if tagErr != nil {
			errList = append(errList, l.unitError(item.unit.ID, "finalization", tagErr))

			continue
		}

		tags = append(tags, unitTags...)
	}

	return tags, errors.Join(errList...)
}

func unitReleaseBranches(units []releaseUnit) []string {
	branches := make([]string, 0, len(units))
	seenBranches := make(map[string]struct{}, len(units))

	for _, unit := range units {
		if _, seen := seenBranches[unit.ReleaseBranch]; seen {
			continue
		}

		seenBranches[unit.ReleaseBranch] = struct{}{}
		branches = append(branches, unit.ReleaseBranch)
	}

	return branches
}

func (l *releaseUnitLifecycle) unitError(unitID, phase string, err error) error {
	if l.core.cfg.Release.PullRequestMode != config.PullRequestModeIndependent {
		return err
	}

	return &unitError{unit: unitID, phase: phase, cause: err}
}

func matchReleaseUnit(
	pullRequest *forge.PullRequest,
	units []releaseUnit,
) (releaseUnit, int, error) {
	manifest, err := releaseManifestFromPullRequest(pullRequest)
	if err != nil {
		return releaseUnit{}, -1, err
	}

	unitID := strings.TrimSpace(manifest.Unit)
	if unitID == "" {
		unitID = combinedReleaseUnitID
	}

	branch := strings.TrimSpace(pullRequest.Branch)
	configuredIDs := make([]string, 0, len(units))

	for index, unit := range units {
		if unit.ID != unitID {
			configuredIDs = append(configuredIDs, unit.ID)

			continue
		}

		if unit.ReleaseBranch != branch {
			return releaseUnit{}, -1, manifestMismatchError(
				pullRequest, manifestFieldBranch, unit.ReleaseBranch, branch)
		}

		return unit, index, nil
	}

	return releaseUnit{}, -1, manifestMismatchError(
		pullRequest, manifestFieldUnit, strings.Join(configuredIDs, ", "), unitID)
}

func multiplePendingReleasePRError(pendingPRs []*forge.PullRequest) error {
	prReferences := make([]string, 0, len(pendingPRs))
	urls := make([]string, 0, len(pendingPRs))
	described := make([]string, 0, len(pendingPRs))

	for _, pendingPR := range pendingPRs {
		prReferences = append(prReferences, pullRequestReference(pendingPR))
		urls = append(urls, pendingPR.URL)
		described = append(described, fmt.Sprintf("%s %s", pullRequestReference(pendingPR), pendingPR.URL))
	}

	return &PendingReleaseError{
		References: prReferences,
		URLs:       urls,
		cause:      fmt.Errorf("%w: %s", ErrMultiplePendingReleasePRs, strings.Join(described, ", ")),
	}
}

func (l *releaseUnitLifecycle) createOrUpdate(
	ctx context.Context,
	unit releaseUnit,
	rendered *RenderedRelease,
) (releaseUnitOutcome, error) {
	outcome := releaseUnitOutcome{unit: unit.ID, plans: slices.Clone(unit.Plans), text: rendered}

	pendingPRs, err := l.findPendingPRs(ctx, unit)
	if err != nil {
		return outcome, err
	}

	if len(pendingPRs) > 1 {
		return outcome, multiplePendingReleasePRError(pendingPRs)
	}

	if len(pendingPRs) == 1 {
		return l.refreshExisting(ctx, pendingPRs[0], unit)
	}

	outcome.pullRequest, outcome.pushedSHA, err = l.createNew(
		ctx,
		unit.ReleaseBranch,
		rendered.PROptions,
		rendered.CommitSubject,
		outcome.plans,
	)

	return outcome, err
}

func (l *releaseUnitLifecycle) findPendingPRs(
	ctx context.Context,
	unit releaseUnit,
) ([]*forge.PullRequest, error) {
	r := l.core

	var expectedBranches []string
	if r.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
		expectedBranches = []string{unit.ReleaseBranch}
	}

	pullRequests, err := l.forge.FindOpenPendingReleasePRs(
		ctx,
		r.run.baseBranch,
		r.cfg.Release.Labels.Pending,
		expectedBranches...,
	)
	if err != nil {
		return nil, operationFailed("find open release pull requests", fmt.Errorf("find pending release PRs: %w", err))
	}

	return pullRequests, nil
}

func (l *releaseUnitLifecycle) refreshExisting(
	ctx context.Context,
	existing *forge.PullRequest,
	unit releaseUnit,
) (releaseUnitOutcome, error) {
	outcome := releaseUnitOutcome{unit: unit.ID, plans: slices.Clone(unit.Plans)}

	if l.core.cfg.Release.PullRequestMode == config.PullRequestModeIndependent {
		manifest, err := releaseManifestFromPullRequest(existing)
		if err != nil {
			return outcome, err
		}

		_, err = l.core.validateReleaseManifest(existing, manifest, unit)
		if err != nil {
			return outcome, err
		}
	}

	err := l.adoptUnlabeledReleasePR(ctx, existing)
	if err != nil {
		return outcome, err
	}

	outcome.plans, err = l.preserveExistingChangelogEdits(ctx, existing, unit.Plans)
	if err != nil {
		return outcome, err
	}

	rendered, err := l.render(ctx, outcome.plans, existing.Branch, unit.ID)
	if err != nil {
		return outcome, err
	}

	outcome.text = rendered
	outcome.pullRequest, outcome.pushedSHA, err = l.updateExisting(
		ctx,
		existing,
		existing.Branch,
		rendered.PROptions,
		rendered.CommitSubject,
		outcome.plans,
	)

	return outcome, err
}

func (l *releaseUnitLifecycle) render(
	ctx context.Context,
	plans []TargetPlan,
	releaseBranch string,
	unitID string,
) (*RenderedRelease, error) {
	rendered, err := l.text.render(plans, releaseBranch, l.forge.MaxPRBodyLength(), unitID)
	if err != nil {
		return nil, err
	}

	if rendered.NotesOmitted {
		slog.WarnContext(ctx, "omitted release notes from pull request body to fit provider limit",
			slog.Int("limit", rendered.bodyLimit),
			slog.Int("body_length", utf8.RuneCountInString(rendered.PROptions.Body)),
		)
	}

	return rendered, nil
}

func (l *releaseUnitLifecycle) adoptUnlabeledReleasePR(ctx context.Context, existing *forge.PullRequest) error {
	if !existing.NeedsPendingLabel {
		return nil
	}

	err := l.forge.EnsureReleasePROpen(ctx, existing.Number)
	if err != nil {
		return operationFailed("adopt unlabeled release pull request", fmt.Errorf("adopt unlabeled release PR: %w", err))
	}

	slog.InfoContext(ctx, "adopting unlabeled pull request", slog.String("url", existing.URL))

	if len(l.core.cfg.Release.Reviewers) > 0 {
		err = l.forge.RequestReleasePRReviewers(ctx, existing.Number, l.core.cfg.Release.Reviewers)

		switch {
		case errors.Is(err, forge.ErrReviewerNotApplied):
			slog.WarnContext(ctx, "adopting unlabeled pull request without all configured reviewers",
				slog.String("url", existing.URL),
				slog.Any("reviewers", l.core.cfg.Release.Reviewers),
			)
		case err != nil:
			return operationFailed("request release reviewers",
				fmt.Errorf("request reviewers for unlabeled release PR: %w", err))
		}
	}

	err = l.labels.opened(ctx, existing.Number)
	if err != nil {
		return err
	}

	existing.NeedsPendingLabel = false

	return nil
}

func (l *releaseUnitLifecycle) preserveExistingChangelogEdits(
	ctx context.Context,
	existing *forge.PullRequest,
	plans []TargetPlan,
) ([]TargetPlan, error) {
	plans = slices.Clone(plans)
	r := l.core
	previousTags := make(map[string]string)
	previousChangelogFiles := make(map[string]string)

	manifest, hasManifest, err := releaseManifestFromBody(existing.Body)
	if err != nil {
		return plans, invalidManifestError(existing, fmt.Errorf("parse existing release PR manifest: %w", err))
	}

	if hasManifest {
		for _, targetManifest := range manifest.Targets {
			previousTags[targetManifest.ID] = targetManifest.Tag
			previousChangelogFiles[targetManifest.ID] = targetManifest.ChangelogFile
		}
	}

	for idx := range plans {
		plan := plans[idx]

		target, exists := r.targets[plan.ID]
		if !exists {
			return plans, unknownTargetError(plan.ID, "")
		}

		changelogFile := target.Changelog.File
		if previous := strings.TrimSpace(previousChangelogFiles[plan.ID]); previous != "" {
			changelogFile = previous
		}

		edits, found, err := l.preserveTargetChangelogEdits(
			ctx,
			existing.Branch,
			changelogFile,
			previousTags[plan.ID],
			plan,
		)
		if err != nil {
			return plans, err
		}

		if found {
			plans[idx].Entry = edits.Entry
			plans[idx].PREntry = edits.PREntry
		}
	}

	return plans, nil
}

type changelogEdits struct {
	Entry   changelog.Entry
	PREntry changelog.Entry
}

func (l *releaseUnitLifecycle) preserveTargetChangelogEdits(
	ctx context.Context,
	branch, changelogFile, previousTag string,
	plan TargetPlan,
) (changelogEdits, bool, error) {
	existingChangelog, err := l.releaseBranchChangelog(ctx, branch, changelogFile)
	if err != nil {
		if errors.Is(err, forge.ErrFileNotFound) || errors.Is(err, forge.ErrFileSymlink) {
			return changelogEdits{}, false, nil
		}

		return changelogEdits{}, false, err
	}

	existingEntry, found, err := changelogEntryForRefresh(existingChangelog, plan.NextTag, previousTag, plan.previousRef)
	if err != nil {
		return changelogEdits{}, false, err
	}

	if !found {
		return changelogEdits{}, false, nil
	}

	foreign := changelog.ParseEntry(existingEntry)

	return changelogEdits{
		Entry:   changelog.Merge(plan.Entry, foreign),
		PREntry: changelog.Merge(plan.PREntry, foreign),
	}, true, nil
}

func (l *releaseUnitLifecycle) releaseBranchChangelog(ctx context.Context, branch, path string) (string, error) {
	return l.changelogs.get(branch, path, func() (string, error) {
		content, err := l.forge.GetFile(ctx, branch, path)
		if err != nil {
			return "", operationFailed("read release branch changelog",
				fmt.Errorf("get release branch changelog file %s: %w", path, err))
		}

		return content, nil
	})
}

func changelogEntryForRefresh(changelogBody, nextTag, previousTag, releasedRef string) (string, bool, error) {
	entry, err := changelog.EntryByTag(changelogBody, nextTag)
	if err == nil {
		return entry, true, nil
	}

	if !errors.Is(err, changelog.ErrEntryNotFound) {
		return "", false, fmt.Errorf("read changelog entry for %s: %w", nextTag, err)
	}

	previousTag = strings.TrimSpace(previousTag)
	if previousTag == "" || previousTag == nextTag || previousTag == strings.TrimSpace(releasedRef) {
		return "", false, nil
	}

	entry, err = changelog.EntryByTag(changelogBody, previousTag)
	if err == nil {
		return entry, true, nil
	}

	if errors.Is(err, changelog.ErrEntryNotFound) {
		return "", false, nil
	}

	return "", false, fmt.Errorf("read changelog entry for %s: %w", previousTag, err)
}

func (l *releaseUnitLifecycle) autoMerge(
	ctx context.Context,
	pullRequest *forge.PullRequest,
	pushedSHA string,
	plans []TargetPlan,
	releaseNames map[string]string,
) ([]FinalizedRelease, error) {
	r := l.core

	if !r.run.autoMerge.enabled || pullRequest == nil {
		return nil, nil
	}

	mergeOptions := forge.MergeReleasePROptions{
		BaseBranch:      r.run.baseBranch,
		Method:          forge.MergeMethod(r.run.autoMerge.method),
		ReleaseBranch:   pullRequest.Branch,
		ExpectedHeadSHA: pushedSHA,
	}

	if r.run.autoMerge.mode == config.AutoMergeModeProvider {
		err := l.forge.EnsureAutoMerge(ctx, pullRequest.Number, mergeOptions)
		if err != nil {
			return nil, operationFailed("schedule release pull request auto-merge",
				fmt.Errorf("schedule release PR #%d %s: %w", pullRequest.Number, pullRequest.URL, err))
		}

		slog.InfoContext(ctx, "provider accepted pull request auto-merge",
			slog.Int("number", pullRequest.Number), slog.String("url", pullRequest.URL))

		return nil, nil
	}

	err := l.publisher.preflightReleasePRTagging(ctx)
	if err != nil {
		return nil, err
	}

	mergeSHA, err := l.forge.MergeReleasePR(ctx, pullRequest.Number, mergeOptions)
	if err != nil {
		return nil, operationFailed("merge release pull request", fmt.Errorf("merge release PR: %w", err))
	}

	slog.InfoContext(ctx, "merged release pull request", slog.String("url", pullRequest.URL))

	releases, err := l.publisher.ensureReleasesForPlans(ctx, plans, releaseNames, strings.TrimSpace(mergeSHA))
	if err != nil {
		return releases, err
	}

	err = l.publisher.markReleasePRTagged(ctx, pullRequest)
	if err != nil {
		return releases, err
	}

	return releases, nil
}

func (l *releaseUnitLifecycle) updateExisting(
	ctx context.Context,
	existing *forge.PullRequest,
	releaseBranch string,
	prOpts forge.ReleasePROptions,
	commitSubject string,
	plans []TargetPlan,
) (*forge.PullRequest, string, error) {
	err := l.forge.EnsureReleasePROpen(ctx, existing.Number)
	if err != nil {
		return nil, "", operationFailed("update release pull request", fmt.Errorf("update release PR: %w", err))
	}

	pushedSHA, err := l.branchUpdater.updateFiles(ctx, releaseBranch, plans, commitSubject)
	if err != nil {
		return nil, "", err
	}

	err = l.forge.UpdateReleasePR(ctx, existing.Number, pushedSHA, prOpts)
	if err != nil {
		return nil, "", operationFailed("update release pull request", fmt.Errorf("update release PR: %w", err))
	}

	existing.Title = prOpts.Title
	existing.Body = prOpts.Body

	slog.InfoContext(ctx, "updated release pull request",
		slog.String("url", existing.URL),
		slog.String("title", prOpts.Title),
	)

	return existing, pushedSHA, nil
}

func (l *releaseUnitLifecycle) createNew(
	ctx context.Context,
	releaseBranch string,
	prOpts forge.ReleasePROptions,
	commitSubject string,
	plans []TargetPlan,
) (*forge.PullRequest, string, error) {
	pushedSHA, err := l.branchUpdater.updateFiles(ctx, releaseBranch, plans, commitSubject)
	if err != nil {
		return nil, "", err
	}

	pr, err := l.forge.CreateReleasePR(ctx, prOpts)
	if err != nil {
		return nil, "", operationFailed("create release pull request", fmt.Errorf("create release PR: %w", err))
	}

	err = l.labels.opened(ctx, pr.Number)
	if err != nil {
		return nil, "", err
	}

	slog.InfoContext(ctx, "created release pull request",
		slog.String("url", pr.URL),
		slog.String("title", prOpts.Title),
	)

	return pr, pushedSHA, nil
}
