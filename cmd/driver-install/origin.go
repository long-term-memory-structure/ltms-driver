package main

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// errBadOrigin is an -origin that is not one origin as a browser sends it in an Origin header. The record's origins
// are the CORS allow-list, and the guard compares each Origin field with them whole, so an entry no browser sends
// lists nothing (a trailing "/", upper case, a default port), and an entry holding two origins joined by a space
// made one Origin field that holds that string a listed origin. The installer used to append whatever -origin it was
// given.
var errBadOrigin = errors.New("driver-install: an -origin is not one origin as a browser sends it")

// checkOrigin returns nil when v is one origin exactly as a browser serializes it in an Origin header: the scheme
// http or https, "://", the host, and ":" and the port only when it is not the scheme's default (80, 443), with
// nothing after them. The host is a name in lower case ASCII (letters, digits, "-", "_" and "."), an IPv4 address
// in dotted decimal, or an IPv6 address in brackets, in its shortest form. Otherwise the refusal names v, says why,
// and, where v is a URL a browser has an origin for, gives that origin.
func checkOrigin(v string) error {
	want, why := originAsSent(v)
	if why == "" && want != v {
		why = fmt.Sprintf("a browser sends this origin as %q; give that", want)
	}
	if why == "" {
		return nil
	}
	return fmt.Errorf("%w: -origin %q: %s. The record lists origins exactly as a browser sends them in an Origin "+
		"header, and the guard compares each field with them whole: the scheme http or https, \"://\", the host (a "+
		"name in lower case, an IPv4 address in dotted decimal or an IPv6 address in brackets) and, only when it is "+
		"not the scheme's default, \":\" and the port, with nothing after them. Give each origin its own -origin. "+
		"Nothing has been created", errBadOrigin, v, why)
}

// originAsSent is the origin a browser sends for v, when v is a URL with a host that has one; why says what makes v
// no origin at all. A user name before the host, and a path, query or fragment after the host and port, are not
// part of an origin, so they are left out of the origin it returns.
func originAsSent(v string) (want, why string) {
	if v == "null" || v == "*" {
		return "", fmt.Sprintf("%q names no page: null is the origin a browser sends for a sandboxed frame or a "+
			"file:// page, on any site, and * is not an origin", v)
	}
	for i := 0; i < len(v); i++ {
		switch {
		case v[i] >= 0x80:
			return "", "it holds a byte outside ASCII: a browser sends a host name outside ASCII in its xn-- form"
		case v[i] <= ' ' || v[i] == 0x7f:
			return "", "it holds a space or a control character, and one -origin is one origin: give each origin " +
				"its own -origin"
		}
	}
	scheme, rest, ok := strings.Cut(v, "://")
	if !ok {
		return "", `it has no "://" after a scheme`
	}
	scheme = strings.ToLower(scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Sprintf("its scheme is %q, and the origins a browser sends for web pages are http and https", scheme)
	}
	if i := strings.IndexAny(rest, `/?#\`); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndexByte(rest, '@'); i >= 0 {
		rest = rest[i+1:]
	}
	host, port := rest, ""
	if strings.HasPrefix(rest, "[") {
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return "", `its IPv6 address has no closing "]"`
		}
		inner, after := rest[1:end], rest[end+1:]
		if after != "" && after[0] != ':' {
			return "", fmt.Sprintf("%q follows its IPv6 address", after)
		}
		a, err := netip.ParseAddr(inner)
		if err != nil || !a.Is6() || a.Zone() != "" {
			return "", fmt.Sprintf("%q between its brackets is not an IPv6 address (without a zone)", inner)
		}
		host, port = "["+ipv6AsSent(a)+"]", strings.TrimPrefix(after, ":")
	} else {
		if i := strings.IndexByte(rest, ':'); i >= 0 {
			host, port = rest[:i], rest[i+1:]
		}
		if host == "" {
			return "", "it has no host"
		}
		host = strings.ToLower(host)
		if endsInANumber(host) {
			a, err := netip.ParseAddr(host)
			if err != nil || !a.Is4() {
				return "", fmt.Sprintf("the host %q is a number, and a browser sends an IPv4 address in dotted "+
					"decimal, such as 127.0.0.1", host)
			}
			host = a.String()
		} else if why := hostNameProblem(host); why != "" {
			return "", why
		}
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", fmt.Sprintf("its port %q is not a decimal number from 1 to 65535", port)
		}
		port = strconv.FormatUint(n, 10)
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	want = scheme + "://" + host
	if port != "" {
		want += ":" + port
	}
	return want, ""
}

// endsInANumber is the URL standard's test for a host that is parsed as an IPv4 address: its last label (the one
// before a final ".", if the host ends in one) is decimal digits, or 0x and hexadecimal digits.
func endsInANumber(host string) bool {
	labels := strings.Split(host, ".")
	if len(labels) > 1 && labels[len(labels)-1] == "" {
		labels = labels[:len(labels)-1]
	}
	last := labels[len(labels)-1]
	if last == "" {
		return false
	}
	if strings.Trim(last, "0123456789") == "" {
		return true
	}
	return (strings.HasPrefix(last, "0x") || strings.HasPrefix(last, "0X")) &&
		strings.Trim(last[2:], "0123456789abcdefABCDEF") == ""
}

// hostNameProblem says what makes a lower-case host no name a browser sends, or returns "": a name is ASCII letters,
// digits, "-", "_" and ".", with no empty label but a final one.
func hostNameProblem(host string) string {
	for _, c := range host {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == '.') {
			return fmt.Sprintf("the host %q holds %q, and a host name is ASCII letters, digits, \"-\", \"_\" and \".\"",
				host, string(c))
		}
	}
	labels := strings.Split(host, ".")
	for i, l := range labels {
		if l == "" && !(i == len(labels)-1 && i > 0) {
			return fmt.Sprintf("the host %q has an empty label", host)
		}
	}
	return ""
}

// ipv6AsSent is an IPv6 address as the URL standard serializes it: eight groups of lower-case hexadecimal without
// leading zeros, the first longest run of two or more zero groups written "::". netip's String writes an IPv4-mapped
// address in dotted form (::ffff:127.0.0.1), which a browser does not (::ffff:7f00:1).
func ipv6AsSent(a netip.Addr) string {
	b := a.As16()
	var g [8]uint16
	for i := range g {
		g[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
	}
	start, length := -1, 0
	for i := 0; i < 8; {
		if g[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && g[j] == 0 {
			j++
		}
		if j-i > length && j-i >= 2 {
			start, length = i, j-i
		}
		i = j
	}
	var s strings.Builder
	for i := 0; i < 8; i++ {
		if i == start {
			s.WriteString("::")
			i += length - 1
			continue
		}
		if s.Len() > 0 && !strings.HasSuffix(s.String(), ":") {
			s.WriteByte(':')
		}
		s.WriteString(strconv.FormatUint(uint64(g[i]), 16))
	}
	return s.String()
}
