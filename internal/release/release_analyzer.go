package release

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/monkescience/yeet/internal/commit"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/history"
)

type releaseAnalyzer struct {
	core             *releaseCore
	history          versionHistoryProvider
	bumpMapping      commit.BumpMapping
	parseCache       map[string][]parsedCommit
	parsedForTarget  map[targetCommit]struct{}
	overrideTypes    map[string]struct{}
	releaseAsTargets map[string]struct{}
}

type targetCommit struct {
	target string
	hash   string
}

func newReleaseAnalyzer(core *releaseCore, history versionHistoryProvider) *releaseAnalyzer {
	return &releaseAnalyzer{
		core:             core,
		history:          history,
		bumpMapping:      core.cfg.BumpTypes.ToBumpMapping(),
		parseCache:       make(map[string][]parsedCommit),
		parsedForTarget:  make(map[targetCommit]struct{}),
		overrideTypes:    knownCommitTypes(core.cfg),
		releaseAsTargets: make(map[string]struct{}),
	}
}

func analyze(
	ctx context.Context,
	core *releaseCore,
	source releaseSource,
	selection releaseSelection,
	extraTags []forge.TagRef,
) ([]TargetPlan, error) {
	a := newReleaseAnalyzer(core, source)

	scan, err := a.scanHistory(ctx, selection, extraTags)
	if err != nil {
		return nil, err
	}

	pathPlans, err := a.planPathTargets(ctx, scan, selection.pathTargetsToAnalyze)
	if err != nil {
		return nil, err
	}

	derivedPlans, err := a.planDerivedTargets(ctx, scan, selection.selectedTargets, pathPlans)
	if err != nil {
		return nil, err
	}

	plans := make([]TargetPlan, 0, len(pathPlans)+len(derivedPlans))
	plans = append(plans, orderedPlans(filterPlansByID(pathPlans, selection.pathTargetIDsToEmit))...)
	plans = append(plans, orderedPlans(derivedPlans)...)

	err = a.rejectTagCollisions(scan, plans)
	if err != nil {
		return nil, err
	}

	return plans, nil
}

func (a *releaseAnalyzer) scanHistory(
	ctx context.Context,
	selection releaseSelection,
	extraTags []forge.TagRef,
) (*historyScan, error) {
	remoteTags, err := a.history.ListTags(ctx)
	if err != nil {
		return nil, operationFailed("list tags", fmt.Errorf("list tags: %w", err))
	}

	targets := a.sharedHistoryTargets(selection)
	tags, tagCommits := indexTagRefs(slices.Concat(remoteTags, extraTags))

	scan := &historyScan{
		tags:         tags,
		tagCommits:   tagCommits,
		extraTags:    extraTags,
		includePaths: needsPathFiltering(targets),
		reachable:    make(map[string]bool),
		commits:      make(map[string][]history.CommitEntry),
	}

	err = a.buildSharedHistoryIndex(ctx, scan, targets)
	if err != nil {
		return nil, err
	}

	return scan, nil
}

func indexTagRefs(refs []forge.TagRef) ([]string, map[string]string) {
	tags := make([]string, 0, len(refs))
	commits := make(map[string]string, len(refs))

	for _, ref := range refs {
		name := strings.TrimSpace(ref.Name)
		if name == "" {
			continue
		}

		if _, exists := commits[name]; exists {
			continue
		}

		tags = append(tags, name)
		commits[name] = strings.TrimSpace(ref.CommitSHA)
	}

	return tags, commits
}

func publishedTagRefs(releases []FinalizedRelease) []forge.TagRef {
	refs := make([]forge.TagRef, 0, len(releases))

	for _, release := range releases {
		if release.Release == nil {
			continue
		}

		refs = append(refs, forge.TagRef{Name: release.Release.TagName, CommitSHA: release.CommitSHA})
	}

	return refs
}
