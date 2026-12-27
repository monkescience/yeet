package commands //nolint:testpackage // exercises internal diagnostic rendering

import (
	"fmt"
	"log/slog"
	"testing"

	"github.com/monkescience/testastic"
	"github.com/monkescience/yeet/internal/forge"
	"github.com/monkescience/yeet/internal/provider"
	"github.com/monkescience/yeet/internal/release"
	"github.com/monkescience/yeet/internal/versionfile"
)

func TestVersionFileDiagnosticsDescribeEverySentinel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cause   error
		message string
		hint    string
	}{
		{
			name:    "invalid next version",
			cause:   versionfile.ErrInvalidNextVersion,
			message: "could not update version file: next version is invalid for the configured versioning scheme",
			hint:    "check target versioning and the version_files configuration",
		},
		{
			name:    "invalid versioning scheme",
			cause:   versionfile.ErrInvalidScheme,
			message: "could not update version file: configured versioning scheme is invalid",
			hint:    "check the target versioning configuration",
		},
		{
			name:    "invalid JSON pointer",
			cause:   versionfile.ErrInvalidJSONPointer,
			message: "could not update version file: json pointer is invalid",
			hint:    "use a valid JSON pointer in the version_files configuration",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// given: a version file failure carrying one sentinel
			diagnostic := diagnostic{message: "could not update version file"}

			// when: describing the problem
			describeVersionFileProblem(&diagnostic, fmt.Errorf("update version file: %w", test.cause))

			// then: the sentinel gets its own explanation and remedy
			testastic.Equal(t, test.message, diagnostic.message)
			testastic.Equal(t, test.hint, diagnostic.hint)
		})
	}
}

func TestReleaseStateDiagnosticOverridesNotOpenPR(t *testing.T) {
	t.Parallel()

	// given: a FailureReleaseState baseline diagnostic and a wrapped ErrReleasePRNotOpen cause
	diagnostic := releaseCategoryDiagnostic(release.FailureReleaseState, "")
	cause := fmt.Errorf("update release PR #42: %w", forge.ErrReleasePRNotOpen)

	// when: describing closed or merged release PR errors
	described := describeReleasePRNotOpen(&diagnostic, cause)

	// then: the message and hint override the default multiple-pending-PR wording
	testastic.True(t, described)
	testastic.Equal(t, "release pull request is no longer open", diagnostic.message)
	testastic.Equal(t, "rerun release to finalize a merged pull request or replace a closed one", diagnostic.hint)
}

func TestRefusedServiceLocationDiagnosticNamesProviderAndRemedy(t *testing.T) {
	t.Parallel()

	// given: a release failure caused by a service location refused before any request was sent to it
	diagnostic := releaseCategoryDiagnostic(release.FailureUnexpected, "")
	cause := fmt.Errorf("initialize azure devops git client: %w", &provider.RefusedEndpointError{
		Provider: "azuredevops",
		Endpoint: "http://devops.example",
		Problem:  "provider returned a service location that is not https",
		Hint:     "configure the azure devops server to advertise https urls",
	})

	// when: describing the refused endpoint
	described := describeRefusedEndpoint(&diagnostic, cause)

	// then: the diagnostic carries the problem, provider, endpoint, and remedy
	testastic.True(t, described)
	testastic.Equal(t, "provider returned a service location that is not https", diagnostic.message)
	testastic.Equal(t, "configure the azure devops server to advertise https urls", diagnostic.hint)
	testastic.DeepEqual(t, []slog.Attr{
		slog.String("provider", "azuredevops"),
		slog.String("endpoint", "http://devops.example"),
	}, diagnostic.attrs)
}

func TestSymlinkFileDiagnosticDescribesEveryRole(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		role    release.FileRole
		target  string
		path    string
		link    string
		message string
	}{
		{
			name:    "changelog",
			role:    release.FileRoleChangelog,
			target:  "default",
			path:    "CHANGELOG.md",
			link:    "docs/CHANGELOG.md",
			message: "changelog file is a symlink",
		},
		{
			name:    "version file",
			role:    release.FileRoleVersionFile,
			target:  "default",
			path:    "VERSION.txt",
			link:    "meta/VERSION.txt",
			message: "version file is a symlink",
		},
		{
			name:    "unknown role",
			role:    "",
			path:    "RELEASE.md",
			link:    "docs/RELEASE.md",
			message: "release file is a symlink",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// given: a release failure carrying a symlinked release file error
			err := fmt.Errorf("validate release files: %w", &release.SymlinkFileError{
				Role:       test.role,
				Target:     test.target,
				Path:       test.path,
				LinkTarget: test.link,
			})

			// when: describing the symlinked release file error
			diagnostic := diagnostic{message: "release could not be completed"}
			described := describeSymlinkFile(&diagnostic, err)

			// then: the diagnostic names the file role, configured path, link target, and remedy
			testastic.True(t, described)
			testastic.Equal(t, test.message, diagnostic.message)
			testastic.Equal(t, "configure the real file instead of the symlink", diagnostic.hint)

			expectedAttrs := make([]slog.Attr, 0, 3)
			if test.target != "" {
				expectedAttrs = append(expectedAttrs, slog.String("target", test.target))
			}

			expectedAttrs = append(
				expectedAttrs,
				slog.String("file_path", test.path),
				slog.String("link_target", test.link),
			)
			testastic.DeepEqual(t, expectedAttrs, diagnostic.attrs)
		})
	}
}
