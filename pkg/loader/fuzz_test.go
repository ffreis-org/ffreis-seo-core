package loader

import (
	"bytes"
	"os"
	"path"
	"strings"
	"sync"
	"testing"
)

// Fuzzing the product's front door.
//
// FromZip is the one function in this module that is handed bytes chosen by a
// stranger, so every claim the README makes about it is asserted here against
// arbitrary input rather than against the archives a test author thought to
// write. The four claims, in the order they are checked below:
//
//  1. it never panics;
//  2. it never writes to the filesystem — the target runs with the process
//     working directory inside an empty sandbox and asserts it is still empty;
//  3. no returned Route escapes the archive root, in any of the spellings an
//     escape is written in (`..`, a leading `/`, a backslash, a drive letter);
//  4. it terminates inside the limits it was given — page count, per-page
//     bytes and total bytes, all measured on what came back rather than on
//     what a header claimed.
//
// The committed seed corpus lives in testdata/fuzz/FuzzFromZip and was written
// by a generator rather than by hand, because the interesting inputs are
// binary: real archives carrying traversal names in every form, a deflate bomb
// with an honest header and the same bomb with a lying one, an impossible
// declared size that makes the cheap signed pre-check unusable, more pages than
// the cap, duplicate entries, non-regular entries, non-UTF8 and NUL-bearing
// entry names, nesting, and empty, truncated and non-archive bytes.

// fuzzLimits are deliberately far below [DefaultLimits]. The limit *logic* is
// the same at any size, and small numbers keep a mutated input from costing a
// second of inflation — which at fuzzing rates is the difference between
// exploring the parser and exploring nothing.
var fuzzLimits = Limits{
	MaxFiles:      8,
	MaxFileBytes:  64 << 10,
	MaxTotalBytes: 256 << 10,
}

// maxFuzzArchive bounds the work a single input can ask for. Deflate's maximum
// ratio is about 1032:1, so 16 KiB of input cannot ask for more than ~16 MiB of
// inflation even before the limits refuse it.
const maxFuzzArchive = 16 << 10

// sandbox is created once per fuzz worker process rather than per input: the
// assertion needs a directory that FromZip could plausibly write into, not a
// fresh one each time, and a mkdir per execution would dominate the run.
var sandbox = sync.OnceValue(func() string {
	dir, err := os.MkdirTemp("", "loader-fuzz-sandbox-")
	if err != nil {
		panic(err)
	}
	return dir
})

func FuzzFromZip(f *testing.F) {
	// The seed corpus on disk carries the interesting archives. These two are
	// here because they are the inputs a reader of this file should see first:
	// nothing at all, and something that only looks like a zip.
	f.Add([]byte(nil))
	f.Add([]byte("PK\x03\x04"))

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > maxFuzzArchive {
			t.Skip("larger than maxFuzzArchive")
		}
		dir := sandbox()
		t.Chdir(dir)

		for _, tc := range []struct {
			label string
			opts  Options
		}{
			{"tight limits", Options{Limits: fuzzLimits}},
			{"declared languages", Options{Langs: []string{"en", "pt"}, Limits: fuzzLimits}},
		} {
			site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), tc.opts)
			assertZipResult(t, tc.label, site, err, fuzzLimits)
		}

		// One pass under the shipped limits, because the constants the product
		// actually runs with are the ones a regression would be found under.
		// Only for small inputs: a 16 KiB archive can ask for 16 MiB of
		// inflation under an 8 MiB per-page cap, and paying that on every
		// execution buys nothing the tight pass has not already covered.
		if len(raw) <= 2<<10 {
			site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
			assertZipResult(t, "default limits", site, err, DefaultLimits)
		}

		// Claim 2: nothing was written. The loader decompresses into memory and
		// the engine performs no IO, so there is no path to traverse out of —
		// which is only true as long as nobody adds an extraction step.
		assertSandboxEmpty(t, dir)
	})
}

func assertZipResult(t *testing.T, label string, site Site, err error, lim Limits) {
	t.Helper()
	targets := site.Targets
	if err != nil {
		// A refusal must not also hand back a partial corpus: auditing the
		// readable half of an archive that was built to escape would report on
		// a site that is not the one submitted. The sitemap is held to the
		// same line — a refused archive that still yielded sitemap.xml would
		// let a corpus check run against an input the loader rejected.
		if targets != nil {
			t.Errorf("%s: refused with %v but still returned %d targets", label, err, len(targets))
		}
		if site.Sitemap != nil {
			t.Errorf("%s: refused with %v but still returned %d sitemap bytes", label, err, len(site.Sitemap))
		}
		return
	}
	// A sitemap that came back must respect the same per-file cap as a page.
	if n := int64(len(site.Sitemap)); n > lim.MaxFileBytes {
		t.Errorf("%s: sitemap is %d bytes, over the %d-byte cap", label, n, lim.MaxFileBytes)
	}
	if len(targets) == 0 {
		t.Errorf("%s: returned no error and no pages; an archive with no HTML must report ErrNoPages", label)
		return
	}
	if len(targets) > lim.MaxFiles {
		t.Errorf("%s: returned %d pages, over the %d-page cap", label, len(targets), lim.MaxFiles)
	}
	var total int64
	for _, tg := range targets {
		if int64(len(tg.HTML)) > lim.MaxFileBytes {
			t.Errorf("%s: route %q is %d bytes, over the %d-byte page limit",
				label, tg.Route, len(tg.HTML), lim.MaxFileBytes)
		}
		total += int64(len(tg.HTML))
		if tg.Root != "" {
			t.Errorf("%s: route %q carries Root=%q — the zip path must never name a tree on disk",
				label, tg.Route, tg.Root)
		}
		assertRouteStaysInside(t, label, tg.Route)
	}
	if total > lim.MaxTotalBytes {
		t.Errorf("%s: returned %d bytes in total, over the %d-byte limit", label, total, lim.MaxTotalBytes)
	}
}

// assertRouteStaysInside checks the one property a traversal entry would break.
//
// A Route is what the engine, the report and any future consumer treat as this
// page's identity. If an entry named "../../etc/passwd.html" ever produced a
// Route, the archive would have succeeded in naming something outside itself
// even though nothing was extracted — so the refusal is asserted on the output,
// not on the error message that currently implements it.
func assertRouteStaysInside(t *testing.T, label, route string) {
	t.Helper()
	switch {
	case !strings.HasPrefix(route, "/"):
		t.Errorf("%s: route %q is not rooted", label, route)
	case strings.Contains(route, `\`):
		t.Errorf("%s: route %q kept a backslash — a Windows-built entry name was not normalised", label, route)
	case strings.Contains(route, "://"):
		t.Errorf("%s: route %q carries a URL scheme", label, route)
	case len(route) > 2 && route[2] == ':':
		t.Errorf("%s: route %q carries a drive letter", label, route)
	}
	for _, seg := range strings.Split(strings.Trim(route, "/"), "/") {
		if seg == ".." {
			t.Errorf("%s: route %q escapes the archive root", label, route)
			return
		}
	}
	if cleaned := path.Clean(route); !strings.HasPrefix(cleaned, "/") {
		t.Errorf("%s: route %q cleans to %q, which is not inside the archive root", label, route, cleaned)
	}
}

func assertSandboxEmpty(t *testing.T, dir string) {
	t.Helper()
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading the sandbox: %v", err)
	}
	if len(left) == 0 {
		return
	}
	names := make([]string, 0, len(left))
	for _, e := range left {
		names = append(names, e.Name())
	}
	// Leave the evidence in place; a crasher is worth more than a clean /tmp.
	t.Fatalf("FromZip wrote %v into %s — the intake path must never extract to disk", names, dir)
}
