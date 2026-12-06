# Installing the `seo` CLI

This repo is private (`ffreis-org/ffreis-seo-core`), so fetching it — as a
module, by `go install`, or as a transitive dependency of something else — is
not the public "just run `go install ...`" case. Two things have to be true
first: Go has to be told not to route the fetch through the public proxy and
checksum database, and git has to be able to authenticate the fetch itself.
This doc covers both, once, so the rest of the docs in this repo and in
`ffreis-seo-advisor` (which depends on this module) can link here instead of
re-explaining it.

## 1. Install

```bash
GOPRIVATE="github.com/ffreis-org/*" \
  go install github.com/ffreis-org/ffreis-seo-core/cmd/seo@v0.1.0
```

This installs the `seo` binary to `$(go env GOBIN)`, or `$(go env GOPATH)/bin`
if `GOBIN` is unset (typically `~/go/bin`) — make sure that directory is on
your `PATH`. Pin to the tag you actually want; `v0.1.0` is the current release
(`git tag -l` on this repo lists what exists).

From a checkout of this repo, `make install` does the same thing against the
checked-out source rather than a tagged module version:

```bash
make install   # go install ./cmd/seo
```

## 2. Why `GOPRIVATE` is needed

By default `go get`/`go install` resolve a module through `proxy.golang.org`
and verify it against `sum.golang.org`. Neither of those services can see a
private GitHub repo — the module simply isn't there — so without `GOPRIVATE`
the fetch either fails outright or, worse, `go` falls back to a direct VCS
fetch anyway but still tries to *verify* the result against the public sumdb
and fails there instead, with a less obvious error.

`GOPRIVATE` tells the Go toolchain that any module path matching the glob
should skip the proxy and the checksum database entirely and go straight to
git over HTTPS against the module's host. `github.com/ffreis-org/*` covers
both private repos in this product (this one and `ffreis-seo-advisor`) with
one setting, which is why it's a wildcard on the org rather than the repo.

Set it as an environment variable before any module operation — `go install`,
`go get`, `go mod tidy` — not just the install command above:

```bash
export GOPRIVATE="github.com/ffreis-org/*"
```

## 3. Auth: how the git fetch itself is authenticated

`GOPRIVATE` only stops Go from asking the public proxy. The underlying
`git clone`/`git fetch` of `https://github.com/ffreis-org/ffreis-seo-core`
still has to authenticate as someone with read access to the private repo —
Go does not supply a credential of its own. This fleet does not have a special
mechanism for that; it's the same git credential that already lets you `git
clone` this repo, applied to the same URL `go` fetches from. In practice that's
one of:

- **You already have `gh` authenticated** (`gh auth status`). Run
  `gh auth setup-git` once and git will use your `gh` session's token for any
  `github.com` HTTPS fetch, including the ones `go install` makes under the
  hood. This is the simplest option and needs no further configuration.
- **You clone over SSH already.** If your global git config rewrites
  `https://github.com/` to `git@github.com:` (or you've set `GOPRIVATE` with
  an `ssh://` form), an SSH key that has access to `ffreis-org` repos covers
  this the same way it covers `git clone`.
- **A personal access token**, scoped to read `ffreis-org` repos, wired the
  same way this fleet's CI wires its own read token
  (`FLEET_READ_TOKEN` — see below) — just with your own token instead of the
  CI's vaulted one:

  ```bash
  git config --global url."https://x-access-token:${YOUR_TOKEN}@github.com/ffreis-org/".insteadOf \
    "https://github.com/ffreis-org/"
  ```

  Never put a personal token in `FLEET_READ_TOKEN`'s place anywhere that's
  committed or shared — this is a local git config change, on your own
  machine, with your own token.

If none of that is set up and you're not a collaborator with read access to
`ffreis-org/ffreis-seo-core`, the fetch will fail regardless of `GOPRIVATE` —
that's expected: the repo is private by design (see the root `README.md`).

### How CI does the equivalent

This repo's own CI doesn't need any of this — it has no private dependencies
of its own. But `ffreis-seo-advisor`'s CI does (it depends on this module), and
it's the reference implementation for the git-config approach above. Its
workflows (`.github/workflows/lock-sync.yml`, `architecture.yml`, and the
`goprivate`/`GIT_AUTH_TOKEN` inputs on the shared `ffreis-workflows-go` jobs in
`devops-go-ci.yml`) all do exactly:

```bash
echo "GOPRIVATE=github.com/ffreis-org/*" >> "$GITHUB_ENV"
git config --global url."https://x-access-token:${FLEET_READ_TOKEN}@github.com/ffreis-org/".insteadOf \
  "https://github.com/ffreis-org/"
```

`FLEET_READ_TOKEN` is this fleet's vaulted, org-wide read PAT (see
`quality-kit`'s `/vault` and `/fleet-secrets` tooling) — it's provisioned as a
repo secret for CI jobs, not something a human exports locally. The mechanism
(`GOPRIVATE` + `git config url.insteadOf`) is the same one described for local
use above; only the token differs.
