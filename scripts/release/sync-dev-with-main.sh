#!/usr/bin/env bash
# Brings dev up to main after a stable release. semantic-release commits the
# version bump and tags it on main only: until dev contains that commit, the
# next dev -> main PR conflicts in CHANGELOG.md and Chart.yaml, and dev keeps
# numbering prereleases of the version that is already out.
set -euo pipefail

for attempt in 1 2 3; do
  git fetch --quiet origin \
    +refs/heads/main:refs/remotes/origin/main \
    +refs/heads/dev:refs/remotes/origin/dev

  if git merge-base --is-ancestor origin/main origin/dev; then
    echo "dev already contains main"
    exit 0
  fi

  if git merge-base --is-ancestor origin/dev origin/main; then
    target="$(git rev-parse origin/main)"
    how="fast-forwarded"
  else
    # Never a "chore(release):" subject: release.yml skips those on dev.
    git checkout --quiet --detach origin/dev
    if ! git merge --no-ff -m "chore: merge main into dev after a release" origin/main; then
      conflicts="$(git diff --name-only --diff-filter=U | paste -sd ' ' -)"
      git merge --abort || true
      echo "::error title=dev is not synced with main::The release itself went out. Merging main into dev failed (conflicts: ${conflicts:-none, see the log}). Merge main into dev by hand, with a merge commit, before the next dev to main PR."
      exit 1
    fi
    target="$(git rev-parse HEAD)"
    how="merged"
  fi

  # Not forced: a push that landed on dev since the fetch rejects this one.
  if git push origin "${target}:refs/heads/dev"; then
    echo "dev ${how} to ${target}"
    exit 0
  fi
  echo "push to dev rejected (attempt ${attempt})" >&2
done

echo "::error title=dev is not synced with main::The release itself went out, but every push to dev was rejected. Re-run this job, or merge main into dev by hand."
exit 1
