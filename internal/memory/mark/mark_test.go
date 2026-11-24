package mark

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/long-term-memory-structure/ltms-driver/internal/ident"
	"github.com/long-term-memory-structure/ltms-driver/internal/memory"
)

// fixedInstall is a constant authority, so the expected values in this file
// are readable rather than regenerated on every run.
const fixedInstall = "6f1c9a20-3b4d-4e5f-8091-a2b3c4d5e6f7"

func parseFixedUUID() (ident.UUID, error) { return ident.ParseUUID(fixedInstall) }

func subject(t *testing.T) memory.URI {
	t.Helper()
	day, err := memory.NewDay(2026, 9, 1)
	if err != nil {
		t.Fatal(err)
	}
	id, err := parseFixedUUID()
	if err != nil {
		t.Fatal(err)
	}
	u, err := memory.NewURITxt(id, day, "s-20260901T175405.000Z", memory.LineSpan{})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// ---------------------------------------------------------------------------
// Scan's behaviour.
// ---------------------------------------------------------------------------

func TestScanDerivesRunsAsSingleMarks(t *testing.T) {
	u := subject(t)
	// 1 unmarked, 2-3 a marked run, 4 unmarked, 5 a single mark, 6-7 unmarked.
	transcript := strings.Join([]string{
		`{"role":"user","content":"what is the rule"}`,
		`{"role":"assistant","content":"the scheme word is the discipline","mark":true}`,
		`{"role":"assistant","content":"so a reader learns it from three characters","mark":true}`,
		`{"role":"user","content":"ok"}`,
		`{"role":"assistant","content":"a mark that cannot be re-derived does not exist","mark":true}`,
		`{"role":"user","content":"thanks"}`,
		`{"role":"assistant","content":"done","mark":false}`,
	}, "\n") + "\n"

	got, err := Scan(u, strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	want := []Mark{
		{URI: u, From: 2, To: 3},
		{URI: u, From: 5, To: 5},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Scan\n got  %+v\n want %+v", got, want)
	}

	// The citation is DERIVED, and it is the address a memory node carries.
	cite, err := got[0].Cite()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(cite.String(), "#L2-L3") {
		t.Errorf("Cite() = %q, want a #L2-L3 fragment", cite)
	}
	back, err := memory.ParseURI(cite.String())
	if err != nil {
		t.Fatalf("the derived citation does not parse: %v", err)
	}
	if back.Lines != (memory.LineSpan{From: 2, To: 3}) {
		t.Errorf("the citation's span did not survive the round trip: %+v", back.Lines)
	}
}

// TestScanIsRederivable is the memory design's whole argument against a mark
// store, as a test: running Scan twice over the same bytes gives the same
// marks, so nothing needs to be stored.
func TestScanIsRederivable(t *testing.T) {
	u := subject(t)
	transcript := `{"a":1,"mark":true}` + "\n" + `{"b":2}` + "\n" + `{"c":3,"mark":true}` + "\n"
	first, err := Scan(u, strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Scan(u, strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("Scan is not re-derivable:\n %+v\n %+v", first, second)
	}
	if len(first) != 2 {
		t.Fatalf("Scan found %d marks, want 2 — the assertions above are over nothing", len(first))
	}
}

func TestScanLineNumbersCountEveryLine(t *testing.T) {
	u := subject(t)
	// A blank line is not a turn and it CLOSES a run, but it still counts.
	transcript := `{"mark":true}` + "\n\n" + `{"mark":true}` + "\n"
	got, err := Scan(u, strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	want := []Mark{{URI: u, From: 1, To: 1}, {URI: u, From: 3, To: 3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan\n got  %+v\n want %+v", got, want)
	}
}

func TestScanRefusesWhatItCannotRead(t *testing.T) {
	u := subject(t)
	if _, err := Scan(u, strings.NewReader("not json\n")); !errors.Is(err, ErrNotATranscript) {
		t.Errorf("Scan over a non-JSON line = %v, want ErrNotATranscript", err)
	}
	// ⚠ A line it cannot read is an ERROR, not a skip: a skipped line is a
	// mark that is silently absent, and an absent mark is indistinguishable
	// from an insight nobody had.
	if got, err := Scan(u, strings.NewReader(`{"mark":true}`+"\nbroken\n")); err == nil {
		t.Errorf("Scan swallowed a broken line and returned %+v", got)
	}

	// The subject must be a whole-transcript txt:// URI.
	day, _ := memory.NewDay(2026, 9, 1)
	id, _ := parseFixedUUID()
	memURI, err := memory.NewURIMem(id, day, "s-1", 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(memURI, strings.NewReader(`{"mark":true}`+"\n")); !errors.Is(err, ErrNotATranscriptURI) {
		t.Errorf("Scan with a mem:// subject = %v, want ErrNotATranscriptURI", err)
	}
	spanned, err := memory.NewURITxt(id, day, "s-1", memory.LineSpan{From: 1, To: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(spanned, strings.NewReader(`{"mark":true}`+"\n")); !errors.Is(err, ErrNotATranscriptURI) {
		t.Errorf("Scan with a subject that already carries a span = %v, want ErrNotATranscriptURI", err)
	}
	if _, err := Scan(memory.URI{}, strings.NewReader("")); !errors.Is(err, ErrNotATranscriptURI) {
		t.Errorf("Scan with the zero URI = %v, want ErrNotATranscriptURI", err)
	}
}

// TestMarkURICarriesNoSpan is the content-once fence: the span lives in
// From/To, the address lives in URI, and the two cannot disagree because URI
// never carries one.
func TestMarkURICarriesNoSpan(t *testing.T) {
	u := subject(t)
	got, err := Scan(u, strings.NewReader(`{"mark":true}`+"\n"+`{"mark":true}`+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("no marks, so the fence below is over nothing")
	}
	for _, m := range got {
		if !m.URI.Lines.IsZero() {
			t.Errorf("Mark.URI carries a span %s as well as From/To %d-%d — two spellings of one fact",
				m.URI.Lines, m.From, m.To)
		}
	}
}

// ---------------------------------------------------------------------------
// ⛔ THE NO-TRANSCRIPT-TEXT RULE'S MARK HALF — NARROWED, AND REALLY CHECKED.
//
// The claim asserted here is exactly this and no more: NOTHING IN THIS PACKAGE
// CAN CARRY TRANSCRIPT TEXT. The system-level claim the rule is worded as — no
// transcript text reaches a memory node's BODY — is NOT asserted, because
// memory.Root.WriteNode takes its body from a caller this package cannot see.
// See the package doc for the memory/ half's owner.
// ---------------------------------------------------------------------------

// TestMarkCarriesNoContent is the mark half's structural half, and it is the
// arm the memory design's original check was missing a falsifier for. It reads
// the LIVE TYPE: adding a Text field to Mark, or widening any existing field to
// a string, turns this red.
func TestMarkCarriesNoContent(t *testing.T) {
	mt := reflect.TypeOf(Mark{})
	if mt.Kind() != reflect.Struct {
		t.Fatalf("Mark is a %s", mt.Kind())
	}
	want := []struct {
		name string
		typ  reflect.Type
	}{
		{"URI", reflect.TypeOf(memory.URI{})},
		{"From", reflect.TypeOf(int(0))},
		{"To", reflect.TypeOf(int(0))},
	}
	if mt.NumField() != len(want) {
		var got []string
		for i := 0; i < mt.NumField(); i++ {
			got = append(got, mt.Field(i).Name+" "+mt.Field(i).Type.String())
		}
		t.Fatalf("Mark has %d fields %v, want exactly %d — a field added here is a place text can live",
			mt.NumField(), got, len(want))
	}
	for i, w := range want {
		f := mt.Field(i)
		if f.Name != w.name || f.Type != w.typ {
			t.Errorf("Mark field %d is %s %s, want %s %s", i, f.Name, f.Type, w.name, w.typ)
		}
	}

	// And the string fields memory.URI itself carries are ADDRESS COMPONENTS
	// and nothing else. This is the second half of "no string field other
	// than the URI": the URI must not have become a place to put a body.
	ut := reflect.TypeOf(memory.URI{})
	allowedStrings := map[string]bool{"Session": true, "Slug": true, "Digest": true}
	for i := 0; i < ut.NumField(); i++ {
		f := ut.Field(i)
		if f.Type.Kind() == reflect.String && !allowedStrings[f.Name] {
			t.Errorf("memory.URI has a string field %q that is not an address component", f.Name)
		}
	}
}

// TestScanReturnsNoTranscriptBytes is the mark half's VALUE half, and it is the
// one that makes the invariant falsifiable against a state of the world rather
// than against a struct definition.
//
// The transcript is seeded with a token that appears nowhere else. Every string
// reachable from Scan's return value — transitively, through the URI, through
// any field a future revision adds — is walked, and the token must appear in
// none of them. A Scan that captured a line's content into ANY field, existing
// or new, fails here.
func TestScanReturnsNoTranscriptBytes(t *testing.T) {
	const token = "SHIBBOLETH-8f2a1c-DO-NOT-CAPTURE"
	u := subject(t)
	transcript := strings.Join([]string{
		`{"role":"assistant","content":"` + token + ` one","mark":true}`,
		`{"role":"assistant","content":"` + token + ` two","mark":true}`,
		`{"role":"user","content":"` + token + ` three"}`,
	}, "\n") + "\n"

	marks, err := Scan(u, strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	// The subject probe: the property below is vacuous over zero marks.
	if len(marks) == 0 {
		t.Fatal("Scan returned no marks, so the walk below inspects nothing")
	}
	if !strings.Contains(transcript, token) {
		t.Fatal("the fixture does not contain the token; the walk would pass trivially")
	}

	var found []string
	for _, m := range marks {
		walkStrings(reflect.ValueOf(m), func(path, s string) {
			if strings.Contains(s, token) {
				found = append(found, path+" = "+s)
			}
		})
		// The derived citation must not carry it either.
		cite, err := m.Cite()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(cite.String(), token) {
			found = append(found, "Cite() = "+cite.String())
		}
	}
	if len(found) > 0 {
		t.Errorf("transcript bytes reached the returned value:\n  %s", strings.Join(found, "\n  "))
	}

	// And the counter-check, so a walk that inspects nothing cannot pass: the
	// SAME walker finds the token when it is planted in the value.
	planted := Mark{URI: u, From: 1, To: 2}
	planted.URI.Session = token
	var hit int
	walkStrings(reflect.ValueOf(planted), func(_, s string) {
		if strings.Contains(s, token) {
			hit++
		}
	})
	if hit == 0 {
		t.Fatal("the walker found nothing in a value where the token was planted — it inspects nothing")
	}
	t.Logf("walker verified: it found the planted token in %d field(s), and none in Scan's %d marks", hit, len(marks))
}

// walkStrings visits every string reachable from v, transitively, and reports
// each with a dotted path. It is written by hand rather than by marshalling,
// because json.Marshal would only see EXPORTED fields with tags and the whole
// question is whether some field somewhere holds a body.
func walkStrings(v reflect.Value, visit func(path, s string)) {
	var rec func(reflect.Value, string)
	rec = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.String:
			visit(path, v.String())
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				rec(v.Field(i), path+"."+v.Type().Field(i).Name)
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				rec(v.Index(i), path+"[]")
			}
		case reflect.Ptr, reflect.Interface:
			if !v.IsNil() {
				rec(v.Elem(), path+"*")
			}
		case reflect.Map:
			for _, k := range v.MapKeys() {
				rec(k, path+"{k}")
				rec(v.MapIndex(k), path+"{v}")
			}
		}
	}
	rec(v, v.Type().Name())
}

// TestNoStoreInThisPackage is the memory design's rejection of a mark store as
// an absence: there is no Add, no store and no file. An absence cannot be
// tested by using it, so the package's own exported surface is read — the
// register is internal/perm's prohibitions_test.go.
func TestNoStoreInThisPackage(t *testing.T) {
	// Reflection can see the methods on the one type this package declares.
	mt := reflect.TypeOf(Mark{})
	for i := 0; i < mt.NumMethod(); i++ {
		if n := mt.Method(i).Name; n != "Cite" {
			t.Errorf("Mark has a method %q; Cite is the only one, and it derives rather than stores", n)
		}
	}
	ptr := reflect.TypeOf(&Mark{})
	for i := 0; i < ptr.NumMethod(); i++ {
		if n := ptr.Method(i).Name; n != "Cite" {
			t.Errorf("*Mark has a method %q, which is a mutator on a citation", n)
		}
	}
	// The source-level half — no Add, no OpenFile, no marks.jsonl — is in
	// prohibitions_test.go, which parses this directory. Named here so a
	// reader of this file knows the other arm exists.
}
