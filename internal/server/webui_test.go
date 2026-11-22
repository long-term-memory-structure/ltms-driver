package server

// THE WEB UI PARSES NOTHING IT IS SENT AS HTML: the static fence over the embedded web/ files.
//
// The daemon's own page is the one origin guard lets through by design, so a string that page turns into markup
// runs as the daemon's own script. app.js rendered the tool name a model chose (the providers keep it, session.go
// copies it into the transcript's tool_call and tool_result blocks) through an HTML-parsing property: in the
// browser review of 2026-11-21 (F2), a provider reply naming a tool <img src=x onerror=...> ran script in Firefox
// 160, which posted to /api/inject from the daemon's own origin, and the guard let it through. Every string the
// daemon sends now reaches the page as text: createElement, then textContent.
//
// ⚠ WHAT THIS ARM SEES AND WHAT IT CANNOT. It reads the bytes the daemon serves (webFS, the embed, not a copy on
// disk) and fails on any spelling of an HTML-parsing sink, in code or in a comment, because a scan cannot tell a
// harmless use (clearing a box) from a harmful one and so refuses both: a box is cleared with textContent = "".
// A sink reached by a computed name (el["inner" + "HTML"]) is invisible to it. What decides is a DOM: the review
// round rendered hostile names in a real DOM (node with domino, and Firefox) and counted the elements made.

import (
	"io/fs"
	"strconv"
	"strings"
	"testing"
)

// htmlSinks are the spellings by which a string becomes markup or code in a page. Each is a substring match.
var htmlSinks = []string{
	"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "createContextualFragment",
	"DOMParser", "setHTMLUnsafe", "parseHTMLUnsafe", "srcdoc", "javascript:", "eval(", "Function(",
}

// sinkHits returns "line N: sink" for every line of src that spells a sink.
func sinkHits(src string) []string {
	var hits []string
	for i, line := range strings.Split(src, "\n") {
		for _, sink := range htmlSinks {
			if strings.Contains(line, sink) {
				hits = append(hits, "line "+strconv.Itoa(i+1)+": "+sink+": "+strings.TrimSpace(line))
			}
		}
	}
	return hits
}

func TestTheWebUIParsesNothingItIsSentAsHTML(t *testing.T) {
	// A CONTROL ON THE INSTRUMENT FIRST: a matcher that finds nothing passes every file.
	if got := sinkHits("ok\nd.innerHTML = `<div>${b.name}</div>`;\n"); len(got) != 1 || !strings.HasPrefix(got[0], "line 2: innerHTML") {
		t.Fatalf("the sink matcher's control failed: %q", got)
	}
	files := []string{"web/app.js", "web/index.html"}
	for _, name := range files {
		b, err := fs.ReadFile(webFS, name)
		if err != nil {
			t.Fatalf("%s is not in the embedded web UI: %v", name, err)
		}
		// A ZERO DENOMINATOR IS A RED: an empty file has no sink in it for the wrong reason.
		if len(b) == 0 {
			t.Fatalf("%s is empty in the embed", name)
		}
		for _, h := range sinkHits(string(b)) {
			t.Errorf("%s %s\n\tthe page served from the daemon's own origin must not parse a string as HTML: "+
				"build the element and set its textContent", name, h)
		}
	}
	// THE POPULATION: every file the UI serves is either scanned above or is not script or markup.
	err := fs.WalkDir(webFS, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		for _, name := range files {
			if p == name {
				return nil
			}
		}
		if !strings.HasSuffix(p, ".css") {
			t.Errorf("%s is served by the UI and is not scanned by this arm", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
