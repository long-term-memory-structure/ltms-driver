package main

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// AN -origin IS ONE ORIGIN, AS A BROWSER SENDS IT. The record's origins are the CORS allow-list, and the guard
// compares each Origin field with them whole. The installer used to append whatever -origin it was given, so a
// record could list two origins joined by a space (one Origin field holding that string was then a listed origin),
// or an entry no browser sends, which lists nothing: a trailing "/", upper case, a default port. Each value below is
// refused, before anything is created, in words that name it and say what is expected; where the value is a URL a
// browser has an origin for, the refusal gives that origin. A Chrome extension's origin is taken only as it stands,
// chrome-extension:// and the extension's id alone, in lower case, and no other extension's scheme is taken.
func TestAnOriginThatIsNotOneOriginIsRefused(t *testing.T) {
	f := newFixture(t)
	for _, c := range []struct{ given, says string }{
		{"https://ui.example https://other.example", "give each origin its own -origin"},
		{"https://ui.example\thttps://other.example", "give each origin its own -origin"},
		{" https://ui.example", "give each origin its own -origin"},
		{"https://ui.example/", `a browser sends this origin as "https://ui.example"`},
		{"https://ui.example/app/index.html", `a browser sends this origin as "https://ui.example"`},
		{"https://ui.example?x=1", `a browser sends this origin as "https://ui.example"`},
		{"https://ui.example#top", `a browser sends this origin as "https://ui.example"`},
		{"https://ui.example\\app", `a browser sends this origin as "https://ui.example"`},
		{"https://alice@ui.example", `a browser sends this origin as "https://ui.example"`},
		{"HTTPS://ui.example", `a browser sends this origin as "https://ui.example"`},
		{"https://UI.Example:8443", `a browser sends this origin as "https://ui.example:8443"`},
		{"https://ui.example:443", `a browser sends this origin as "https://ui.example"`},
		{"http://ui.example:80", `a browser sends this origin as "http://ui.example"`},
		{"https://ui.example:", `a browser sends this origin as "https://ui.example"`},
		{"https://ui.example:08443", `a browser sends this origin as "https://ui.example:8443"`},
		{"http://[0:0:0:0:0:0:0:1]:8178", `a browser sends this origin as "http://[::1]:8178"`},
		{"http://[::FFFF:127.0.0.1]", `a browser sends this origin as "http://[::ffff:7f00:1]"`},
		{"https://ui.example:0", "not a decimal number from 1 to 65535"},
		{"https://ui.example:65536", "not a decimal number from 1 to 65535"},
		{"https://ui.example:https", "not a decimal number from 1 to 65535"},
		{"ui.example", `no "://"`},
		{"null", "names no page"},
		{"*", "names no page"},
		{"", `no "://"`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhh", `its extension id "aaaabbbbccccddddeeeeffffgggghhh" is 31 letters long`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhhi", "is 33 letters long"},
		{"chrome-extension://", `its extension id "" is 0 letters long`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhq", `holds "q"`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhh0", `holds "0"`},
		{"chrome-extension://AAAABBBBCCCCDDDDEEEEFFFFGGGGHHHH", `holds "A"`},
		{"chrome-extension://qaaabbbbccccddddeeeeffffgggghhhh", `holds "q"`},
		{"chrome-extension://a", `is 1 letter long`},
		{"chrome-extension://`aaabbbbccccddddeeeeffffgggghhhh", "holds \"`\""},
		{"CHROME-EXTENSION://aaaabbbbccccddddeeeeffffgggghhhh", `its scheme is written "CHROME-EXTENSION"`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh:443", `":443" follows its extension id`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh/popup.html", `"/popup.html" follows its extension id`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh/", `"/" follows its extension id`},
		{"chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh ", "a space or a control character"},
		{"moz-extension://0b1c5e6a-0c36-4b4b-9bd5-3b4b5e5c0a1d", `its scheme is "moz-extension"`},
		{"safari-web-extension://0b1c5e6a-0c36-4b4b-9bd5-3b4b5e5c0a1d", `its scheme is "safari-web-extension"`},
		{"ftp://ui.example", `its scheme is "ftp"`},
		{"https://", "no host"},
		{"https://:8443", "no host"},
		{"https://[::1", `no closing "]"`},
		{"https://[::1]x", `"x" follows its IPv6 address`},
		{"https://[127.0.0.1]", "is not an IPv6 address"},
		{"https://[fe80::1%25eth0]", "is not an IPv6 address"},
		{"https://127.1", "dotted decimal"},
		{"https://0x7f.0.0.1", "dotted decimal"},
		{"https://127.000.000.001", "dotted decimal"},
		{"https://bücher.example", "xn--"},
		{"https://ui..example", "an empty label"},
		{"https://ui.example!", `the host "ui.example!" holds "!"`},
	} {
		f.in.origins = []string{"https://other.example", c.given}
		p, err := resolve(f.in)
		if !errors.Is(err, errBadOrigin) {
			t.Errorf("-origin %q: resolve returned the error %v and a plan: %v; want the bad-origin refusal", c.given, err, p != nil)
			continue
		}
		for _, s := range []string{fmt.Sprintf("-origin %q", c.given), c.says, "the scheme http or https",
			`or a Chrome extension's origin, "chrome-extension://" and the extension's id, 32 lower-case letters from a to p, with nothing after it`,
			"Give each origin its own -origin", "Nothing has been created"} {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("-origin %q: the refusal does not say %q: %v", c.given, s, err)
			}
		}
	}
}

// Every origin a browser sends is taken as it stands, and the record lists them in the order given. Among them: the
// ports at both ends of the range, an IPv6 address whose zero groups stand alone, none of which the URL standard
// writes as "::", and two Chrome extensions' origins, whose ids hold the first and the last letter an id may hold.
func TestEveryOriginABrowserSendsIsListedAsGiven(t *testing.T) {
	f := newFixture(t)
	f.in.origins = []string{"https://ui.example", "http://localhost:8178", "http://127.0.0.1:8178", "http://[::1]:8178",
		"https://xn--bcher-kva.example", "https://ui.example:8443", "http://ui.example.", "https://a-b.c_d.example",
		"http://[::ffff:7f00:1]", "http://[2001:db8::1:0:0:1]", "http://ui.example:1", "https://ui.example:65535",
		"http://[1:0:1:0:1:0:1:0]", "chrome-extension://aaaabbbbccccddddeeeeffffgggghhhh",
		"chrome-extension://ponmlkjihgfedcbaponmlkjihgfedcba"}
	p, err := resolve(f.in)
	if err != nil {
		t.Fatalf("resolve refused origins a browser sends: %v", err)
	}
	if !reflect.DeepEqual(p.record.Origins, f.in.origins) {
		t.Errorf("record.origins is %q, the operator gave %q", p.record.Origins, f.in.origins)
	}
}
