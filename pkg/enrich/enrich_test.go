package enrich

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// stub is the test double the package doc promises: an enricher shaped exactly
// like the container worker's, with none of its machinery. It is what a
// consumer of this port should copy.
type stub struct {
	findings []outputcheck.Finding
	assessed []string
	err      error
	// seen records what the audit handed over, so a test can assert the
	// targets reached the enricher rather than merely that it was called.
	seen []outputcheck.Target
	ctx  context.Context
}

func (s *stub) Enrich(ctx context.Context, targets []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
	s.seen = targets
	s.ctx = ctx
	return s.findings, s.assessed, s.err
}

// The double must satisfy the interface at compile time, which is the only
// thing this package can usefully assert about an implementation it does not
// contain.
var _ Enricher = (*stub)(nil)

var _ Enricher = Func(nil)

func targets() []outputcheck.Target {
	return []outputcheck.Target{
		{Route: "/", Lang: "en", HTML: "<html></html>"},
		{Route: "/about/", Lang: "en", HTML: "<html></html>"},
	}
}

func TestStubReceivesTheCorpusAndContext(t *testing.T) {
	s := &stub{
		findings: []outputcheck.Finding{{Check: "lighthouse_lcp", Route: "/", Message: "slow"}},
		assessed: []string{"lighthouse_lcp"},
	}
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "marker")

	findings, assessed, err := s.Enrich(ctx, targets())
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 1 || findings[0].Check != "lighthouse_lcp" {
		t.Errorf("findings = %v", findings)
	}
	if len(assessed) != 1 || assessed[0] != "lighthouse_lcp" {
		t.Errorf("assessed = %v", assessed)
	}
	if len(s.seen) != 2 {
		t.Errorf("enricher saw %d targets, want 2", len(s.seen))
	}
	if s.ctx.Value(key{}) != "marker" {
		t.Error("the caller's context did not reach the enricher — nothing could cancel it")
	}
}

func TestFuncAdaptsAPlainFunction(t *testing.T) {
	var called bool
	e := Func(func(_ context.Context, ts []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		called = true
		out := make([]outputcheck.Finding, 0, len(ts))
		for _, target := range ts {
			out = append(out, outputcheck.Finding{Check: "axe_contrast", Route: target.Route})
		}
		return out, []string{"axe_contrast"}, nil
	})

	findings, assessed, err := e.Enrich(context.Background(), targets())
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("Func did not call the function it adapts")
	}
	if len(findings) != 2 {
		t.Errorf("findings = %v, want one per target", findings)
	}
	if len(assessed) != 1 {
		t.Errorf("assessed = %v", assessed)
	}
}

// A failure must be an error, not an empty finding list. The whole point of
// ErrFailed is that a browser that would not start cannot be read as a page
// with nothing wrong with it.
func TestFuncPropagatesAFailure(t *testing.T) {
	boom := errors.New("chrome exited 1")
	e := Func(func(context.Context, []outputcheck.Target) ([]outputcheck.Finding, []string, error) {
		return nil, nil, boom
	})
	findings, assessed, err := e.Enrich(context.Background(), targets())
	if err == nil {
		t.Fatal("a failing enricher returned no error")
	}
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the enricher's own error", err)
	}
	if findings != nil || assessed != nil {
		t.Errorf("a failing enricher returned results: %v / %v", findings, assessed)
	}
}

// ErrFailed is only useful if it survives wrapping alongside the cause, because
// a caller wants both "the enricher broke" and what broke.
func TestErrFailedWrapsAlongsideTheCause(t *testing.T) {
	cause := errors.New("chrome exited 1")
	err := fmt.Errorf("%w: %w", ErrFailed, cause)
	if !errors.Is(err, ErrFailed) {
		t.Error("the wrapped error is not recognisable as an enricher failure")
	}
	if !errors.Is(err, cause) {
		t.Error("wrapping lost the cause")
	}
	if errors.Is(cause, ErrFailed) {
		t.Error("a bare error is being read as an enricher failure")
	}
}
