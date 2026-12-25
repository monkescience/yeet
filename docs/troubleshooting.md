# Troubleshooting

Start with the advice in the error message. Rerun with `--verbose` (`-v`) for details, or `--quiet` for warnings and errors only.

## Auto-merge

| Problem | Fix |
|---|---|
| Provider auto-merge is unsupported | Azure DevOps and GitLab before 17.11 need `auto_merge_mode: direct` |
| The provider refuses to schedule the merge | Enable auto-merge in the repository settings and check the token permissions and branch rules. yeet does not fall back to `direct` |
| Release pull request head is not the commit yeet pushed | Someone pushed to the release branch during the run, or the provider still reports the old head. Check the commit named in the error, then rerun yeet to rebuild the release branch |
| The PR/MR merged but no release was published | In `provider` mode, the next CI run on the base branch publishes it. Make sure that run happens |

See [Auto-merge](auto-merge.md).

## Release labels

yeet finds releases by their labels and does not remember old label names.

| Problem | Fix |
|---|---|
| The release PR/MR lost its labels | Rerun yeet. It relabels, re-requests configured reviewers, and reuses an open PR/MR, or finalizes a merged one |
| Labels were renamed while a release was open | Restore the old names, finish that release, then rename |
| Several PRs/MRs have the pending label | Close or relabel the stale ones so only one remains per base branch |
| An extra label is missing | Create it in GitHub or GitLab. GitLab label names are case-sensitive |
| The tagged label is missing | Recreate it in GitHub or GitLab, then rerun |

## Release pull requests

| Problem | Fix |
|---|---|
| Release pull request is no longer open | Rerun yeet to finalize a merged release PR/MR or replace a closed one |
| Release pull request manifest does not match this run | The config changed after the PR/MR was planned. Restore the setting named in `field`, rerun yeet to publish, then change it again. To skip the release, close an open PR/MR, or replace the pending label with the tagged label on a merged one |

## Planning

| Problem | Fix |
|---|---|
| Next release tag already exists outside the release branch | Another branch, such as a hotfix branch, already uses the version. Merge the commit named in `commit` into the release branch with a merge commit, or pick another version with a [`Release-As` footer](commits.md#force-a-version) if the target supports it. If a pushed `Release-As` footer requested this version, [tag the release branch by hand](#tag-the-release-branch-by-hand) instead. Delete the tag and its release only if they are wrong. Then rerun |
| Release history boundary is not reachable from branch | Every release tag of the target is outside the release branch. Merge the commit named in `commit` into the release branch with a merge commit. If a pushed `Release-As` footer requests this or an older version, [tag the release branch by hand](#tag-the-release-branch-by-hand) instead. Delete the tag and its release only if they are wrong. Then rerun |

### Tag the release branch by hand

A pushed `Release-As` footer stays in effect until a tag covers its commit. Tag that commit or a later one on the release branch with a version newer than the existing tag.
yeet continues from the new tag and leaves the commits up to it out of later release notes, so write notes for them yourself.

## Publishing

| Problem | Fix |
|---|---|
| Release tag exists on another commit | yeet never moves a tag. Compare `commit` and `expected_commit`, delete the tag and its release if they are wrong, then rerun |
| Changelog entry is missing | Restore the `## [<tag>]` heading and its notes in the named file on the release base branch, then rerun |

## Configuration and provider

| Problem | Fix |
|---|---|
| Configured branch was not found | Create the branch on the provider or correct the setting named in `config_key`. If the branch exists, check that the token can access the repository |
| Provider is unavailable or could not be reached | Check the provider status page and network access, then rerun |
| Provider redirected to another origin | Set the provider URL variable to the final HTTPS API URL, see [Self-hosted providers](authentication.md#self-hosted-providers) |
| Provider returned a service location that is not HTTPS | Configure the Azure DevOps server to advertise HTTPS URLs |
| Provider rate limit exceeded | Wait for the limit to reset, then rerun |
| Any other error | The error names the failed `operation`. Rerun with `--verbose` for request details |

## Related documentation

- [Authentication](authentication.md)
- [CI setup](ci.md)
- [Release PRs and MRs](release.md)
