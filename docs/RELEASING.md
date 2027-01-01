# Releasing

A release is a tag on `main`, such as `v1.3.0`, with a GitHub release whose text comes from
[CHANGELOG.md](../CHANGELOG.md). There are no version branches. Releases are made by hand, after
the maintainer's OK.

**A published tag is never moved or deleted.** If a release is wrong, fix it in the next one.

## Which number

| Change | Example | When |
|---|---|---|
| Patch | 1.3.0 to 1.3.1 | Only fixes. Nobody has to learn or change anything |
| Minor | 1.3.1 to 1.4.0 | Something new, and everything that worked still does, older workers included |
| Major | 1.4.0 to 2.0.0 | People must act: a setting, a command or the API changed, or older workers stop working |

If going back to the previous version would lose data, say so in the changelog.

## How a build gets its version

| Build | Version |
|---|---|
| `./hive` in a clone | It asks git for the tag and passes it to Docker as `HIVE_VERSION` |
| Docker from a git URL | The build argument `HIVE_VERSION`, because that build has no tags to ask |
| `go build` in a clone | Go notes the tag and the commit by itself |

A build of another commit says so, such as `1.3.0-5-gabc1234` (five commits after 1.3.0) or
`dev-abc1234`. Changed or new files add `-modified`. A build that is told nothing says `dev`. The Mac worker
program is built together with the hub and has the same version.

The dashboard shows the version of the hub and of each worker. The program prints its own with
`version`: `bin/hive-worker version` on a Mac worker, `docker run --rm <image> version` for an image.
`./hive` itself has no such command.

## Release

1. In a pull request, finish the version's text in `CHANGELOG.md`, with the date of the release in
   its heading, as in `## v1.3.0 - 2027-01-31`. Every change it names must be on `main`.
2. Merge it, then check that exact commit:

   ```bash
   git checkout main && git pull
   (cd web && npm ci && npm run build)
   go vet ./... && go test -race ./...
   ```

3. Write the text to a file and read it. This fails while the heading has no date, and joins wrapped
   lines, which GitHub would show as separate lines:

   ```bash
   scripts/release_notes.sh v1.3.0 > /tmp/notes.md && cat /tmp/notes.md
   ```

4. After the maintainer's OK, publish. This also makes the tag:

   ```bash
   gh release create v1.3.0 --target "$(git rev-parse HEAD)" --title v1.3.0 --notes-file /tmp/notes.md
   ```

5. Check that a build has the version:

   ```bash
   git fetch --tags && go run -buildvcs=true ./cmd/hive version   # 1.3.0
   ```

   From 2.0.0 on, Go accepts the tag only once the module path in `go.mod` ends in `/v2`. Until then
   this says `dev-<commit>`.

## Deploy

Back up `data/hub` first. From a clone:

```bash
git fetch --tags && git checkout v1.3.0 && ./hive hub up
```

From a compose file of your own, which builds from the git URL, find the tag's commit:

```bash
git fetch --tags && git rev-list -n 1 v1.3.0
```

Then change these three together:

```yaml
services:
  hub:
    build:
      context: https://github.com/william-dwe/hivellama.git#<the 40-character commit>
      args:
        HIVE_VERSION: v1.3.0
    image: hivellama:v1.3.0
    pull_policy: build
```

Docker can't check that `HIVE_VERSION` belongs to the commit. For a commit that is not a release, take
the line out or use what `git describe --tags <commit>` prints, or the hub claims a release it is not.

Afterwards the dashboard shows the new version, and which workers to update and how.

## Roll back

Do the same with the previous tag. From a clone:

```bash
git checkout v1.3.0 && ./hive hub up
```

In a compose file, put back the previous commit, `HIVE_VERSION` and image name. Before v1.3.0 there are
no tags: go back to the commit that ran before, without `HIVE_VERSION`. Workers can stay as they are,
unless the changelog says otherwise.

## When a maintenance branch is needed

Only when an older version needs a fix while `main` already has changes that its users can't take
yet, such as a 2.0.0 in progress. Then make the branch `release-1.3` from the last `v1.3.x` tag, bring
the fix over from `main` with `git cherry-pick -x`, and release the next patch from that branch, with
`--latest=false` if a newer version is out. Until then, fix `main` and release from there.
