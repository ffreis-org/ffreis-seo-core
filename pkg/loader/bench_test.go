package loader

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Benchmarks for the two intake paths, on a corpus the size of a real upload.
//
// Measured on the development host (AMD Ryzen 7 5800X, Go 1.25, no -race), over
// benchCorpus: 500 pages averaging 6.5 KB, 3,244,916 bytes uncompressed, in a
// 397,066-byte deflated archive, under DefaultLimits.
//
//	BenchmarkFromZip-16   146   8.29 ms/op   391 MB/s   15.8 MB/op   12303 allocs/op
//	BenchmarkFromDir-16   138   8.71 ms/op   373 MB/s   6.96 MB/op    7078 allocs/op
//
// The two paths cost almost the same: inflating 3.2 MB of deflate is about what
// reading 500 files off a warm page cache costs. The zip path allocates 2.3×
// as much, which is the decompression buffers, and both stay under five times
// the corpus — small enough that the loader is not a term worth optimising
// beside the rule suite, which costs 29× as much time for the same corpus.
// See pkg/seorules/budget_test.go for the end-to-end figure.

const benchPages = 500

// benchPage is a page of roughly the size this fleet's compiler emits — a full
// head plus a few dozen sections — without the quadratic shapes measured in
// pkg/htmlscan. A corpus of pathological pages would benchmark the tokenizer,
// not the loader.
func benchPage(route string, sections int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n"+
		"<meta charset=\"utf-8\">\n<title>Page %s</title>\n"+
		"<meta name=\"description\" content=\"A page about %s.\">\n"+
		"<meta name=\"robots\" content=\"index,follow\">\n"+
		"<meta property=\"og:title\" content=\"%s\">\n"+
		"<meta property=\"og:description\" content=\"A page about %s.\">\n"+
		"<meta property=\"og:image\" content=\"https://example.com/og%s.png\">\n"+
		"<link rel=\"canonical\" href=\"https://example.com%s\">\n"+
		"</head>\n<body>\n", route, route, route, route, route, route)
	for i := range sections {
		fmt.Fprintf(&sb, "<section id=\"s%d\"><h2>Heading %d</h2>"+
			"<p>Body copy long enough to resemble a real paragraph, with an "+
			"<a href=\"/other/%d\">inline link</a>.</p></section>\n", i, i, i)
	}
	sb.WriteString("</body>\n</html>\n")
	return sb.String()
}

// benchCorpus returns route→HTML for a realistic multi-page site: a flat
// marketing tree, a docs subtree, and two language subtrees so InferLangs and
// split do real work.
func benchCorpus(pages int) map[string]string {
	out := make(map[string]string, pages)
	out["index.html"] = benchPage("/", 40)
	for i := 1; i < pages; i++ {
		var rel string
		switch i % 4 {
		case 0:
			rel = fmt.Sprintf("docs/%03d/index.html", i)
		case 1:
			rel = fmt.Sprintf("blog/%03d.html", i)
		case 2:
			rel = fmt.Sprintf("en/p%03d.html", i)
		default:
			rel = fmt.Sprintf("pt/p%03d.html", i)
		}
		out[rel] = benchPage("/"+strings.TrimSuffix(rel, ".html"), 40)
	}
	return out
}

// benchArchive deflates the corpus, because an upload is compressed and the
// inflation is most of what FromZip costs.
func benchArchive(tb testing.TB, files map[string]string) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			tb.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func benchTree(tb testing.TB, files map[string]string) string {
	tb.Helper()
	root := tb.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	return root
}

func corpusBytes(files map[string]string) int64 {
	var total int64
	for _, body := range files {
		total += int64(len(body))
	}
	return total
}

func BenchmarkFromZip(b *testing.B) {
	files := benchCorpus(benchPages)
	raw := benchArchive(b, files)
	b.Logf("%d pages, %d bytes uncompressed, %d bytes archived",
		len(files), corpusBytes(files), len(raw))

	b.SetBytes(corpusBytes(files))
	b.ReportAllocs()
	for b.Loop() {
		site, err := FromZip(bytes.NewReader(raw), int64(len(raw)), Options{})
		targets := site.Targets
		if err != nil {
			b.Fatal(err)
		}
		if len(targets) != len(files) {
			b.Fatalf("loaded %d pages, want %d", len(targets), len(files))
		}
	}
}

func BenchmarkFromDir(b *testing.B) {
	files := benchCorpus(benchPages)
	root := benchTree(b, files)

	b.SetBytes(corpusBytes(files))
	b.ReportAllocs()
	for b.Loop() {
		site, err := FromDir(root, Options{})
		targets := site.Targets
		if err != nil {
			b.Fatal(err)
		}
		if len(targets) != len(files) {
			b.Fatalf("loaded %d pages, want %d", len(targets), len(files))
		}
	}
}
