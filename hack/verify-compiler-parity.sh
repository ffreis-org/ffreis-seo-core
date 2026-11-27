#!/usr/bin/env bash
#
# verify-compiler-parity.sh — detect drift between this library's lifted
# packages and ffreis-website-compiler, the repo they were lifted out of.
#
# ── Why this exists, and why the obvious checks do not work ──────────────────
#
# Four packages here (pkg/outputcheck, pkg/conventions, pkg/linkcheck,
# pkg/sitemap) were lifted verbatim from ffreis-website-compiler's internal/.
# The compiler kept developing afterwards. By 2026-11, two of the four were
# BEHIND their own source: pkg/linkcheck had lost a whole parameter (compiler
# PR #167) and pkg/conventions a whole rule (#165), and pkg/conventions' own
# remediation advice still told a reader to do something the compiler had
# reverted because following it publishes an indexing leak (#159).
#
# Neither repo's own test suite can see any of that, and it is worth being
# precise about why, because both of the natural checks are vacuous:
#
#   * Running THIS repo's suite proves nothing. Its tests are the ones that
#     were lifted; they test the lifted behaviour and are satisfied by it.
#
#   * Running the COMPILER's suite after it adopts these packages proves
#     nothing either. Every test for these packages lives INSIDE the package,
#     so deleting internal/conventions deletes exactly the tests that could
#     have failed. A full four-package swap measured 914 test results -> 723
#     with zero failures — a result any library at all would have produced.
#
# So this script runs two checks, and they catch different things.
#
#   PART 1 — the inverse test run. Take the compiler's own UNCHANGED _test.go
#   files, rewrite only the import line, and compile and run them against the
#   packages here. A lost parameter becomes a compile error; a missing rule
#   becomes a compile error; changed behaviour becomes a failure. This is the
#   primary evidence, and "DOES NOT COMPILE" is its most important finding: it
#   means an API this library publishes is behind the one the compiler is
#   written against, so the compiler cannot adopt the package at all.
#
#   PART 2 — the upstream-change ledger. A test only catches drift somebody
#   wrote a test for, and #159 was byte-visible for three weeks while every
#   test stayed green precisely because no test asserted on a remediation
#   string. So hack/compiler-parity-baseline.txt records the SHA-256 of each
#   lifted file as it stood in the compiler at the commit this library was last
#   reconciled against, and part 2 re-hashes the compiler's current files.
#
#   Hashing upstream rather than diffing the two trees is deliberate. These
#   files are NOT byte-identical any more and never will be: this module has
#   one tokenizer in pkg/htmlscan where the compiler keeps a private copy
#   inside internal/conventions, so pkg/conventions calls htmlscan.Tokenize
#   where the compiler calls tokenizeHTML, and rules_html.go delegates several
#   head accessors that the compiler spells out locally. A diff-and-normalise
#   check would need a rewrite table elaborate enough to hide real drift inside
#   it. Hashing upstream needs no normalisation at all, catches comment-only
#   changes, and makes updating the baseline a deliberate act that records
#   "somebody looked at this".
#
# ── Usage ───────────────────────────────────────────────────────────────────
#
#   hack/verify-compiler-parity.sh                 # against the compiler's main
#   hack/verify-compiler-parity.sh v1.4.0          # against a tag or any ref
#   hack/verify-compiler-parity.sh main --update-baseline
#                                                  # after porting: re-record
#   KEEP=1 hack/verify-compiler-parity.sh          # leave the scratch tree
#
# Requires `gh` with read access to ffreis-org/ffreis-website-compiler. The
# compiler is read over the API on purpose: its shared checkout is routinely on
# a detached HEAD with uncommitted work, so nothing here may check it out.
#
# Scratch lives under TMPDIR, never under /media/ffreis/second, which holds
# source checkouts only and has filled to zero bytes more than once.
#
set -uo pipefail

COMPILER_REPO="${COMPILER_REPO:-ffreis-org/ffreis-website-compiler}"
MODULE="github.com/ffreis-org/ffreis-seo-core"

REF="main"
UPDATE=0
for arg in "$@"; do
  case "$arg" in
    --update-baseline) UPDATE=1 ;;
    -*) echo "unknown flag: $arg" >&2; exit 2 ;;
    *) REF="$arg" ;;
  esac
done

ROOT="$(git rev-parse --show-toplevel)" || { echo "not in a git repo" >&2; exit 2; }
BASELINE="$ROOT/hack/compiler-parity-baseline.txt"

command -v gh >/dev/null || { echo "gh is required" >&2; exit 2; }
command -v go >/dev/null || { echo "go is required" >&2; exit 2; }

WORK="$(mktemp -d "${TMPDIR:-/tmp}/seo-core-parity.XXXXXX")"
case "$WORK" in
  /media/ffreis/second/*) echo "refusing to work under the projects disk: $WORK" >&2; exit 2 ;;
esac
cleanup() { [ -n "${KEEP:-}" ] || rm -rf "$WORK"; }
trap cleanup EXIT

SRC="$WORK/compiler"
LIB="$WORK/lib"
mkdir -p "$SRC" "$LIB"

# ── the four lifted packages: compiler dir -> this module's package ─────────
# Only the import line is rewritten for these. This is the primary evidence.
LIFTED="outputcheck conventions linkcheck sitemap"

# ── the extracted tokenizer ─────────────────────────────────────────────────
# internal/conventions/htmlscan{,_test}.go became pkg/htmlscan when a second
# rule corpus needed it. Reported separately and labelled, because it needs an
# unexported->exported rename as well as the import rewrite, and a rewrite that
# large is weaker evidence than an unmodified file.
HTMLSCAN_RENAMES='
  s#^package conventions$#package htmlscan#
  s#\btokenizeHTML\b#Tokenize#g
  s#\bhtmlTag\b#Tag#g
  s#\belementIDs\b#ElementIDs#g
  s#\blabelTargets\b#LabelTargets#g
  s#\btokenRefs\b#TokenRefs#g
'

fetch_file() { gh api "repos/$COMPILER_REPO/contents/$1?ref=$REF" --jq '.content' 2>/dev/null | base64 -d; }

resolve_ref() { gh api "repos/$COMPILER_REPO/commits/$REF" --jq '.sha' 2>/dev/null; }

list_pkg_files() {
  gh api "repos/$COMPILER_REPO/git/trees/$REF?recursive=1" \
    --jq ".tree[] | select(.type==\"blob\") | select(.path | startswith(\"$1/\")) | .path" 2>/dev/null
}

rewrite_imports() { sed -e "s#\"ffreis-website-compiler/internal/\([a-z]*\)\"#\"$MODULE/pkg/\1\"#g"; }

# commits_touching <repo-path> <since-iso8601> — the commits that changed this
# file after the recorded baseline, newest first. This is what turns "something
# drifted" into "port these PRs".
#
# Bounded by the baseline commit's DATE rather than by walking back to its sha:
# the baseline commit need not have touched this particular file, so a
# stop-at-sha scan would run past it and list the file's whole history.
commits_touching() {
  gh api "repos/$COMPILER_REPO/commits?path=$1&sha=$REF&since=$2&per_page=30" \
    --jq '.[] | "\(.sha[0:9]) \(.commit.message | split("\n")[0])"' 2>/dev/null
}

# commit_date <sha> — the committer date, for use as a `since` bound.
commit_date() { gh api "repos/$COMPILER_REPO/commits/$1" --jq '.commit.committer.date' 2>/dev/null; }

REF_SHA="$(resolve_ref)"
[ -n "$REF_SHA" ] || { echo "cannot resolve $COMPILER_REPO@$REF — is gh authenticated?" >&2; exit 2; }

echo "== compiler-parity"
echo "   compiler: $COMPILER_REPO@$REF (${REF_SHA:0:9})"
echo "   library:  $(git -C "$ROOT" rev-parse --short HEAD) on $(git -C "$ROOT" rev-parse --abbrev-ref HEAD)"
echo "   scratch:  $WORK"
echo

# ── stage: this module at HEAD, and the compiler's mapped files ────────────
git -C "$ROOT" archive HEAD | tar -x -C "$LIB" || exit 2

for pkg in $LIFTED; do
  mkdir -p "$SRC/internal/$pkg"
  while read -r p; do
    [ -n "$p" ] || continue
    fetch_file "$p" > "$SRC/$p"
  done < <(list_pkg_files "internal/$pkg")
done

status=0

# ═══ PART 1: the compiler's own tests, run against this library ════════════
echo "── part 1: the compiler's unchanged tests, compiled against pkg/ ─────"
echo

# run_pkg_tests <label> <package dir under pkg/> <note>
run_pkg_tests() {
  local label="$1" dir="$2" note="$3" out rc
  out="$WORK/$label.out"
  ( cd "$LIB" && go test -count=1 -v "./pkg/$dir/" ) > "$out" 2>&1
  rc=$?

  # Subtests print "=== RUN   TestX/sub" at column 0 but "    --- PASS" indented,
  # so counting must treat the two consistently or it under-reports passes.
  local funcs tests pass fail
  funcs=$(grep '^=== RUN' "$out" | grep -vc '/')
  tests=$(grep -c '^=== RUN' "$out")
  pass=$(grep -cE '^[[:space:]]*--- PASS' "$out")
  fail=$(grep -cE '^[[:space:]]*--- FAIL' "$out")

  if [ "$tests" -eq 0 ] && [ "$rc" -ne 0 ]; then
    printf '  %-12s DOES NOT COMPILE%s\n' "$label" "$note"
    sed -n '1,25p' "$out" | sed 's/^/      /'
    status=1
  elif [ "$rc" -ne 0 ]; then
    printf '  %-12s %d/%d pass, %d FAIL  (%d test funcs)%s\n' \
      "$label" "$pass" "$tests" "$fail" "$funcs" "$note"
    grep -E '^[[:space:]]*--- FAIL' "$out" | sed 's/^/      /'
    status=1
  else
    printf '  %-12s %d/%d pass  (%d test funcs, %d with subtests)%s\n' \
      "$label" "$pass" "$tests" "$funcs" "$((tests - funcs))" "$note"
  fi
}

for pkg in $LIFTED; do
  dst="$LIB/pkg/$pkg"
  [ -d "$dst" ] || { echo "  $pkg: NO SUCH PACKAGE in this module"; status=1; continue; }

  # Swap this library's tests out for the compiler's. Its own extra tests are
  # removed for the run on purpose: the question part 1 answers is what the
  # COMPILER's suite says about this code, not what ours does.
  rm -f "$dst"/*_test.go
  n=0
  for f in "$SRC/internal/$pkg"/*_test.go; do
    [ -e "$f" ] || continue
    base="$(basename "$f")"
    case "$pkg/$base" in conventions/htmlscan*) continue ;; esac  # -> pkg/htmlscan
    rewrite_imports < "$f" > "$dst/$base"
    n=$((n + 1))
  done
  [ "$n" -gt 0 ] || { printf '  %-12s no test files upstream\n' "$pkg"; continue; }
  run_pkg_tests "$pkg" "$pkg" "  [$n file(s), import line only]"
done

# The extracted tokenizer, with the rename table declared at the top of this
# script applied. head.go stays: it is this module's own and nothing upstream
# tests it, but removing it would leave the package half-built.
if [ -d "$LIB/pkg/htmlscan" ]; then
  fetch_file "internal/conventions/htmlscan_test.go" > "$SRC/internal/conventions/htmlscan_test.go"
  rm -f "$LIB/pkg/htmlscan"/*_test.go
  sed -e "$HTMLSCAN_RENAMES" "$SRC/internal/conventions/htmlscan_test.go" \
    > "$LIB/pkg/htmlscan/htmlscan_test.go"
  run_pkg_tests "htmlscan" "htmlscan" "  [rename shim applied — secondary]"
fi

# ═══ PART 2: the upstream-change ledger ════════════════════════════════════
echo
echo "── part 2: has any lifted file changed upstream since the baseline? ──"
echo

NEW_BASELINE="$WORK/baseline.txt"
{
  echo "# compiler-parity baseline — see hack/verify-compiler-parity.sh"
  echo "#"
  echo "# SHA-256 of each lifted file AS IT STANDS IN THE COMPILER at the commit"
  echo "# this library was last reconciled against. These are NOT hashes of the"
  echo "# files in this repo: the two trees are not byte-identical (pkg/htmlscan"
  echo "# is extracted here), so hashing upstream is what lets the check work"
  echo "# with no normalisation table to hide drift inside."
  echo "#"
  echo "# Regenerate ONLY after porting the upstream change and citing its PR:"
  echo "#   hack/verify-compiler-parity.sh main --update-baseline"
  echo "ref $COMPILER_REPO $REF_SHA"
} > "$NEW_BASELINE"

BASE_SHA=""
BASE_DATE=""
if [ -f "$BASELINE" ]; then
  BASE_SHA="$(awk '$1 == "ref" { print $3 }' "$BASELINE")"
  [ -n "$BASE_SHA" ] && BASE_DATE="$(commit_date "$BASE_SHA")"
fi

hash_of() { sha256sum "$1" | cut -d' ' -f1; }
baseline_hash_for() { awk -v p="$1" '$1 == "file" && $2 == p { print $3 }' "$BASELINE" 2>/dev/null; }

tracked_paths() {
  for pkg in $LIFTED; do
    for f in "$SRC/internal/$pkg"/*.go; do
      [ -e "$f" ] || continue
      echo "internal/$pkg/$(basename "$f")"
    done
  done
  echo "internal/conventions/htmlscan.go"
  echo "internal/conventions/htmlscan_test.go"
}

changed=0
while read -r p; do
  [ -e "$SRC/$p" ] || fetch_file "$p" > "$SRC/$p"
  h="$(hash_of "$SRC/$p")"
  echo "file $p $h" >> "$NEW_BASELINE"

  if [ ! -f "$BASELINE" ]; then continue; fi
  want="$(baseline_hash_for "$p")"
  if [ -z "$want" ]; then
    printf '  %-45s NEW UPSTREAM — not in the baseline\n' "$p"
    changed=1; status=1
  elif [ "$want" != "$h" ]; then
    printf '  %-45s CHANGED UPSTREAM\n' "$p"
    if [ -n "$BASE_DATE" ]; then
      while read -r line; do
        [ -n "$line" ] && printf '        %s\n' "$line"
      done < <(commits_touching "$p" "$BASE_DATE")
    fi
    changed=1; status=1
  fi
done < <(tracked_paths | sort -u)

if [ ! -f "$BASELINE" ]; then
  echo "  no baseline recorded yet"
elif [ "$changed" -eq 0 ]; then
  echo "  every lifted file is unchanged upstream since ${BASE_SHA:0:9}"
fi

# Anything the compiler has that this module does not is a straight gap.
for pkg in $LIFTED; do
  for f in "$SRC/internal/$pkg"/*.go; do
    [ -e "$f" ] || continue
    base="$(basename "$f")"
    case "$pkg/$base" in conventions/htmlscan*) continue ;; esac
    [ -f "$ROOT/pkg/$pkg/$base" ] || {
      printf '  %-45s ABSENT from this module\n' "internal/$pkg/$base"; status=1; }
  done
done

if [ "$UPDATE" -eq 1 ]; then
  cp "$NEW_BASELINE" "$BASELINE"
  echo
  echo "  baseline rewritten at ${REF_SHA:0:9} — commit it with the port it records"
  status=0
fi

echo
if [ "$status" -eq 0 ]; then
  echo "== in parity with $COMPILER_REPO@$REF"
else
  echo "== DRIFT against $COMPILER_REPO@$REF — see above"
  echo "   Per AGENTS.md a change to a lifted package lands HERE first and the"
  echo "   compiler consumes it by pinned tag, so drift means that was bypassed."
  echo "   Port the compiler's change, cite its PR in the commit, then re-run"
  echo "   with --update-baseline in the same change."
fi
exit "$status"
