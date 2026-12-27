package provider_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/provider"
)

const (
	gitHubReleaseCommitSHA = "6865616473686131323300000000000000000000"
	gitHubBaseCommitSHA    = "6261736572656673686100000000000000000000"
)

func newGitHubContractProvider(
	t *testing.T,
	server *httptest.Server,
	options ...provider.MergePollingOption,
) forge.Provider {
	t.Helper()

	client := newGitHubTestClient(t, server)

	return provider.NewGitHub(slog.New(slog.DiscardHandler), client, "o", "r", options...)
}

func newGitHubContractHandler(t *testing.T, scenario providerContractScenario) http.Handler {
	t.Helper()

	var reviewersRequested atomic.Bool

	var mergeAccepted atomic.Bool

	var tagPages atomic.Int32

	if scenario == providerContractCreateReleasePRReviewers {
		t.Cleanup(func() {
			testastic.True(t, reviewersRequested.Load())
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch scenario {
		case providerContractListTags:
			handleGitHubListTagsContract(t, w, r)
		case providerContractListTagsPaged:
			handleGitHubListTagsPagedContract(t, w, r)
		case providerContractBranchHead:
			handleGitHubBranchHeadContract(t, w, r)
		case providerContractBranchHeadMissing:
			handleGitHubBranchHeadMissingContract(t, w, r)
		case providerContractAncestor:
			handleGitHubCompareContract(t, w, r, http.StatusOK, "contracts/github/is_ancestor/compare_ahead.json")
		case providerContractNotAncestor:
			handleGitHubCompareContract(t, w, r, http.StatusOK, "contracts/github/is_ancestor/compare_diverged.json")
		case providerContractAncestorUnknownCommit:
			handleGitHubCompareContract(t, w, r, http.StatusNotFound, "contracts/github/_shared/not_found.json")
		case providerContractGetReleaseByTag:
			handleGitHubGetReleaseByTagContract(t, w, r)
		case providerContractCreateReleasePR:
			handleGitHubCreateReleasePRContract(t, w, r)
		case providerContractCreateReleasePRReviewers:
			handleGitHubCreateReleasePRReviewersContract(t, w, r, &reviewersRequested)
		case providerContractUnknownReviewer:
			handleGitHubUnknownReviewerContract(t, w, r)
		case providerContractUpdateReleasePR:
			handleGitHubUpdateReleasePRContract(t, w, r)
		case providerContractFindOpenPRs:
			handleGitHubFindOpenPRsContract(t, w, r)
		case providerContractFindOpenPRsForBase:
			handleGitHubFindOpenPRsForBaseContract(t, w, r)
		case providerContractFindOpenPRsUnlabeled:
			handleGitHubFindOpenPRsFixtureContract(t, w, r, "find_open_prs_unlabeled")
		case providerContractFindOpenPRsAdoptable:
			handleGitHubFindOpenPRsFixtureContract(t, w, r, "find_open_prs_adoptable")
		case providerContractFindMergedPR:
			handleGitHubFindMergedPRFixtureContract(t, w, r, "find_merged_pr")
		case providerContractFindMergedPRAdoptable:
			handleGitHubFindMergedPRFixtureContract(t, w, r, "find_merged_pr_adoptable")
		case providerContractFindMergedPRSupersededUnlabeled:
			handleGitHubFindMergedPRFixtureContract(t, w, r, "find_merged_pr_superseded_unlabeled")
		case providerContractFindMergedPRTagged:
			handleGitHubFindMergedPRFixtureContract(t, w, r, "find_merged_pr_tagged")
		case providerContractMergeReleasePR:
			handleGitHubMergeReleasePRContract(t, w, r)
		case providerContractAsyncMergeReleasePR:
			handleGitHubAsyncMergeReleasePRContract(t, w, r, &mergeAccepted)
		case providerContractCreateRelease:
			handleGitHubCreateReleaseContract(t, w, r)
		case providerContractGetFile:
			handleGitHubGetFileContract(t, w, r)
		case providerContractUpdateFiles:
			handleGitHubUpdateFilesContract(t, w, r)
		case providerContractMissingFile:
			handleGitHubMissingFileContract(t, w, r)
		case providerContractMissingRelease:
			handleGitHubMissingReleaseContract(t, w, r)
		case providerContractMissingPR:
			handleGitHubMissingPRContract(t, w, r)
		case providerContractBlockedMerge:
			handleGitHubBlockedMergeContract(t, w, r)
		case providerContractUnsupportedMerge:
			handleGitHubUnsupportedMergeContract(t, w, r)
		case providerContractTagPaginationLimit:
			handleGitHubTagPaginationLimitContract(t, w, r, &tagPages)
		case providerContractMergeUntrustedSource:
			handleGitHubMergeUntrustedSourceContract(t, w, r)
		case providerContractMergeConflictedRefused:
			handleGitHubMergeConflictedRefusedContract(t, w, r)
		default:
			failProviderContractHandler(t, fmt.Sprintf("unhandled GitHub contract scenario: %s", scenario))
		}
	})
}

func handleGitHubListTagsContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/tags" {
		writeJSONFixture(t, w, "contracts/github/list_tags/tags.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubListTagsPagedContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method != http.MethodGet || r.URL.Path != "/repos/o/r/tags" {
		fatalUnexpectedProviderRequest(t, "GitHub", r)

		return
	}

	if r.URL.Query().Get("page") == "2" {
		writeJSONFixture(t, w, "contracts/github/list_tags/page_two.json")

		return
	}

	w.Header().Set("Link", fmt.Sprintf(`<http://%s/repos/o/r/tags?per_page=100&page=2>; rel="next"`, r.Host))
	writeJSONFixture(t, w, "contracts/github/list_tags/tags.json")
}

func handleGitHubBranchHeadContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/commits/heads/"+providerContractBaseBranch {
		writeJSONFixture(t, w, "contracts/github/branch_head/commit.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubBranchHeadMissingContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/commits/heads/missing-branch" {
		w.WriteHeader(http.StatusNotFound)
		writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubCompareContract(t *testing.T, w http.ResponseWriter, r *http.Request, status int, fixture string) {
	t.Helper()

	if r.Method == http.MethodGet &&
		r.URL.Path == "/repos/o/r/compare/"+providerContractTagCommitSHA+"..."+providerContractHeadSHA {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		writeJSONFixture(t, w, fixture)

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubGetReleaseByTagContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/releases/tags/"+providerContractTag:
		writeJSONFixture(t, w, "contracts/github/get_release_by_tag/release.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/commits/tags/"+providerContractTag:
		writeJSON(t, w, map[string]any{"sha": providerContractTagCommitSHA})
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubCreateReleasePRContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method != http.MethodPost || r.URL.Path != "/repos/o/r/pulls" {
		fatalUnexpectedProviderRequest(t, "GitHub", r)

		return
	}

	var request struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Head  string `json:"head"`
		Base  string `json:"base"`
	}
	decodeJSONRequest(t, r, &request)
	testastic.Equal(t, providerContractReleaseTitle, request.Title)
	testastic.Equal(t, providerContractReleaseBody, request.Body)
	testastic.Equal(t, providerContractReleaseBranch, request.Head)
	testastic.Equal(t, providerContractBaseBranch, request.Base)

	writeJSONFixture(t, w, "contracts/github/create_release_pr/response.json")
}

func handleGitHubCreateReleasePRReviewersContract(
	t *testing.T,
	w http.ResponseWriter,
	r *http.Request,
	reviewersRequested *atomic.Bool,
) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/o/r/collaborators/"):
		login := strings.TrimPrefix(r.URL.Path, "/repos/o/r/collaborators/")
		testastic.SliceContains(
			t,
			[]string{providerContractReviewerAlice, providerContractReviewerBob},
			login,
		)

		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls":
		writeJSONFixture(t, w, "contracts/github/create_release_pr/response.json")
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls/42/requested_reviewers":
		var request struct {
			Reviewers []string `json:"reviewers"`
		}
		decodeJSONRequest(t, r, &request)
		testastic.SliceEqual(
			t,
			[]string{providerContractReviewerAlice, providerContractReviewerBob},
			request.Reviewers,
		)
		reviewersRequested.Store(true)
		writeJSONFixture(t, w, "contracts/github/create_release_pr/response.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubUnknownReviewerContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/collaborators/"+providerContractUnknownReviewerName:
		w.WriteHeader(http.StatusNotFound)
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func TestGitHubFailsWhenReviewerRequestIsRejectedAfterCreate(t *testing.T) {
	t.Parallel()

	// given: a GitHub server where pre-validation passes but the reviewer
	// request itself is rejected after the PR exists
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/collaborators/"+providerContractReviewerAlice:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls":
			writeJSONFixture(t, w, "contracts/github/create_release_pr/response.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls/42/requested_reviewers":
			w.WriteHeader(http.StatusUnprocessableEntity)
			writeJSONFixture(t, w, "contracts/github/unknown_reviewer/error.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: creating a release PR with a reviewer GitHub ends up rejecting
	_, err := p.CreateReleasePR(context.Background(), forge.ReleasePROptions{
		Title:         providerContractReleaseTitle,
		Body:          providerContractReleaseBody,
		BaseBranch:    providerContractBaseBranch,
		ReleaseBranch: providerContractReleaseBranch,
		Reviewers:     []string{providerContractReviewerAlice},
	})

	// then: the run fails naming the reviewer
	testastic.Error(t, err)
	testastic.Equal(
		t,
		"request reviewers [alice] for pull request #42: POST "+server.URL+
			"/repos/o/r/pulls/42/requested_reviewers: 422 Reviews may only be requested from collaborators. []",
		err.Error(),
	)
}

func TestGitHubMatchesThePendingLabelCaseInsensitively(t *testing.T) {
	t.Parallel()

	// given: an open release PR labelled in a different case than the configured
	// pending label
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/repos/o/r/pulls" {
			fatalUnexpectedProviderRequest(t, "GitHub", r)

			return
		}

		assertJSONRequest(t, r, "contracts/github/find_open_prs_case_insensitive/request.json")
		writeJSONFixture(t, w, "contracts/github/find_open_prs_case_insensitive/prs.json")
	}))

	p := newGitHubContractProvider(t, server)

	// when: finding open pending release PRs
	prs, err := p.FindOpenPendingReleasePRs(context.Background(), providerContractBaseBranch, providerContractPendingLabel)

	// then: the case variant is accepted as the configured pending label
	testastic.NoError(t, err)
	testastic.Equal(t, 1, len(prs))
	testastic.False(t, prs[0].NeedsPendingLabel)
}

func handleGitHubUpdateReleasePRContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42" {
		writeJSON(t, w, map[string]any{"number": 42, "state": "open", "merged": false})

		return
	}

	if r.Method != http.MethodPatch || r.URL.Path != "/repos/o/r/pulls/42" {
		fatalUnexpectedProviderRequest(t, "GitHub", r)

		return
	}

	var request struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	decodeJSONRequest(t, r, &request)
	testastic.Equal(t, providerContractReleaseTitle, request.Title)
	testastic.Equal(t, "updated release body", request.Body)

	writeJSONFixture(t, w, "contracts/github/update_release_pr/response.json")
}

func handleGitHubFindOpenPRsContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls" {
		testastic.Equal(t, "open", r.URL.Query().Get("state"))
		testastic.Equal(t, providerContractBaseBranch, r.URL.Query().Get("base"))
		testastic.Equal(t, "o:"+providerContractPendingBranch, r.URL.Query().Get("head"))
		writeJSONFixture(t, w, "contracts/github/find_open_prs/prs.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubFindOpenPRsForBaseContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls" {
		testastic.Equal(t, providerContractBaseBranch, r.URL.Query().Get("base"))
		testastic.Equal(t, "", r.URL.Query().Get("head"))
		writeJSONFixture(t, w, "contracts/github/find_open_prs/prs.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubFindOpenPRsFixtureContract(
	t *testing.T,
	w http.ResponseWriter,
	r *http.Request,
	dir string,
) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls" {
		testastic.Equal(t, "o:"+providerContractPendingBranch, r.URL.Query().Get("head"))
		writeJSONFixture(t, w, "contracts/github/"+dir+"/prs.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubFindMergedPRFixtureContract(t *testing.T, w http.ResponseWriter, r *http.Request, dir string) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls":
		testastic.Equal(t, "closed", r.URL.Query().Get("state"))
		testastic.Equal(t, providerContractBaseBranch, r.URL.Query().Get("base"))
		testastic.Equal(t, "o:"+providerContractPendingBranch, r.URL.Query().Get("head"))
		testastic.Equal(t, "100", r.URL.Query().Get("per_page"))
		writeJSONFixture(t, w, "contracts/github/"+dir+"/prs.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
		writeJSONFixture(t, w, "contracts/github/find_merged_pr/pr.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func TestGitHubFindMergedReleasePRUsesOneListAndOneDetailRequest(t *testing.T) {
	t.Parallel()

	// given: two trusted merged candidates ordered differently by merge time
	var (
		listRequests   atomic.Int32
		detailRequests atomic.Int32
	)

	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls":
			listRequests.Add(1)
			writeJSONFixture(t, w, "contracts/github/find_merged_pr/prs.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
			detailRequests.Add(1)
			writeJSONFixture(t, w, "contracts/github/find_merged_pr/pr.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: finding the merged release pull request
	pr, err := p.FindMergedReleasePR(
		context.Background(),
		providerContractBaseBranch,
		providerContractPendingLabel,
	)

	// then: the most recently merged candidate is fetched once after one list page
	testastic.NoError(t, err)
	testastic.Equal(t, 42, pr.Number)
	testastic.Equal(t, int32(1), listRequests.Load())
	testastic.Equal(t, int32(1), detailRequests.Load())
}

func TestGitHubFindMergedReleasePRRereadsUndatedCandidates(t *testing.T) {
	t.Parallel()

	t.Run("drops a candidate the re-read reports as never merged", func(t *testing.T) {
		t.Parallel()

		// given: an undated candidate the re-read reports unmerged, competing with a dated one
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls":
				writeJSONFixture(t, w, "contracts/github/find_merged_pr_undated_candidate/prs.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/41":
				writeJSONFixture(t, w, "contracts/github/find_merged_pr_undated_candidate/pr_41_unmerged.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
				writeJSONFixture(t, w, "contracts/github/find_merged_pr/pr.json")
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: finding the merged release pull request
		pr, err := p.FindMergedReleasePR(
			context.Background(),
			providerContractBaseBranch,
			providerContractPendingLabel,
		)

		// then: the dated candidate wins without the unmerged one competing
		testastic.NoError(t, err)
		testastic.Equal(t, 42, pr.Number)
	})

	t.Run("names the pull request whose re-read failed", func(t *testing.T) {
		t.Parallel()

		// given: a re-read of the undated candidate that fails
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls":
				writeJSONFixture(t, w, "contracts/github/find_merged_pr_undated_candidate/prs.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/41":
				w.WriteHeader(http.StatusInternalServerError)
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: finding the merged release pull request
		_, err := p.FindMergedReleasePR(
			context.Background(),
			providerContractBaseBranch,
			providerContractPendingLabel,
		)

		// then: the failure carries the candidate it belongs to
		testastic.ErrorContains(t, err, "get pull request #41")
	})

	t.Run("reports a withheld merge time before re-reading another candidate", func(t *testing.T) {
		t.Parallel()

		// given: two undated candidates and a dated one, where the first re-read
		// stays undated and the second would fail
		var rereads []string

		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls":
				writeJSONFixture(t, w, "contracts/github/find_merged_pr_undated_candidate/prs_with_later_failure.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/41":
				rereads = append(rereads, "41")

				writeJSONFixture(t, w, "contracts/github/find_merged_pr_undated_candidate/pr_41_merged_undated.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
				rereads = append(rereads, "42")

				w.WriteHeader(http.StatusInternalServerError)
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: finding the merged release pull request
		_, err := p.FindMergedReleasePR(
			context.Background(),
			providerContractBaseBranch,
			providerContractPendingLabel,
		)

		// then: the missing completion time is not masked by the later fetch failure
		testastic.ErrorContains(
			t,
			err,
			"merged release PR completion time is unavailable: pull request #41",
		)
		testastic.SliceEqual(t, []string{"41"}, rereads)
	})
}

func newGitHubContractLabelHandler(
	t *testing.T,
	store *providerContractLabelStore,
	registry providerContractLabelRegistry,
) http.Handler {
	t.Helper()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
			name := decodedPathTail(t, r)
			if status, answered := registry.status(name); answered {
				w.WriteHeader(status)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

				return
			}

			writeJSON(t, w, map[string]any{"name": name})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
			var names []string
			decodeJSONRequest(t, r, &names)
			store.attach(names...)
			writeJSON(t, w, []map[string]any{{"name": names[0]}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
			store.detach(decodedPathTail(t, r))
			w.WriteHeader(http.StatusNoContent)
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	})
}

func TestGitHubCachesSuccessfulLabelDefinitionsAcrossReleasePhases(t *testing.T) {
	t.Parallel()

	// given: a GitHub label registry containing every managed label
	lookups := make(map[string]int)

	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
			name := decodedPathTail(t, r)
			lookups[strings.ToLower(name)]++
			writeJSON(t, w, map[string]any{"name": name})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
			writeJSON(t, w, []map[string]any{})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
			w.WriteHeader(http.StatusOK)
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)
	labels := providerContractManagedLabels()

	// when: validation, pending application, preflight, and tagged application share one provider
	err := p.SetReleasePRLabels(context.Background(), 42, labels, forge.ReleasePRPhasePending)
	testastic.NoError(t, err)
	err = p.PreflightReleasePRTagging(context.Background(), labels.Tagged)
	testastic.NoError(t, err)
	err = p.SetReleasePRLabels(context.Background(), 42, labels, forge.ReleasePRPhaseTagged)
	testastic.NoError(t, err)

	// then: each distinct successful definition is fetched once
	testastic.Len(t, lookups, 5)

	for _, count := range lookups {
		testastic.Equal(t, 1, count)
	}
}

func TestGitHubEscapesLabelNamesInLabelPaths(t *testing.T) {
	t.Parallel()

	// given: a GitHub server that routes a label name as one path segment and
	// knows every managed label, including names with reserved URL characters
	var (
		lookups  []string
		attached []string
		removed  []string
	)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/o/r/labels/{name}", func(w http.ResponseWriter, r *http.Request) {
		lookups = append(lookups, r.PathValue("name"))
		writeJSON(t, w, map[string]any{"name": r.PathValue("name")})
	})
	mux.HandleFunc("POST /repos/o/r/issues/42/labels", func(w http.ResponseWriter, r *http.Request) {
		decodeJSONRequest(t, r, &attached)
		writeJSON(t, w, []map[string]any{})
	})
	mux.HandleFunc("DELETE /repos/o/r/issues/42/labels/{name}", func(w http.ResponseWriter, r *http.Request) {
		removed = append(removed, r.PathValue("name"))

		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(_ http.ResponseWriter, r *http.Request) {
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	})

	server := httptest.NewTestServer(t, mux)
	p := newGitHubContractProvider(t, server)
	labels := forge.ReleasePRLabels{
		Pending: "release/pending",
		Tagged:  "release/tagged",
		Extra:   []string{"kind/release", "ship?#100%"},
	}

	// when: PR 42 is put in the pending phase
	err := p.SetReleasePRLabels(context.Background(), 42, labels, forge.ReleasePRPhasePending)

	// then: every label is found by its full name and none is recreated
	testastic.NoError(t, err)
	testastic.SliceEqual(t, []string{"kind/release", "ship?#100%", "release/pending", "release/tagged"}, lookups)
	testastic.SliceEqual(t, []string{"release/pending", "kind/release", "ship?#100%"}, attached)
	testastic.SliceEqual(t, []string{"release/tagged"}, removed)

	// when: PR 42 is moved to the tagged phase
	removed = nil
	err = p.SetReleasePRLabels(context.Background(), 42, labels, forge.ReleasePRPhaseTagged)

	// then: the pending label is removed by its full name
	testastic.NoError(t, err)
	testastic.SliceEqual(t, []string{"release/tagged"}, attached)
	testastic.SliceEqual(t, []string{"release/pending"}, removed)
}

func handleGitHubMergeReleasePRContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
		writeJSONFixture(t, w, "contracts/github/merge_release_pr/pr.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r":
		writeJSONFixture(t, w, "contracts/github/merge_release_pr/repo.json")
	case r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/pulls/42/merge":
		var request struct {
			MergeMethod string `json:"merge_method"`
			SHA         string `json:"sha"`
		}
		decodeJSONRequest(t, r, &request)
		testastic.Equal(t, string(forge.MergeMethodSquash), request.MergeMethod)
		testastic.Equal(t, providerContractHeadSHA, request.SHA)
		writeJSONFixture(t, w, "contracts/github/merge_release_pr/result.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubAsyncMergeReleasePRContract(
	t *testing.T,
	w http.ResponseWriter,
	r *http.Request,
	mergeAccepted *atomic.Bool,
) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
		if mergeAccepted.Load() {
			writeJSON(t, w, map[string]any{
				"number":           42,
				"state":            "closed",
				"merged":           true,
				"merge_commit_sha": providerContractMergeSHA,
				"head": map[string]any{
					"ref":  providerContractPendingBranch,
					"sha":  providerContractHeadSHA,
					"repo": map[string]any{"full_name": "o/r"},
				},
				"base": map[string]any{"ref": providerContractBaseBranch},
			})

			return
		}

		writeJSONFixture(t, w, "contracts/github/merge_release_pr/pr.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r":
		writeJSONFixture(t, w, "contracts/github/merge_release_pr/repo.json")
	case r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/pulls/42/merge":
		mergeAccepted.Store(true)
		writeJSON(t, w, map[string]any{"merged": true, "sha": ""})
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubCreateReleaseContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/tags/"+providerContractTag:
		w.WriteHeader(http.StatusNotFound)
		writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		writeJSONFixture(t, w, "contracts/github/create_release/user.json")
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/tags":
		var request struct {
			Tag     string `json:"tag"`
			Message string `json:"message"`
			Object  string `json:"object"`
			Type    string `json:"type"`
		}
		decodeJSONRequest(t, r, &request)
		testastic.Equal(t, providerContractTag, request.Tag)
		testastic.Equal(t, "release notes", request.Message)
		testastic.Equal(t, providerContractHeadSHA, request.Object)
		testastic.Equal(t, "commit", request.Type)
		writeJSONFixture(t, w, "contracts/github/create_release/tag_object.json")
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
		var request struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		}
		decodeJSONRequest(t, r, &request)
		testastic.Equal(t, "refs/tags/"+providerContractTag, request.Ref)
		writeJSONFixture(t, w, "contracts/github/create_release/tag_ref.json")
	case isGitHubCreateReleaseRequest(r):
		var request struct {
			TagName         string `json:"tag_name"`
			TargetCommitish string `json:"target_commitish"`
			Name            string `json:"name"`
			Body            string `json:"body"`
			Prerelease      bool   `json:"prerelease"`
		}
		decodeJSONRequest(t, r, &request)
		testastic.Equal(t, providerContractTag, request.TagName)
		testastic.Equal(t, providerContractHeadSHA, request.TargetCommitish)
		testastic.Equal(t, providerContractTag, request.Name)
		testastic.Equal(t, "release notes", request.Body)
		testastic.True(t, request.Prerelease)
		writeJSONFixture(t, w, "contracts/github/create_release/release.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func TestGitHubConcurrentTagCreationValidatesCommit(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name       string
		commitSHA  string
		wantErr    bool
		wantCreate int32
	}{
		{name: "accepts same commit", commitSHA: providerContractHeadSHA, wantCreate: 1},
		{name: "rejects conflicting commit", commitSHA: providerContractTagCommitSHA, wantErr: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given: another actor creates the tag ref after the initial lookup
			var (
				tagLookups     atomic.Int32
				releaseCreates atomic.Int32
			)

			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/tags/"+providerContractTag:
					w.WriteHeader(http.StatusNotFound)
					writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
				case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/commits/tags/"+providerContractTag:
					tagLookups.Add(1)
					writeJSON(t, w, map[string]any{"sha": testCase.commitSHA})
				case r.Method == http.MethodGet && r.URL.Path == "/user":
					writeJSONFixture(t, w, "contracts/github/create_release/user.json")
				case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/tags":
					writeJSONFixture(t, w, "contracts/github/create_release/tag_object.json")
				case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
					w.WriteHeader(http.StatusUnprocessableEntity)
					writeJSON(t, w, map[string]any{"message": "Reference already exists"})
				case isGitHubCreateReleaseRequest(r):
					releaseCreates.Add(1)
					writeJSONFixture(t, w, "contracts/github/create_release/release.json")
				default:
					fatalUnexpectedProviderRequest(t, "GitHub", r)
				}
			}))

			p := newGitHubContractProvider(t, server)

			// when: creating a release at the requested commit
			release, err := p.CreateRelease(context.Background(), forge.ReleaseOptions{
				TagName: providerContractTag,
				Ref:     providerContractHeadSHA,
				Name:    providerContractTag,
				Body:    "release notes",
			})

			// then: only a matching concurrent tag is accepted
			testastic.Equal(t, int32(1), tagLookups.Load())
			testastic.Equal(t, testCase.wantCreate, releaseCreates.Load())

			if testCase.wantErr {
				testastic.ErrorIs(t, err, forge.ErrReleaseTagMismatch)
				testastic.Nil(t, release)

				return
			}

			testastic.NoError(t, err)
			testastic.Equal(t, providerContractHeadSHA, release.CommitSHA)
		})
	}
}

func handleGitHubGetFileContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/CHANGELOG.md" {
		testastic.Equal(t, providerContractBaseBranch, r.URL.Query().Get("ref"))
		writeJSONFixture(t, w, "contracts/github/get_file/file.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubUpdateFilesContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/commits/"+providerContractBaseSHA:
		writeJSONFixture(t, w, "contracts/github/update_files/base_commit.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/trees/6261736574726565736861000000000000000000":
		testastic.Equal(t, "1", r.URL.Query().Get("recursive"))
		writeJSONFixture(t, w, "contracts/github/update_files/base_tree.json")
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/trees":
		writeJSONFixture(t, w, "contracts/github/update_files/tree.json")
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/commits":
		writeJSONFixture(t, w, "contracts/github/update_files/commit.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/release-main":
		http.NotFound(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
		writeJSONFixture(t, w, "contracts/github/update_files/create_ref.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubMissingFileContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/MISSING.md" {
		w.WriteHeader(http.StatusNotFound)
		writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubMissingReleaseContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/releases/tags/"+providerContractTag {
		w.WriteHeader(http.StatusNotFound)
		writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubMissingPRContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls" {
		writeJSONFixture(t, w, "contracts/github/missing_pr/prs.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubBlockedMergeContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42" {
		writeJSONFixture(t, w, "contracts/github/blocked_merge/pr.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubUnsupportedMergeContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
		writeJSONFixture(t, w, "contracts/github/unsupported_merge/pr.json")
	case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r":
		writeJSONFixture(t, w, "contracts/github/unsupported_merge/repo.json")
	default:
		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}
}

func handleGitHubTagPaginationLimitContract(
	t *testing.T,
	w http.ResponseWriter,
	r *http.Request,
	pages *atomic.Int32,
) {
	t.Helper()

	if r.Method != http.MethodGet || r.URL.Path != "/repos/o/r/tags" {
		fatalUnexpectedProviderRequest(t, "GitHub", r)

		return
	}

	page := pages.Add(1)
	w.Header().Set(
		"Link",
		fmt.Sprintf(`<http://%s/repos/o/r/tags?per_page=100&page=%d>; rel="next"`, r.Host, page+1),
	)
	writeJSON(t, w, []map[string]any{{
		"name":   fmt.Sprintf("v0.0.%d", page),
		"commit": map[string]any{"sha": fmt.Sprintf("sha-%d", page)},
	}})
}

func handleGitHubMergeConflictedRefusedContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42" {
		writeJSONFixture(t, w, "contracts/github/merge_conflicted_refused/pr.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func handleGitHubMergeUntrustedSourceContract(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()

	if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42" {
		writeJSONFixture(t, w, "contracts/github/merge_untrusted_source/pr.json")

		return
	}

	fatalUnexpectedProviderRequest(t, "GitHub", r)
}

func TestGitHubCreateRelease(t *testing.T) {
	t.Parallel()

	// given: a GitHub repository that does not carry the release tag yet
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/tags/"+providerContractTag:
			w.WriteHeader(http.StatusNotFound)
			writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
		case r.Method == http.MethodGet && r.URL.Path == "/user":
			writeJSONFixture(t, w, "contracts/github/create_release_prerelease/user.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/tags":
			assertJSONRequest(t, r, "contracts/github/create_release_prerelease/tag_request.json")
			writeJSONFixture(t, w, "contracts/github/create_release_prerelease/tag_object.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
			assertJSONRequest(t, r, "contracts/github/create_release_prerelease/ref_request.json")
			writeJSONFixture(t, w, "contracts/github/create_release_prerelease/tag_ref.json")
		case isGitHubCreateReleaseRequest(r):
			assertJSONRequest(t, r, "contracts/github/create_release_prerelease/release_request.json")
			writeJSONFixture(t, w, "contracts/github/create_release_prerelease/release.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: creating a prerelease with an explicit ref
	release, err := p.CreateRelease(context.Background(), forge.ReleaseOptions{
		TagName:    providerContractTag,
		Ref:        gitHubReleaseCommitSHA,
		Name:       providerContractTag,
		Body:       providerContractReleaseNotes,
		Prerelease: true,
	})

	// then: target_commitish and prerelease flag are forwarded to GitHub
	testastic.NoError(t, err)
	testastic.Equal(t, providerContractTag, release.TagName)
	testastic.Equal(t, gitHubReleaseCommitSHA, release.CommitSHA)
	testastic.Equal(t, providerContractReleaseNotes, release.Body)
	testastic.Equal(t, providerContractReleaseURL, release.URL)
}

func TestGitHubCreateReleaseReusesExistingTag(t *testing.T) {
	t.Parallel()

	// given: a GitHub repository where the target tag already exists
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/tags/"+providerContractTag:
			writeJSONFixture(t, w, "contracts/github/create_release_existing_tag/tag_ref.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/commits/tags/"+providerContractTag:
			writeJSONFixture(t, w, "contracts/github/create_release_existing_tag/tag_commit.json")
		case isGitHubCreateReleaseRequest(r):
			writeJSONFixture(t, w, "contracts/github/create_release_existing_tag/release.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: creating a release for the existing tag
	release, err := p.CreateRelease(context.Background(), forge.ReleaseOptions{
		TagName: providerContractTag,
		Ref:     gitHubReleaseCommitSHA,
		Name:    providerContractTag,
		Body:    providerContractReleaseNotes,
	})

	// then: the existing tag is reused without another tag creation request
	testastic.NoError(t, err)
	testastic.Equal(t, providerContractTag, release.TagName)
	testastic.Equal(t, gitHubReleaseCommitSHA, release.CommitSHA)
	testastic.Equal(t, providerContractReleaseURL, release.URL)
}

func TestGitHubCreateReleaseRejectsRefsThatAreNotCommitSHAs(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		name string
		ref  string
	}{
		{name: "rejects a branch name", ref: providerContractBaseBranch},
		{name: "rejects an abbreviated SHA", ref: "6865616473"},
		{name: "rejects a blank ref", ref: "  "},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()

			// given: a GitHub provider whose server fails any request it receives
			server := httptest.NewTestServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}))

			p := newGitHubContractProvider(t, server)

			// when: creating a release for a ref that is not a commit SHA
			_, err := p.CreateRelease(context.Background(), forge.ReleaseOptions{
				TagName: providerContractTag,
				Ref:     scenario.ref,
				Name:    providerContractTag,
				Body:    providerContractReleaseNotes,
			})

			// then: the sentinel for an unusable ref is returned before any request
			testastic.ErrorIs(t, err, forge.ErrInvalidCommitSHA)
		})
	}
}

func TestGitHubEnsureLabel(t *testing.T) {
	t.Parallel()

	for _, testCase := range []struct {
		name     string
		yeet     bool
		phase    forge.ReleasePRPhase
		expected []string
	}{
		{
			name:     "creates managed and lifecycle labels when not found",
			yeet:     true,
			phase:    forge.ReleasePRPhasePending,
			expected: []string{provider.ReleaseLabelYeet, testReleaseLabelPending, testReleaseLabelTagged},
		},
		{
			name:     "does not create managed label when disabled",
			yeet:     false,
			phase:    forge.ReleasePRPhasePending,
			expected: []string{testReleaseLabelPending, testReleaseLabelTagged},
		},
		{
			name:     "tagged transition recreates only the tagged label",
			yeet:     true,
			phase:    forge.ReleasePRPhaseTagged,
			expected: []string{testReleaseLabelTagged},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given: a GitHub API where the labels do not exist
			var created []string

			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/labels/"):
					w.WriteHeader(http.StatusNotFound)
					writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
				case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/labels":
					var request struct {
						Name string `json:"name"`
					}
					decodeJSONRequest(t, r, &request)
					created = append(created, request.Name)

					w.WriteHeader(http.StatusCreated)
					writeJSON(t, w, map[string]any{"name": request.Name})
				case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
					writeJSONFixture(t, w, "contracts/github/ensure_label/attached.json")
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
					w.WriteHeader(http.StatusNoContent)
				default:
					fatalUnexpectedProviderRequest(t, "GitHub", r)
				}
			}))

			p := newGitHubContractProvider(t, server)
			labels := defaultReleasePRLabels()
			labels.Yeet = testCase.yeet

			// when: the requested phase is applied
			err := p.SetReleasePRLabels(context.Background(), 42, labels, testCase.phase)

			// then: only definitions owned by that phase are created
			testastic.NoError(t, err)
			testastic.SliceEqual(t, testCase.expected, created)
		})
	}
}

func newGitHubMergeMethodHandler(t *testing.T, repoFixture, mergeRequestFixture string) http.Handler {
	t.Helper()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/1":
			writeJSONFixture(t, w, "contracts/github/resolve_merge_method/pr.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r":
			writeJSONFixture(t, w, "contracts/github/resolve_merge_method/"+repoFixture)
		case mergeRequestFixture != "" && r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/pulls/1/merge":
			assertJSONRequest(t, r, "contracts/github/resolve_merge_method/"+mergeRequestFixture)
			writeJSONFixture(t, w, "contracts/github/resolve_merge_method/result.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	})
}

func TestGitHubResolveGitHubMergeMethod(t *testing.T) {
	t.Parallel()

	t.Run("auto selects squash when enabled", func(t *testing.T) {
		t.Parallel()

		// given: a repository that allows squash merge
		server := httptest.NewTestServer(t, newGitHubMergeMethodHandler(t, "repo_squash.json", "squash_merge_request.json"))

		p := newGitHubContractProvider(t, server)

		// when: merging with auto method
		_, err := p.MergeReleasePR(context.Background(), 1, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
			Method:          forge.MergeMethodAuto,
		})

		// then: no error
		testastic.NoError(t, err)
	})

	t.Run("rejects disabled merge method", func(t *testing.T) {
		t.Parallel()

		// given: a repository that only allows merge commits
		server := httptest.NewTestServer(t, newGitHubMergeMethodHandler(t, "repo_merge_commit.json", ""))

		p := newGitHubContractProvider(t, server)

		// when: merging with squash method (which is disabled)
		_, err := p.MergeReleasePR(context.Background(), 1, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
			Method:          forge.MergeMethodSquash,
		})

		// then: merge is blocked because squash is disabled
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrMergeBlocked)
	})

	t.Run("auto falls back to rebase when squash disabled", func(t *testing.T) {
		t.Parallel()

		// given: a repository that allows only rebase
		server := httptest.NewTestServer(t, newGitHubMergeMethodHandler(t, "repo_rebase.json", "rebase_merge_request.json"))

		p := newGitHubContractProvider(t, server)

		// when: merging with auto method
		_, err := p.MergeReleasePR(context.Background(), 1, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
			Method:          forge.MergeMethodAuto,
		})

		// then: no error - auto selects rebase
		testastic.NoError(t, err)
	})

	t.Run("auto fails when no merge methods enabled", func(t *testing.T) {
		t.Parallel()

		// given: a repository with all merge methods disabled
		server := httptest.NewTestServer(t, newGitHubMergeMethodHandler(t, "repo_none.json", ""))

		p := newGitHubContractProvider(t, server)

		// when: merging with auto method
		_, err := p.MergeReleasePR(context.Background(), 1, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
			Method:          forge.MergeMethodAuto,
		})

		// then: merge is blocked
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrMergeBlocked)
	})
}

func TestGitHubReleasePRStateTransitions(t *testing.T) {
	t.Parallel()

	t.Run("marks pull request pending", func(t *testing.T) {
		t.Parallel()

		// given: a GitHub server that records label additions and deletions for PR 42
		var addLabels []string

		removedLabel := ""

		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
				writeJSON(t, w, map[string]any{"name": decodedPathTail(t, r)})
			case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
				decodeJSONRequest(t, r, &addLabels)
				writeJSONFixture(t, w, "contracts/github/mark_release_pr/attached.json")
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
				removedLabel = decodedPathTail(t, r)

				w.WriteHeader(http.StatusNotFound)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: PR 42 is put in the pending phase
		err := p.SetReleasePRLabels(context.Background(), 42, defaultReleasePRLabels(), forge.ReleasePRPhasePending)

		// then: the managed and pending labels are added and the tagged label is removed
		testastic.NoError(t, err)
		testastic.SliceEqual(t, []string{testReleaseLabelPending, provider.ReleaseLabelYeet}, addLabels)
		testastic.Equal(t, testReleaseLabelTagged, removedLabel)

		// when: marking the same pull request pending with the managed label disabled
		labels := defaultReleasePRLabels()
		labels.Yeet = false
		err = p.SetReleasePRLabels(context.Background(), 42, labels, forge.ReleasePRPhasePending)

		// then: only the pending label is added
		testastic.NoError(t, err)
		testastic.SliceEqual(t, []string{testReleaseLabelPending}, addLabels)
	})
}

func TestGitHubKeepsTheOldLifecycleLabelWhenAttachingFails(t *testing.T) {
	t.Parallel()

	// given: a GitHub server that rejects the label addition on PR 42
	var removals atomic.Int32

	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
			writeJSON(t, w, map[string]any{"name": decodedPathTail(t, r)})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
			w.WriteHeader(http.StatusInternalServerError)
			writeJSONFixture(t, w, "contracts/github/label_attach_failure/error.json")
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
			removals.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: the pull request is moved into the tagged phase
	err := p.SetReleasePRLabels(context.Background(), 42, defaultReleasePRLabels(), forge.ReleasePRPhaseTagged)

	// then: the failure surfaces and the pending label the next run finds it by
	// is never removed
	testastic.Error(t, err)
	testastic.Equal(t, int32(0), removals.Load())
}

func TestGitHubLabelCreateConflict(t *testing.T) {
	t.Parallel()

	t.Run("treats 422 already_exists on create as success", func(t *testing.T) {
		t.Parallel()

		// given: a label that appears missing on GET but is created concurrently before POST
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
				if decodedPathTail(t, r) == testReleaseLabelPending {
					w.WriteHeader(http.StatusNotFound)
					writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

					return
				}

				writeJSON(t, w, map[string]any{"name": decodedPathTail(t, r)})
			case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/labels":
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeJSON(t, w, map[string]any{
					"message": "Validation Failed",
					"errors": []map[string]any{{
						"resource": "Label",
						"code":     "already_exists",
						"field":    "name",
					}},
				})
			case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/issues/42/labels":
				writeJSON(t, w, []map[string]any{{"name": testReleaseLabelPending}})
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/issues/42/labels/"):
				w.WriteHeader(http.StatusNotFound)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: applying the pending release PR labels
		err := p.SetReleasePRLabels(t.Context(), 42, defaultReleasePRLabels(), forge.ReleasePRPhasePending)

		// then: the concurrent label creation succeeds
		testastic.NoError(t, err)
	})

	t.Run("still fails on other 422 validation errors", func(t *testing.T) {
		t.Parallel()

		// given: a label creation rejected with 422 invalid instead of already_exists
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.EscapedPath(), "/repos/o/r/labels/"):
				w.WriteHeader(http.StatusNotFound)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
			case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/labels":
				w.WriteHeader(http.StatusUnprocessableEntity)
				writeJSON(t, w, map[string]any{
					"message": "Validation Failed",
					"errors": []map[string]any{{
						"resource": "Label",
						"code":     "invalid",
						"field":    "color",
					}},
				})
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: applying the pending release PR labels
		err := p.SetReleasePRLabels(t.Context(), 42, defaultReleasePRLabels(), forge.ReleasePRPhasePending)

		// then: the validation failure is preserved
		testastic.ErrorIs(t, err, forge.ErrReleasePRLabelsRejected)
	})
}

func TestGitHubMergeReleasePR(t *testing.T) {
	t.Parallel()

	t.Run("blocks readiness checks", func(t *testing.T) {
		t.Parallel()

		// given: a GitHub server reporting PR 42 as open with a blocked mergeable state
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/repos/o/r/pulls/42" {
				fatalUnexpectedProviderRequest(t, "GitHub", r)

				return
			}

			writeJSONFixture(t, w, "contracts/github/blocked_merge/pr.json")
		}))

		p := newGitHubContractProvider(t, server)

		// when: MergeReleasePR is invoked without the force option
		_, err := p.MergeReleasePR(context.Background(), 42, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
		})

		// then: forge.ErrMergeBlocked is returned with the blocked mergeable state in the message
		testastic.Error(t, err)
		testastic.ErrorIs(t, err, forge.ErrMergeBlocked)
		testastic.Equal(t, "release PR merge blocked: pull request #42 mergeable_state=blocked", err.Error())
	})

	t.Run("refuses blocked readiness", func(t *testing.T) {
		t.Parallel()

		// given: a GitHub server reporting PR 42 as blocked with squash merging allowed on the repo
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
				writeJSONFixture(t, w, "contracts/github/merge_blocked_readiness/pr.json")
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r":
				writeJSONFixture(t, w, "contracts/github/merge_blocked_readiness/repo.json")
			case r.Method == http.MethodPut && r.URL.Path == "/repos/o/r/pulls/42/merge":
				assertJSONRequest(t, r, "contracts/github/merge_blocked_readiness/merge_request.json")
				writeJSONFixture(t, w, "contracts/github/merge_blocked_readiness/result.json")
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: MergeReleasePR is invoked with auto method selection
		_, err := p.MergeReleasePR(context.Background(), 42, forge.MergeReleasePROptions{
			ExpectedHeadSHA: providerContractHeadSHA,
			BaseBranch:      providerContractBaseBranch,
			Method:          forge.MergeMethodAuto,
		})

		// then: repository readiness still blocks the merge
		testastic.ErrorIs(t, err, forge.ErrMergeBlocked)
	})
}

func TestGitHubUpdateFiles(t *testing.T) {
	t.Parallel()

	// given: a GitHub server exposing the base commit git data and accepting new objects
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/commits/"+gitHubBaseCommitSHA:
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/base_commit.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/trees/6261736574726565736861000000000000000000":
			testastic.Equal(t, "1", r.URL.Query().Get("recursive"))
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/base_tree.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/trees":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/tree_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/tree.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/commits":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/commit_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/commit.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/"+providerContractReleaseBranch:
			w.WriteHeader(http.StatusNotFound)
			writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/ref_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/create_ref.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: two files are written onto the release branch off the planned base commit
	_, err := p.UpdateFiles(
		context.Background(),
		providerContractReleaseBranch,
		gitHubBaseCommitSHA,
		map[string]forge.FileUpdate{
			"VERSION.txt":  {Content: "version=1.2.3", Exists: true},
			"CHANGELOG.md": {Content: "# Changelog"},
		},
		"chore: release 1.2.3",
	)

	// then: the tree, commit, and branch ref requests match the recorded contract
	testastic.NoError(t, err)
}

func TestGitHubUpdateFilesFallsBackFromTruncatedTree(t *testing.T) {
	t.Parallel()

	// given: GitHub truncates the recursive base tree before the existing file
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/commits/"+gitHubBaseCommitSHA:
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/base_commit.json")
		case r.Method == http.MethodGet &&
			r.URL.Path == "/repos/o/r/git/trees/6261736574726565736861000000000000000000" &&
			r.URL.Query().Get("recursive") == "1":
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/truncated_base_tree.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/trees/6261736574726565736861000000000000000000":
			testastic.Equal(t, "", r.URL.Query().Get("recursive"))
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/non_recursive_base_tree.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/trees/636f6e6669677472656500000000000000000000":
			testastic.Equal(t, "", r.URL.Query().Get("recursive"))
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/nested_version_tree.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/trees":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/truncated_tree_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/tree.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/commits":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/commit_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/commit.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/"+providerContractReleaseBranch:
			w.WriteHeader(http.StatusNotFound)
			writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
			assertJSONRequest(t, r, "contracts/github/update_files_git_data/ref_request.json")
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/create_ref.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: an existing file omitted from the recursive response is updated
	_, err := p.UpdateFiles(
		context.Background(),
		providerContractReleaseBranch,
		gitHubBaseCommitSHA,
		map[string]forge.FileUpdate{
			"config/VERSION.txt": {Content: "version=1.2.3", Exists: true},
			"CHANGELOG.md":       {Content: "# Changelog"},
		},
		"chore: release 1.2.3",
	)

	// then: the provider resolves the mode from a complete tree and updates the branch
	testastic.NoError(t, err)
}

func TestGitHubUpdateFilesRejectsMissingExistingFile(t *testing.T) {
	t.Parallel()

	// given: a GitHub base tree that does not contain a file marked as existing
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/commits/"+gitHubBaseCommitSHA:
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/base_commit.json")
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/trees/6261736574726565736861000000000000000000":
			testastic.Equal(t, "1", r.URL.Query().Get("recursive"))
			writeJSONFixture(t, w, "contracts/github/update_files_git_data/base_tree.json")
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/trees":
			w.WriteHeader(http.StatusInternalServerError)
			writeJSON(t, w, map[string]any{"message": "tree lookup was skipped"})
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: an update claims that the missing path exists
	_, err := p.UpdateFiles(
		context.Background(),
		providerContractReleaseBranch,
		gitHubBaseCommitSHA,
		map[string]forge.FileUpdate{
			"MISSING.txt": {Content: "version=1.2.3", Exists: true},
		},
		"chore: release 1.2.3",
	)

	// then: the provider fails before creating a tree
	testastic.ErrorIs(t, err, forge.ErrFileNotFound)
	testastic.Equal(
		t,
		"create tree for branch release-main: find mode for existing file MISSING.txt: file not found",
		err.Error(),
	)
}

func TestGitHubGetFileLargeBlobFallback(t *testing.T) {
	t.Parallel()

	t.Run("fetches raw git blob when contents encoding is none", func(t *testing.T) {
		t.Parallel()

		// given: GitHub Contents API returning encoding "none" for a file over 1 MB
		const blobSHA = "0123456789abcdef0123456789abcdef01234567"

		wantBody := "# Changelog\n\n" + strings.Repeat("- entry\n", 10)
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/CHANGELOG.md":
				testastic.Equal(t, providerContractBaseBranch, r.URL.Query().Get("ref"))
				writeJSON(t, w, map[string]any{
					"type":     "file",
					"path":     "CHANGELOG.md",
					"sha":      blobSHA,
					"size":     1200000,
					"encoding": "none",
					"content":  "",
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/blobs/"+blobSHA:
				testastic.Equal(t, "application/vnd.github.v3.raw", r.Header.Get("Accept"))
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write([]byte(wantBody))
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: reading the large file
		got, err := p.GetFile(t.Context(), providerContractBaseBranch, "CHANGELOG.md")

		// then: GetFile falls back to the raw Git blobs API and returns its content
		testastic.NoError(t, err)
		testastic.Equal(t, wantBody, got)
	})

	t.Run("reports missing blob as a read failure instead of a missing file", func(t *testing.T) {
		t.Parallel()

		// given: GitHub Contents API returning encoding "none" whose blob is missing
		const blobSHA = "0123456789abcdef0123456789abcdef01234567"

		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/CHANGELOG.md":
				writeJSON(t, w, map[string]any{
					"type":     "file",
					"path":     "CHANGELOG.md",
					"sha":      blobSHA,
					"encoding": "none",
					"content":  "",
				})
			case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/blobs/"+blobSHA:
				w.WriteHeader(http.StatusNotFound)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")
			default:
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}
		}))

		p := newGitHubContractProvider(t, server)

		// when: reading the file
		_, err := p.GetFile(t.Context(), providerContractBaseBranch, "CHANGELOG.md")

		// then: the blob read error names the file and is not treated as a missing file
		testastic.ErrorContains(t, err, "get file blob CHANGELOG.md")
		testastic.False(t, errors.Is(err, forge.ErrFileNotFound))
	})

	t.Run("returns decode error when encoding is none without a blob SHA", func(t *testing.T) {
		t.Parallel()

		// given: GitHub Contents API returning encoding "none" and no blob SHA
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/CHANGELOG.md" {
				writeJSON(t, w, map[string]any{
					"type":     "file",
					"path":     "CHANGELOG.md",
					"encoding": "none",
					"content":  "",
				})

				return
			}

			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}))

		p := newGitHubContractProvider(t, server)

		// when: reading the file
		_, err := p.GetFile(t.Context(), providerContractBaseBranch, "CHANGELOG.md")

		// then: decoding fails explicitly without making a blob request
		testastic.Error(t, err)
		testastic.ErrorContains(t, err, "unsupported content encoding: none")
	})
}

func TestGitHubGetFileSymlink(t *testing.T) {
	t.Parallel()

	t.Run("refuses a symlink returned by the contents API", func(t *testing.T) {
		t.Parallel()

		// given: GitHub Contents API returning a symlink entry with its link target
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/contents/CHANGELOG.md" {
				writeJSON(t, w, map[string]any{
					"type":   "symlink",
					"path":   "CHANGELOG.md",
					"target": "docs/CHANGELOG.md",
				})

				return
			}

			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}))

		p := newGitHubContractProvider(t, server)

		// when: reading the symlinked file
		_, err := p.GetFile(t.Context(), providerContractBaseBranch, "CHANGELOG.md")

		// then: GetFile refuses the symlink and reports both the configured path and link target
		testastic.ErrorIs(t, err, forge.ErrFileSymlink)

		symlinkErr, ok := errors.AsType[*forge.FileSymlinkError](err)
		testastic.True(t, ok)

		if ok {
			testastic.Equal(t, "CHANGELOG.md", symlinkErr.Path)
			testastic.Equal(t, "docs/CHANGELOG.md", symlinkErr.Target)
		}
	})
}

func TestGitHubPathEscaping(t *testing.T) {
	t.Parallel()

	t.Run("escapes special characters in release tag lookups while preserving slashes", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name            string
			tag             string
			wantReleasePath string
			wantCommitPath  string
		}{
			{
				name:            "hash in tag",
				tag:             "v#1.0.0",
				wantReleasePath: "/repos/o/r/releases/tags/v%231.0.0",
				wantCommitPath:  "/repos/o/r/commits/tags/v%231.0.0",
			},
			{
				name:            "percent in tag",
				tag:             "v%1.0.0",
				wantReleasePath: "/repos/o/r/releases/tags/v%251.0.0",
				wantCommitPath:  "/repos/o/r/commits/tags/v%251.0.0",
			},
			{
				name:            "percent hex sequence in tag",
				tag:             "v%41.0.0",
				wantReleasePath: "/repos/o/r/releases/tags/v%2541.0.0",
				wantCommitPath:  "/repos/o/r/commits/tags/v%2541.0.0",
			},
			{
				name:            "slash-prefixed tag",
				tag:             "pkg/v#1.0.0",
				wantReleasePath: "/repos/o/r/releases/tags/pkg/v%231.0.0",
				wantCommitPath:  "/repos/o/r/commits/tags/pkg/v%231.0.0",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// given: a GitHub server asserting exact raw escaped paths for release and tag commit lookups
				server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method == http.MethodGet && r.URL.EscapedPath() == tc.wantReleasePath:
						writeJSON(t, w, map[string]any{
							"tag_name": tc.tag,
							"name":     tc.tag,
							"body":     "notes",
							"html_url": "https://github.com/o/r/releases/tag/x",
						})
					case r.Method == http.MethodGet && r.URL.EscapedPath() == tc.wantCommitPath:
						writeJSON(t, w, map[string]any{"sha": providerContractHeadSHA})
					default:
						fatalUnexpectedProviderRequest(t, "GitHub", r)
					}
				}))

				p := newGitHubContractProvider(t, server)

				// when: looking up the release by tag
				rel, err := p.GetReleaseByTag(t.Context(), tc.tag)

				// then: both endpoints receive escaped path segments and succeed
				testastic.NoError(t, err)
				testastic.Equal(t, tc.tag, rel.TagName)
				testastic.Equal(t, providerContractHeadSHA, rel.CommitSHA)
			})
		}
	})

	t.Run("escapes special characters in branch head lookups while preserving slashes", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name     string
			branch   string
			wantPath string
		}{
			{name: "hash in branch", branch: "rel#1", wantPath: "/repos/o/r/commits/heads/rel%231"},
			{name: "percent in branch", branch: "rel%1", wantPath: "/repos/o/r/commits/heads/rel%251"},
			{
				name:     "slash and hash in branch",
				branch:   "release/v1#rc",
				wantPath: "/repos/o/r/commits/heads/release/v1%23rc",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()

				// given: a GitHub server checking the escaped commits/heads path
				server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet && r.URL.EscapedPath() == tc.wantPath {
						writeJSON(t, w, map[string]any{"sha": providerContractHeadSHA})

						return
					}

					fatalUnexpectedProviderRequest(t, "GitHub", r)
				}))

				p := newGitHubContractProvider(t, server)

				// when: resolving the branch head
				sha, err := p.GetBranchHead(t.Context(), tc.branch)

				// then: the escaped ref path resolves the commit SHA
				testastic.NoError(t, err)
				testastic.Equal(t, providerContractHeadSHA, sha)
			})
		}
	})

	t.Run("escapes special characters in reviewer collaborator checks", func(t *testing.T) {
		t.Parallel()

		// given: a reviewer handle containing # and % checked before PR creation
		server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.EscapedPath() == "/repos/o/r/collaborators/user%231%25x" {
				w.WriteHeader(http.StatusNotFound)
				writeJSONFixture(t, w, "contracts/github/_shared/not_found.json")

				return
			}

			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}))

		p := newGitHubContractProvider(t, server)

		// when: creating a release PR with that reviewer
		_, err := p.CreateReleasePR(t.Context(), forge.ReleasePROptions{
			Title:         "release",
			Body:          "body",
			BaseBranch:    providerContractBaseBranch,
			ReleaseBranch: providerContractReleaseBranch,
			Reviewers:     []string{"user#1%x"},
		})

		// then: the collaborator endpoint receives the escaped username
		testastic.ErrorIs(t, err, forge.ErrReviewerNotFound)
	})

	for _, reviewer := range []string{".", ".."} {
		t.Run("rejects dot-segment reviewer "+reviewer+" without a collaborator check", func(t *testing.T) {
			t.Parallel()

			// given: a GitHub server that must not receive any request
			server := httptest.NewTestServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				fatalUnexpectedProviderRequest(t, "GitHub", r)
			}))

			p := newGitHubContractProvider(t, server)

			// when: creating a release PR with a reviewer that resolves to a URL path segment
			_, err := p.CreateReleasePR(t.Context(), forge.ReleasePROptions{
				Title:         "release",
				Body:          "body",
				BaseBranch:    providerContractBaseBranch,
				ReleaseBranch: providerContractReleaseBranch,
				Reviewers:     []string{reviewer},
			})

			// then: the reviewer is rejected as not found with reviewer diagnostics
			testastic.ErrorIs(t, err, forge.ErrReviewerNotFound)

			var reviewerErr *provider.ReviewerError
			testastic.ErrorAs(t, err, &reviewerErr)
			testastic.Equal(t, reviewer, reviewerErr.Reviewer)
		})
	}
}

func TestGitHubListTagRefsSkipsNullCommitTags(t *testing.T) {
	t.Parallel()

	// given: GitHub tag list containing a tag without a commit alongside version tags
	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/tags" {
			writeJSON(t, w, []map[string]any{
				{"name": "v1.0.0", "commit": map[string]any{"sha": providerContractHeadSHA}},
				{"name": "blob-tag", "commit": nil},
			})

			return
		}

		fatalUnexpectedProviderRequest(t, "GitHub", r)
	}))

	p := newGitHubContractProvider(t, server)

	// when: listing tag references
	refs, err := p.ListTagRefs(t.Context())

	// then: non-commit tags are skipped and commit tags are returned
	testastic.NoError(t, err)
	testastic.SliceEqual(t, []forge.TagRef{
		{Name: "v1.0.0", CommitSHA: providerContractHeadSHA},
	}, refs)
}

func TestGitHubRequestReleasePRReviewers(t *testing.T) {
	t.Parallel()

	// given: a GitHub server validating collaborators and accepting reviewer requests for PR 42
	var reviewersRequested atomic.Bool

	server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/collaborators/"+providerContractReviewerAlice:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/collaborators/"+providerContractReviewerBob:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/pulls/42/requested_reviewers":
			var request struct {
				Reviewers []string `json:"reviewers"`
			}
			decodeJSONRequest(t, r, &request)
			testastic.SliceEqual(t, []string{providerContractReviewerAlice, providerContractReviewerBob}, request.Reviewers)

			reviewersRequested.Store(true)

			writeJSONFixture(t, w, "contracts/github/create_release_pr/response.json")
		default:
			fatalUnexpectedProviderRequest(t, "GitHub", r)
		}
	}))

	p := newGitHubContractProvider(t, server)

	// when: requesting reviewers for an existing PR
	err := p.RequestReleasePRReviewers(
		t.Context(),
		42,
		[]string{providerContractReviewerAlice, providerContractReviewerBob},
	)

	// then: collaborators are validated and reviewers are requested
	testastic.NoError(t, err)
	testastic.True(t, reviewersRequested.Load())
}

func TestGitHubUpdateReleasePRWhenNoLongerOpen(t *testing.T) {
	t.Parallel()

	const olderHeadSHA = "6f6c646865616473686100000000000000000000"

	tests := []struct {
		name        string
		state       string
		merged      bool
		headSHA     string
		wantUpdated bool
	}{
		{name: "merged at an older head", state: "closed", merged: true, headSHA: olderHeadSHA},
		{name: "closed without merging at the pushed head", state: "closed", headSHA: providerContractPushedCommitSHA},
		{
			name:        "merged at the pushed head",
			state:       "closed",
			merged:      true,
			headSHA:     providerContractPushedCommitSHA,
			wantUpdated: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// given: a GitHub PR that is no longer open after the release branch push
			var editCalls atomic.Int32

			server := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/pulls/42":
					writeJSON(t, w, map[string]any{
						"number": 42,
						"state":  tc.state,
						"merged": tc.merged,
						"head":   map[string]any{"sha": tc.headSHA},
					})
				case r.Method == http.MethodPatch && r.URL.Path == "/repos/o/r/pulls/42":
					editCalls.Add(1)
					writeJSONFixture(t, w, "contracts/github/update_release_pr/response.json")
				default:
					fatalUnexpectedProviderRequest(t, "GitHub", r)
				}
			}))

			p := newGitHubContractProvider(t, server)

			// when: updating the description after pushing providerContractPushedCommitSHA
			err := p.UpdateReleasePR(t.Context(), 42, providerContractPushedCommitSHA, forge.ReleasePROptions{
				Title: providerContractReleaseTitle,
				Body:  "updated release body",
			})

			// then: only a merge at the pushed head still receives the matching description
			if tc.wantUpdated {
				testastic.NoError(t, err)
				testastic.Equal(t, int32(1), editCalls.Load())

				return
			}

			testastic.ErrorIs(t, err, forge.ErrReleasePRNotOpen)
			testastic.Equal(t, int32(0), editCalls.Load())
		})
	}
}
