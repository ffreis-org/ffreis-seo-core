package loader

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The archives FuzzFromZip explores, asserted individually.
//
// The fuzz target proves the four invariants hold for arbitrary bytes; these
// tests say what each named adversarial archive *does*, which is what a reader
// needs in order to change the loader without re-deriving the threat model. Two
// of them record behaviour that differs from what the README claims, marked
// DIVERGENCE and deliberately not fixed on this branch.

// rawArchive writes entries verbatim — any name, any mode, any declared size —
// because a well-behaved zip writer cannot produce the archives that matter.
func rawArchive(tb testing.TB, entries []zipEntry) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name}
		if e.mode == 0 {
			h.SetMode(0o644)
		} else {
			h.SetMode(e.mode)
		}
		stored := []byte(e.body)
		if e.deflate {
			var cb bytes.Buffer
			fw, err := flate.NewWriter(&cb, flate.BestCompression)
			if err != nil {
				tb.Fatal(err)
			}
			if _, err := fw.Write([]byte(e.body)); err != nil {
				tb.Fatal(err)
			}
			if err := fw.Close(); err != nil {
				tb.Fatal(err)
			}
			stored = cb.Bytes()
			h.Method = zip.Deflate
		} else {
			h.Method = zip.Store
		}
		h.CompressedSize64 = uint64(len(stored))
		h.UncompressedSize64 = uint64(len(e.body))
		if e.declareSize != nil {
			h.UncompressedSize64 = *e.declareSize
		}
		h.CRC32 = crc(e.body)
		w, err := zw.CreateRaw(h)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := w.Write(stored); err != nil {
			tb.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

type zipEntry struct {
	name        string
	body        string
	mode        fs.FileMode
	declareSize *uint64
	deflate     bool
}

func declared(v uint64) *uint64 { return &v }

func onePage(name string) zipEntry {
	return zipEntry{name: name, body: "<html><head><title>t</title></head><body>b</body></html>"}
}

// ───────────────────────────────────────── the claims that hold as written ──

// "loader.FromZip never extracts." Asserted by running with the process working
// directory inside an empty tree and checking nothing appeared — including for
// the archives most likely to make an extracting loader write somewhere: the
// traversal names, a bomb, and an entry whose name is a directory path.
func TestFromZipWritesNothingToTheFilesystem(t *testing.T) {
	sandbox := t.TempDir()
	t.Chdir(sandbox)

	archives := map[string][]byte{
		"traversal": rawArchive(t, []zipEntry{
			onePage("index.html"),
			onePage("../outside.html"),
		}),
		"backslash traversal": rawArchive(t, []zipEntry{
			onePage("index.html"),
			onePage(`..\..\outside.html`),
		}),
		"absolute path": rawArchive(t, []zipEntry{
			onePage("index.html"),
			onePage("/etc/passwd.html"),
		}),
		"deflate bomb": rawArchive(t, []zipEntry{
			{name: "index.html", body: strings.Repeat("x", 32<<20), deflate: true},
		}),
		"nested directories": rawArchive(t, []zipEntry{
			onePage(strings.Repeat("deep/", 50) + "index.html"),
		}),
		"valid site": rawArchive(t, []zipEntry{
			onePage("index.html"),
			onePage("about/index.html"),
		}),
	}

	for label, raw := range archives {
		t.Run(label, func(t *testing.T) {
			_, _ = FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
			left, err := os.ReadDir(sandbox)
			if err != nil {
				t.Fatal(err)
			}
			if len(left) != 0 {
				t.Fatalf("FromZip created %d entries in the working directory", len(left))
			}
		})
	}
}

// "size limits are enforced on bytes actually read rather than on the header's
// claim." The interesting case is not a header that over-declares — that is
// refused by the cheap pre-check — but one that *under*-declares, and one that
// declares a number no int64 can hold.
func TestFromZipEnforcesTheLimitOnBytesReadNotTheHeader(t *testing.T) {
	bomb := strings.Repeat("x", 4<<20) // 4 MiB, deflates to about 4 KiB

	// wantErr names which guard refused the entry, because that is the part a
	// change to the limit logic would silently move. "over the" is the cheap
	// header pre-check; "decompresses past" is the limit on bytes read.
	cases := []struct {
		name    string
		entry   zipEntry
		wantErr string
	}{
		{
			name:    "honest header over the limit",
			entry:   zipEntry{name: "index.html", body: bomb, deflate: true},
			wantErr: "over the", // refused before a byte is decompressed
		},
		{
			// archive/zip gets there first: its reader counts bytes handed out
			// and fails the moment they exceed the declared size, so an
			// under-declaring entry never reaches the loader's own limit.
			name: "header under-declares by six orders of magnitude",
			entry: zipEntry{name: "index.html", body: bomb, deflate: true,
				declareSize: declared(1)},
			wantErr: "not a valid zip file",
		},
		{
			// This is the one input where the loader's own limit is the only
			// guard in the stack, and so the reason readCapped must not be
			// "simplified" into a trust of the header: int64(1<<63) is
			// negative, so `declared > MaxFileBytes` is false and the cheap
			// pre-check cannot fire; and archive/zip's own counter allows
			// anything below 2^63. Nothing but the limit on bytes actually read
			// stops a 4 MiB page from reaching a 64 KiB budget.
			name: "header declares more than int64 can hold",
			entry: zipEntry{name: "index.html", body: bomb, deflate: true,
				declareSize: declared(1 << 63)},
			// Was "decompresses past": the signed pre-check wrapped negative
			// at 2^63 and skipped, leaving readCapped to catch it on bytes
			// read. The comparison is in uint64 now, so our own pre-check
			// refuses first — which is the point of having one.
			wantErr: "over the",
		},
		{
			name: "header declares a petabyte it does not contain",
			entry: zipEntry{name: "index.html", body: "<html></html>",
				declareSize: declared(1 << 50)},
			wantErr: "over the",
		},
		{
			// This case used to document the gap the signed pre-check left:
			// at 2^63 the int64 conversion wrapped negative, the pre-check
			// skipped, and only archive/zip's own bounding of a stored entry
			// stopped it — so the refusal arrived as "unexpected EOF" from the
			// standard library rather than from us. The comparison is in
			// uint64 now and the gap is closed here, where it belongs.
			name: "impossible header over a stored body",
			entry: zipEntry{name: "index.html", body: "<html></html>",
				declareSize: declared(1 << 63)},
			wantErr: "over the",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := rawArchive(t, []zipEntry{tc.entry})
			site, err := FromZip(bytes.NewReader(raw), int64(len(raw)),
				Options{Limits: Limits{MaxFileBytes: 64 << 10}})
			if err == nil {
				t.Fatalf("accepted %d bytes under a %d-byte limit", len(site.Targets[0].HTML), 64<<10)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("refused with %q, want the refusal to come from %q", err, tc.wantErr)
			}
		})
	}
}

// A refusal must not hand back the part of the archive it did manage to read.
// Auditing the readable half of an archive built to escape would report on a
// site that is not the one submitted.
func TestFromZipReturnsNoPartialCorpusWithAnError(t *testing.T) {
	raw := rawArchive(t, []zipEntry{
		onePage("a.html"),
		onePage("b.html"),
		onePage("../escape.html"),
		onePage("c.html"),
	})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	if err == nil {
		t.Fatal("the escaping entry was accepted")
	}
	if site.Targets != nil {
		t.Fatalf("refused with %v but returned %d targets", err, len(site.Targets))
	}
	if site.Sitemap != nil {
		t.Fatalf("refused with %v but returned %d sitemap bytes", err, len(site.Sitemap))
	}
}

// Both intake paths must agree, or the gate and the product are auditing
// different sites from the same bytes.
func TestFromZipAndFromDirAgreeOnTheSameCorpus(t *testing.T) {
	files := map[string]string{
		"index.html":       "<html>home</html>",
		"about/index.html": "<html>about</html>",
		"pricing.html":     "<html>pricing</html>",
		"en/index.html":    "<html>en</html>",
		"pt/index.html":    "<html>pt</html>",
		"assets/x.css":     "body{}",
	}
	fromDir, err := FromDir(writeTree(t, files), Options{})
	if err != nil {
		t.Fatal(err)
	}
	raw := buildZip(t, files)
	fromZip, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	if err != nil {
		t.Fatal(err)
	}
	dirPages, zipPages := fromDir.Targets, fromZip.Targets
	if len(dirPages) != len(zipPages) {
		t.Fatalf("FromDir loaded %d pages, FromZip %d", len(dirPages), len(zipPages))
	}
	for i := range dirPages {
		if dirPages[i].Route != zipPages[i].Route || dirPages[i].Lang != zipPages[i].Lang ||
			dirPages[i].HTML != zipPages[i].HTML {
			t.Errorf("page %d differs:\n dir: %+v\n zip: %+v", i,
				redact(dirPages[i].Route, dirPages[i].Lang), redact(zipPages[i].Route, zipPages[i].Lang))
		}
	}
	// The sitemap has to agree too, or a corpus check sees a different site
	// depending on which intake path was used — which is the whole point of
	// this test, extended to the one input that is not a page.
	if string(fromDir.Sitemap) != string(fromZip.Sitemap) {
		t.Errorf("sitemap differs: dir %d bytes, zip %d bytes", len(fromDir.Sitemap), len(fromZip.Sitemap))
	}
}

func redact(route, lang string) string { return fmt.Sprintf("%s|%s", lang, route) }

// ───────────────────────────────────────────────────── ONCE A DIVERGENCE ──

// FIXED. The escape refusal used to be narrower than documented: safeRel was
// called after the IsDir/IsRegular filter, so an archive carrying
// `../outside.html` as a symlink, a directory, a FIFO or a device was audited
// happily and a report produced for the remaining pages.
//
// Nothing was extracted either way, so this was never a traversal — it was a
// report being produced for an archive that was built to escape, without the
// reader being told. safeRel now runs on every entry before the mode filter.
func TestFromZipRefusesEscapingEntriesWhateverTheirMode(t *testing.T) {
	cases := []struct {
		name string
		mode fs.FileMode
	}{
		{"symlink", fs.ModeSymlink | 0o777},
		{"directory", fs.ModeDir | 0o755},
		{"named pipe", fs.ModeNamedPipe | 0o666},
		{"device", fs.ModeDevice | 0o666},
		{"regular", 0o644},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := rawArchive(t, []zipEntry{
				onePage("index.html"),
				{name: "../outside.html", mode: tc.mode},
			})
			site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
			if err == nil {
				t.Fatalf("an escaping %s entry was accepted; %d pages were audited "+
					"for an archive built to escape", tc.name, len(site.Targets))
			}
			if !strings.Contains(err.Error(), "escapes the archive root") {
				t.Errorf("refused with %q, want the refusal to name the escape", err)
			}
			if site.Targets != nil || site.Sitemap != nil {
				t.Errorf("refused but still returned %d targets and %d sitemap bytes",
					len(site.Targets), len(site.Sitemap))
			}
		})
	}
}

// A legitimate directory entry must still be ignored rather than refused, or
// every archive built by a tool that writes explicit directory entries breaks.
func TestFromZipStillAcceptsLegitimateDirectoryEntries(t *testing.T) {
	raw := rawArchive(t, []zipEntry{
		{name: "en/", mode: fs.ModeDir | 0o755},
		onePage("en/index.html"),
	})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	if err != nil {
		t.Fatalf("a normal directory entry was refused: %v", err)
	}
	if len(site.Targets) != 1 {
		t.Errorf("loaded %d pages, want the one real page", len(site.Targets))
	}
}

// DIVERGENCE 2 — found by FuzzFromZip's many-non-html-entries.zip seed.
// Deliberately not fixed on this branch.
//
// The README says "the file count is capped". MaxFiles caps the number of HTML
// *pages*, because the counter is incremented after the isHTML filter. An
// archive of a million one-byte non-HTML entries passes the cap untouched; what
// bounds it is archive/zip's own central-directory parse, which happens before
// FromZip sees anything and allocates a zip.File per entry.
//
// Whether this needs changing is a judgement about where the intake's memory
// ceiling belongs, not an obvious defect — which is why it is recorded rather
// than silently altered.
func TestFromZipCapsPagesNotArchiveEntries(t *testing.T) {
	entries := []zipEntry{onePage("index.html")}
	for i := range 500 {
		entries = append(entries, zipEntry{name: fmt.Sprintf("assets/%03d.bin", i), body: "."})
	}
	raw := rawArchive(t, entries)

	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{Limits: Limits{MaxFiles: 2}})
	targets := site.Targets
	if err != nil {
		t.Fatalf("an archive of 501 entries with MaxFiles=2 is now refused: %v.\n"+
			"If the cap is meant to count entries rather than pages, that is the fix — "+
			"update this test and the README.", err)
	}
	if len(targets) != 1 {
		t.Fatalf("loaded %d pages, want 1", len(targets))
	}
	t.Logf("recorded: MaxFiles=2 admitted an archive of %d entries because only %d are HTML",
		len(entries), len(targets))
}

// Duplicate entry names are kept, not de-duplicated: both become Targets at the
// same Route. That is defensible — a site cannot serve two bodies at one URL, so
// the archive is malformed and reporting the route twice is at least visible —
// but it is worth pinning, because sort.Slice is not stable and nothing fixes
// which body is audited first.
func TestFromZipKeepsBothEntriesOfADuplicateName(t *testing.T) {
	raw := rawArchive(t, []zipEntry{
		{name: "index.html", body: "<html>first</html>"},
		{name: "index.html", body: "<html>second</html>"},
	})
	site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
	targets := site.Targets
	if err != nil {
		t.Fatalf("a duplicate entry name is now refused: %v — update this test", err)
	}
	if len(targets) != 2 {
		t.Fatalf("loaded %d pages, want both duplicates", len(targets))
	}
	if targets[0].Route != "/" || targets[1].Route != "/" {
		t.Fatalf("routes are %q and %q, want both %q", targets[0].Route, targets[1].Route, "/")
	}
	t.Log("recorded: two entries named index.html produce two Targets at /, in unspecified order")
}

// FromDir's symlink handling, asserted rather than assumed: WalkDir reports a
// symlink as neither regular nor a directory, so it is skipped without a
// special case. A symlink out of the tree is exactly what must not be followed.
func TestFromDirDoesNotFollowSymlinksOutOfTheTree(t *testing.T) {
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.html"), []byte("<html>secret</html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := writeTree(t, map[string]string{"index.html": "<html>home</html>"})
	if err := os.Symlink(filepath.Join(outside, "secret.html"), filepath.Join(root, "linked.html")); err != nil {
		t.Skipf("this filesystem does not support symlinks: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked-dir")); err != nil {
		t.Fatal(err)
	}

	site, err := FromDir(root, Options{})
	targets := site.Targets
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range targets {
		if strings.Contains(tg.HTML, "secret") {
			t.Fatalf("route %q read through a symlink out of the tree", tg.Route)
		}
	}
	if len(targets) != 1 {
		t.Fatalf("loaded %d pages, want only the real one: %v", len(targets), targets)
	}
}
