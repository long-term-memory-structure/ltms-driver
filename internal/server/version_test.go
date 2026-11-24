package server

// THE WEB UI NAMES THIS RELEASE, FROM ITS ONE CONSTANT.
//
// index.html and app.js named release 0.2, typed into the page, after the tree had become 1.0.0. The page now
// types no number: GET /api/status carries version.Version and app.js writes it into the page as text.

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/version"
)

func TestTheStatusCarriesTheVersionConstant(t *testing.T) {
	s := newServer(t, &fakeIdentity{})
	resp, body := send(t, s, http.MethodGet, "/api/status", daemonHost, false, "", "", "")
	var st struct {
		Version string `json:"version"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &st) != nil || st.Version != version.Version {
		t.Errorf("GET /api/status: %d, version %q, want 200 and %q: %s", resp.StatusCode, st.Version, version.Version, body)
	}
}

// typedVersion is a release number typed after the product's name: "ltms-driver 0.2", "ltms-driver <span …>0.2".
var typedVersion = regexp.MustCompile(`ltms-driver[^\n]{0,40}?\b\d+\.\d+`)

func TestTheWebUITypesNoVersion(t *testing.T) {
	for _, name := range []string{"web/index.html", "web/app.js"} {
		b, err := fs.ReadFile(webFS, name)
		if err != nil {
			t.Fatal(err)
		}
		if m := typedVersion.FindString(string(b)); m != "" {
			t.Errorf("%s types a release number (%q): the page must take it from GET /api/status", name, m)
		}
	}
	app, err := fs.ReadFile(webFS, "web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), "version") {
		t.Errorf("web/app.js never reads the version GET /api/status carries")
	}
}

// THE PAGE WRITES THE VERSION, AS TEXT. The test above asks only that app.js never types a number and somewhere says
// "version", and a comment says it: deleting the lines that put the daemon's version into the page left it green.
// This one is a reading of the source, not a run of it (the module has no JavaScript engine): with app.js's comments
// taken out, it asks for the assignment of the status's version to the #version element's textContent (text, never
// markup) and to the document's title, and for the element in index.html.
var (
	jsLineComment  = regexp.MustCompile(`(?m)//[^\n]*$`)
	jsBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	versionAsText  = regexp.MustCompile(`\$\("version"\)\.textContent\s*=\s*version\s*;`)
	versionInTitle = regexp.MustCompile(`document\.title\s*=\s*[^;\n]*\bversion\b[^;\n]*;`)
)

func TestTheWebUIWritesTheVersionIntoThePageAsText(t *testing.T) {
	app, err := fs.ReadFile(webFS, "web/app.js")
	if err != nil {
		t.Fatal(err)
	}
	code := jsLineComment.ReplaceAllString(jsBlockComment.ReplaceAllString(string(app), ""), "")
	if !versionAsText.MatchString(code) {
		t.Errorf("web/app.js (comments taken out) has no `$(\"version\").textContent = version;`: the page does not show the daemon's version, or shows it as something other than text")
	}
	if !versionInTitle.MatchString(code) {
		t.Errorf("web/app.js (comments taken out) does not put the version into document.title")
	}
	if strings.Contains(code, `$("version").innerHTML`) {
		t.Errorf("web/app.js writes the version as markup (innerHTML)")
	}
	page, err := fs.ReadFile(webFS, "web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `id="version"`) {
		t.Errorf("web/index.html has no element with id=\"version\" for app.js to write into")
	}
}
