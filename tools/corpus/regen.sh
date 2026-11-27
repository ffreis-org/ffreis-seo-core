#!/usr/bin/env bash
#
# Rebuild testdata/corpus/ from real compiled website output.
#
# The corpus is real: every HTML fixture is produced by running
# ffreis-website-compiler over a website repo and its data repo at a named
# commit, the same way ffreis-workflows-website's website-quality-seo.yml does
# it in CI. Nothing here is hand-written, so a fixture cannot quietly drift
# into whatever shape makes a test pass. The one exception is the
# `jsonld-array-derived` case, which is mechanically derived from a real page
# and says so in the manifest.
#
# Disk discipline: all clones and all build output land in a cache directory
# that must NOT be on the projects disk (/media/ffreis/second), which has
# filled to zero bytes more than once. The script refuses to run if the
# resolved cache directory is under it. Only the curated, size-reduced
# fixtures are copied into the repo.
#
# Usage:
#   tools/corpus/regen.sh                 # rebuild every case
#   tools/corpus/regen.sh ffreis-flat     # rebuild one case
#   FFREIS_SEO_CORPUS_CACHE=/path ...     # override the cache directory
#   SKIP_FETCH=1 tools/corpus/regen.sh    # reuse existing clones (offline)
#
set -euo pipefail

# ── where things live ────────────────────────────────────────────────────────

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CORPUS_DIR="${REPO_ROOT}/testdata/corpus"
BASELINE_DIR="${REPO_ROOT}/testdata/python-baseline"

if [[ -n "${FFREIS_SEO_CORPUS_CACHE:-}" ]]; then
  CACHE="${FFREIS_SEO_CORPUS_CACHE}"
elif [[ -d "${HOME}/.cache-tier" ]]; then
  CACHE="${HOME}/.cache-tier/ffreis-seo-core-corpus"
else
  CACHE="${TMPDIR:-/tmp}/ffreis-seo-core-corpus"
fi

# A one-off cache directory on the projects disk is how that disk reached 468K
# free. Refuse rather than warn: a warning in a 200-line build log is not read.
case "$(readlink -m "${CACHE}")" in
  /media/ffreis/second/*)
    echo "refusing to cache clones and build output under /media/ffreis/second" >&2
    echo "  resolved cache: ${CACHE}" >&2
    echo "  set FFREIS_SEO_CORPUS_CACHE to a path on the cache tier instead" >&2
    exit 1
    ;;
esac

SRC="${CACHE}/src"
BUILD="${CACHE}/build"
mkdir -p "${SRC}" "${BUILD}"

# ── pinned upstream refs ─────────────────────────────────────────────────────

# The compiler ref the SEO workflow defaults to on ffreis-workflows-website
# origin/main. The four gated sites do not override compiler-ref, and the
# workflow SHAs three of them pin predate that input entirely — see
# testdata/corpus/README.md, "What CI does differently".
COMPILER_REPO="git@github.com:FelipeFuhr/ffreis-website-compiler.git"
COMPILER_REF="v1.1.2"

SHARED_JS_REPO="git@github.com:FelipeFuhr/ffreis-web-forms.git"
SHARED_JS_REF="main"

PYTHON="${PYTHON:-python3}"

# ── helpers ──────────────────────────────────────────────────────────────────

log() { printf '==> %s\n' "$*" >&2; }

# base_url <case> — read it from tools/corpus/manifest.py, which is the one
# place a case's base URL is written down. A base URL that drifted between the
# build and the differential would turn every canonical finding into noise.
base_url() { "${PYTHON}" "${REPO_ROOT}/tools/corpus/manifest.py" --base-url "$1"; }

# clone_at <name> <url> <ref>  — shallow clone into the cache, idempotent.
clone_at() {
  local name="$1" url="$2" ref="$3" dir="${SRC}/$1"
  if [[ -d "${dir}/.git" && -n "${SKIP_FETCH:-}" ]]; then
    return 0
  fi
  if [[ -d "${dir}" ]]; then
    rm -rf "${dir:?}"
  fi
  log "clone ${name} @ ${ref}"
  git clone --quiet --depth 1 --branch "${ref}" "${url}" "${dir}"
}

# head_sha <name> — the commit a clone is parked on.
head_sha() {
  local dir="${SRC}/$1"
  git --git-dir="${dir}/.git" rev-parse HEAD
}

# stage_website <case> <website-clone> — a throwaway copy of the website repo
# to inject data into, because the real checkout must stay untouched.
stage_website() {
  local case_name="$1" website="$2"
  local dest="${BUILD}/${case_name}/website"
  rm -rf "${BUILD:?}/${case_name:?}"
  mkdir -p "$(dirname "${dest}")"
  cp -a "${SRC}/${website}" "${dest}"
  rm -rf "${dest:?}/.git" "${dest:?}/dist"
  echo "${dest}"
}

# inject_data <website-dir> <data-clone> <lang>
#
# Mirrors the "Inject data and build" step of website-quality-seo.yml: a
# multi-locale data repo layers data/shared/site.d over data/<lang>/site.d and
# takes data/<lang>/site.yaml; a flat repo uses site.d + site.yaml at its root.
inject_data() {
  local website="$1" data="${SRC}/$2" lang="${3:-en}"
  mkdir -p "${website}/src/data/site.d"
  if [[ -d "${data}/data/${lang}/site.d" ]]; then
    if [[ -d "${data}/data/shared/site.d" ]]; then
      cp -r "${data}/data/shared/site.d/." "${website}/src/data/site.d/"
    fi
    cp -r "${data}/data/${lang}/site.d/." "${website}/src/data/site.d/"
    cp "${data}/data/${lang}/site.yaml" "${website}/src/data/"
  elif [[ -d "${data}/site.d" ]]; then
    cp -r "${data}/site.d/." "${website}/src/data/site.d/"
    cp "${data}/site.yaml" "${website}/src/data/"
  else
    echo "no site data in ${data} for lang '${lang}'" >&2
    exit 1
  fi
}

# inject_shared_js <website-dir> <file>...
#
# The deployer and each site's own Makefile copy a named allow-list of shared
# scripts into src/assets/js before building. website-quality-seo.yml has the
# same input but none of the four gated sites passes it, which is why two of
# them cannot build in the SEO gate at all; see the README.
inject_shared_js() {
  local website="$1"
  shift
  mkdir -p "${website}/src/assets/js"
  local f
  for f in "$@"; do
    cp "${SRC}/shared-js/${f}" "${website}/src/assets/js/"
  done
}

# build <website-dir> <out-dir> [extra build-static flags...]
build() {
  local website="$1" out="$2"
  shift 2
  mkdir -p "${out}"
  local logfile="${out}.build.log"
  log "build $(basename "$(dirname "${website}")") -> ${out}"
  # The compiler logs one INFO line per generated page to stderr, which buries
  # the one line that matters when a build fails. Keep the log, show it only
  # when the build did not succeed.
  if ! go -C "${SRC}/compiler" run ./cmd/build-static \
      -website-root "${website}" -out "${out}" "$@" >"${logfile}" 2>&1; then
    cat "${logfile}" >&2
    return 1
  fi
}

# ── fixture reduction ────────────────────────────────────────────────────────

# A compiled page from this fleet is 50-80 KB, nearly all of it inlined CSS,
# inlined JS and body markup. Committing 25 of those verbatim would make the
# corpus 2 MB of material no check reads.
#
# reduce() therefore replaces three things with a byte-count marker:
#   · the inner text of every <style>
#   · the inner text of every <script> that is not application/ld+json
#   · everything between <body...> and </body>
#
# Nothing else is touched. ld+json bodies, <title>, every <meta> and every
# <link> survive byte for byte, which is the entire surface either
# implementation reads. verify_reduction() proves it per file rather than
# asserting it.
reduce_html() {
  "${PYTHON}" "${REPO_ROOT}/tools/corpus/reduce.py" "$1" "$2"
}

# verify_reduction <full-dist> <reduced-dist> <base-url>
#
# Two independent checks, because they fail on different things:
#   · the five archived Python checkers must report identically on both trees,
#     which catches anything the body contributed (the Python collectors keep
#     the LAST matching tag, so a body-level duplicate does change their answer)
#   · the head of each reduced file must equal the head of the original with
#     only style/script bodies substituted, which is what guarantees the Go
#     side cannot change: every check in pkg/seorules reads head elements only
#     and takes the FIRST match.
verify_reduction() {
  local full="$1" reduced="$2" base="$3"
  "${PYTHON}" "${REPO_ROOT}/tools/corpus/verify_reduction.py" \
    --full "${full}" --reduced "${reduced}" --base-url "${base}" \
    --baseline "${BASELINE_DIR}"
}

# curate <case> <dist> <base-url> <relpath>...
#
# Copy the named files out of a built dist into the corpus, reducing HTML on
# the way, then verify the reduction against the untouched dist.
curate() {
  local case_name="$1" dist="$2" base="$3"
  shift 3
  local dest="${CORPUS_DIR}/${case_name}"
  rm -rf "${dest:?}"
  mkdir -p "${dest}"
  local rel
  for rel in "$@"; do
    if [[ ! -f "${dist}/${rel}" ]]; then
      echo "case ${case_name}: ${rel} is not in the built dist" >&2
      exit 1
    fi
    mkdir -p "${dest}/$(dirname "${rel}")"
    case "${rel}" in
      *.html) reduce_html "${dist}/${rel}" "${dest}/${rel}" ;;
      *) cp "${dist}/${rel}" "${dest}/${rel}" ;;
    esac
  done
  verify_reduction "${dist}" "${dest}" "${base}"
  log "curated ${case_name}: $# file(s)"
}

# ── the cases ────────────────────────────────────────────────────────────────

want() { [[ ${#WANTED[@]} -eq 0 ]] || printf '%s\n' "${WANTED[@]}" | grep -qx "$1"; }

fetch_common() {
  clone_at compiler "${COMPILER_REPO}" "${COMPILER_REF}"
  clone_at shared-js "${SHARED_JS_REPO}" "${SHARED_JS_REF}"
}

case_ffreis_flat() {
  clone_at ffreis-website git@github.com:FelipeFuhr/ffreis-website.git main
  clone_at ffreis-website-data git@github.com:FelipeFuhr/ffreis-website-data.git main
  local w
  w="$(stage_website ffreis-flat ffreis-website)"
  inject_data "${w}" ffreis-website-data en
  inject_shared_js "${w}" ffreis-ask.js ffreis-web-forms.js
  build "${w}" "${BUILD}/ffreis-flat/dist"
  curate ffreis-flat "${BUILD}/ffreis-flat/dist" "$(base_url ffreis-flat)" \
    index.html about.html 404.html post.html sitemap.xml robots.txt
}

case_ffreis_deployed_clean() {
  clone_at ffreis-website git@github.com:FelipeFuhr/ffreis-website.git main
  clone_at ffreis-website-data git@github.com:FelipeFuhr/ffreis-website-data.git main
  local w lang
  # One build per language, each with -clean-urls, then merged under the
  # language prefixes CloudFront serves them from. This is the shape the
  # deployer ships and therefore the shape a zip of the live site has.
  rm -rf "${BUILD:?}/ffreis-deployed-clean/dist"
  for lang in en pt; do
    w="$(stage_website "ffreis-deployed-clean-${lang}" ffreis-website)"
    inject_data "${w}" ffreis-website-data "${lang}"
    inject_shared_js "${w}" ffreis-ask.js ffreis-web-forms.js
    build "${w}" "${BUILD}/ffreis-deployed-clean/dist/${lang}" -clean-urls
  done
  curate ffreis-deployed-clean "${BUILD}/ffreis-deployed-clean/dist" "$(base_url ffreis-deployed-clean)" \
    en/index.html en/about/index.html pt/index.html pt/about/index.html
}

case_flemming_flat() {
  clone_at flemming-website git@github.com:FelipeFuhr/flemming-website.git main
  clone_at flemming-data git@github.com:FelipeFuhr/flemming-data.git main
  local w
  w="$(stage_website flemming-flat flemming-website)"
  inject_data "${w}" flemming-data pt
  inject_shared_js "${w}" ffreis-ask.js
  build "${w}" "${BUILD}/flemming-flat/dist"
  curate flemming-flat "${BUILD}/flemming-flat/dist" "$(base_url flemming-flat)" \
    index.html cqe.html 404.html sitemap.xml robots.txt
}

case_flemming_wrong_base() {
  # The same bytes as flemming-flat, audited against the apex host rather than
  # the www host. Both spellings are live in the fleet, so this is a realistic
  # one-character base-url mistake — and it is the only case in the corpus
  # that exercises the off-site canonical and off-site <loc> paths at all,
  # because every correctly built site agrees with its own base URL.
  if [[ ! -f "${CORPUS_DIR}/flemming-flat/index.html" ]]; then
    case_flemming_flat
  fi
  local dest="${CORPUS_DIR}/flemming-wrong-base"
  rm -rf "${dest:?}"
  mkdir -p "${dest}"
  cp -a "${CORPUS_DIR}/flemming-flat/." "${dest}/"
  log "copied flemming-wrong-base from flemming-flat ($(base_url flemming-wrong-base))"
}

case_petlook_flat() {
  clone_at petlook-website git@github.com:FelipeFuhr/petlook-website.git main
  clone_at petlook-data git@github.com:FelipeFuhr/petlook-data.git main
  local w
  w="$(stage_website petlook-flat petlook-website)"
  inject_data "${w}" petlook-data pt
  build "${w}" "${BUILD}/petlook-flat/dist"
  curate petlook-flat "${BUILD}/petlook-flat/dist" "$(base_url petlook-flat)" \
    index.html about.html contact.html 404.html robots.txt
}

case_casaboa_flat() {
  clone_at casaboa-website git@github.com:FelipeFuhr/casaboa-website.git main
  clone_at casaboa-data git@github.com:FelipeFuhr/casaboa-data.git main
  local w
  w="$(stage_website casaboa-flat casaboa-website)"
  inject_data "${w}" casaboa-data ""
  build "${w}" "${BUILD}/casaboa-flat/dist" -allow-blanket-robots-disallow
  curate casaboa-flat "${BUILD}/casaboa-flat/dist" "$(base_url casaboa-flat)" \
    index.html robots.txt
}

case_knowalchemy_graph() {
  # Not one of the four sites the SEO workflow gates. It is here because it is
  # the only site in the fleet whose compiled output uses the @graph form of
  # JSON-LD, which is half of the first divergence the port claims to fix. A
  # synthetic @graph page would prove nothing about real output.
  clone_at knowalchemy-website git@github.com:FelipeFuhr/knowalchemy-website.git main
  local w
  w="$(stage_website knowalchemy-graph knowalchemy-website)"
  inject_shared_js "${w}" ffreis-ask.js
  build "${w}" "${BUILD}/knowalchemy-graph/dist"
  curate knowalchemy-graph "${BUILD}/knowalchemy-graph/dist" "$(base_url knowalchemy-graph)" \
    index.html sitemap.xml robots.txt
}

case_jsonld_array_derived() {
  # DERIVED, not compiled. No site in this fleet emits the array form of
  # JSON-LD — every page uses one <script> per entity — so the array half of
  # the first documented divergence has no real fixture to stand on. This case
  # takes flemming's real home page and collapses its real ld+json blocks into
  # the single array the README calls "the normal way" to declare an
  # Organization and a WebSite together. Every byte of JSON is real; only the
  # nesting is ours, and the manifest records that.
  if [[ ! -f "${CORPUS_DIR}/flemming-flat/index.html" ]]; then
    case_flemming_flat
  fi
  local dest="${CORPUS_DIR}/jsonld-array-derived"
  rm -rf "${dest:?}"
  mkdir -p "${dest}"
  "${PYTHON}" "${REPO_ROOT}/tools/corpus/derive_array.py" \
    "${CORPUS_DIR}/flemming-flat/index.html" "${dest}/index.html"
  log "derived jsonld-array-derived from flemming-flat/index.html"
}

# ── manifest ─────────────────────────────────────────────────────────────────

write_manifest() {
  log "writing manifest"
  "${PYTHON}" "${REPO_ROOT}/tools/corpus/manifest.py" \
    --corpus "${CORPUS_DIR}" \
    --src "${SRC}" \
    --compiler-ref "${COMPILER_REF}" \
    --compiler-sha "$(head_sha compiler)"
}

# ── main ─────────────────────────────────────────────────────────────────────

WANTED=("$@")

if [[ ! -d "${BASELINE_DIR}" ]]; then
  echo "testdata/python-baseline is missing; run tools/python-baseline/extract.py first" >&2
  exit 1
fi

fetch_common

if want ffreis-flat; then case_ffreis_flat; fi
if want ffreis-deployed-clean; then case_ffreis_deployed_clean; fi
if want flemming-flat; then case_flemming_flat; fi
if want flemming-wrong-base; then case_flemming_wrong_base; fi
if want petlook-flat; then case_petlook_flat; fi
if want casaboa-flat; then case_casaboa_flat; fi
if want knowalchemy-graph; then case_knowalchemy_graph; fi
if want jsonld-array-derived; then case_jsonld_array_derived; fi

write_manifest

log "done. cache: ${CACHE}"
log "verify with: go test ./pkg/seorules -run TestPythonDifferential -v"
