package server

// THE WEB UI NAMES THIS RELEASE, FROM ITS ONE CONSTANT.
//
// index.html and app.js said "go-driver 0.2", typed into the page, after the tree had become 1.0.0. The page now
// types no number: GET /api/status carries version.Version and app.js writes it into the page as text.

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"driver/internal/version"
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

// typedVersion is a release number typed after the product's name: "go-driver 0.2", "go-driver <span …>0.2".
var typedVersion = regexp.MustCompile(`go-driver[^\n]{0,40}?\b\d+\.\d+`)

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
