package htmlscan

import "strings"

// Accessors for the document head, shared by every rule set in this module.
//
// They live here rather than beside the rules that first needed them because
// two independent rule sets now ask the same questions of a page — "what does
// this page say its canonical URL is", "what is in its og:title" — and the
// second copy of `metaContent` is exactly the duplication this library exists
// to prevent. Nothing here interprets an answer; judging whether a value is
// *correct* is a rule's job, and keeping that out of this file is what lets one
// accessor serve a CI gate and a product report without either inheriting the
// other's opinion.

// RawTextBetween returns the text between the start tag at tags[i] and its
// matching end tag.
//
// It reads from the original contents rather than the tag stream because the
// tokenizer deliberately does not retain text nodes — it yields tags only. The
// second result is false when the element never closes, which a rule must treat
// as "cannot tell" rather than "empty": reporting a missing <title> on a page
// whose <title> merely lacks its end tag sends the reader to the wrong defect.
func RawTextBetween(contents string, tags []Tag, i int) (string, bool) {
	start := tags[i].Offset
	gt := strings.IndexByte(contents[start:], '>')
	if gt < 0 {
		return "", false
	}
	from := start + gt + 1
	for _, t := range tags[i+1:] {
		if t.Closing && t.Name == tags[i].Name {
			if t.Offset < from {
				return "", false
			}
			return contents[from:t.Offset], true
		}
	}
	return "", false
}

// TitleText returns the trimmed text of the first <title> that has any, or ""
// when the page has no title element with content.
//
// "The first one that has any" rather than "the first one" is deliberate: a
// page carrying an empty <title> in a template fragment followed by the real
// one should be judged on the real one, and a page carrying only the empty one
// still reports as untitled.
func TitleText(contents string, tags []Tag) string {
	for i, t := range tags {
		if t.Closing || t.Name != "title" {
			continue
		}
		if body, ok := RawTextBetween(contents, tags, i); ok {
			if trimmed := strings.TrimSpace(body); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// MetaContent returns the content of the first <meta> whose keyAttr equals
// want, or "" when there is none.
//
// Both `name` and `property` are read by name because attribute order is the
// author's choice and the two spellings are not interchangeable across
// vocabularies: Open Graph specifies `property`, the HTML standard specifies
// `name`, and real pages in this fleet ship both. A caller that cares about
// either must ask twice; see [MetaContentAny].
func MetaContent(tags []Tag, keyAttr, want string) string {
	for _, t := range tags {
		if t.Closing || t.Name != "meta" {
			continue
		}
		if strings.EqualFold(t.AttrValue(keyAttr), want) {
			return t.AttrValue("content")
		}
	}
	return ""
}

// MetaContentAny returns the content of the first <meta> matching want under
// either `property` or `name`.
//
// Open Graph tags are the reason this exists. The vocabulary specifies
// `property="og:image"`, but `name="og:image"` is widespread enough that every
// consumer honours it, so a rule that accepted only the specified spelling
// would report a defect on a page that works everywhere.
func MetaContentAny(tags []Tag, want string) string {
	if v := MetaContent(tags, "property", want); v != "" {
		return v
	}
	return MetaContent(tags, "name", want)
}

// LinkHref returns the href of the first <link> with the given rel, or "".
func LinkHref(tags []Tag, rel string) string {
	for _, t := range tags {
		if t.Closing || t.Name != "link" {
			continue
		}
		if strings.EqualFold(t.AttrValue("rel"), rel) {
			return t.AttrValue("href")
		}
	}
	return ""
}

// LinksWithRel returns every <link> carrying the given rel, in document order.
//
// Unlike [LinkHref] this returns the tags rather than their hrefs, because the
// one caller that needs all of them — the hreflang set — needs a second
// attribute off each tag, and a []string of hrefs would lose the pairing.
func LinksWithRel(tags []Tag, rel string) []Tag {
	var out []Tag
	for _, t := range tags {
		if t.Closing || t.Name != "link" {
			continue
		}
		if strings.EqualFold(t.AttrValue("rel"), rel) {
			out = append(out, t)
		}
	}
	return out
}

// ScriptBodies returns the raw body of every <script> whose type attribute
// equals wantType, in document order.
//
// The tokenizer skips script content as raw text, so the bodies are recovered
// from contents by offset. A script that never closes is skipped rather than
// reported: this accessor answers "what scripts of this type are here", and an
// unterminated element is a markup defect that the markup validator names far
// better than a JSON-LD rule would.
func ScriptBodies(contents string, tags []Tag, wantType string) []string {
	var out []string
	for i, t := range tags {
		if t.Closing || t.Name != "script" {
			continue
		}
		if !strings.EqualFold(t.AttrValue("type"), wantType) {
			continue
		}
		if body, ok := RawTextBetween(contents, tags, i); ok {
			out = append(out, body)
		}
	}
	return out
}
