package dag

// A BLOB ID IS A HASH, AND NOTHING ELSE REACHES THE DISK.
//
// The read_blob tool hands the MODEL's id to GetBlob, and GetBlob built a path from it after checking only that it
// had two characters: "../" walked out of the store, so a prompt-injected model could read any file the daemon's
// account can read (found by the public candidate's claims run, 2026-11-21). These arms pin the id to what PutBlob
// writes, the 64 lowercase hex digits of the content's SHA-256, and keep a real blob readable.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGetBlobRefusesAnIDThatIsNotAHash(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secret, []byte("the operator's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(filepath.Join(root, "store"))
	if err != nil {
		t.Fatal(err)
	}
	// from <store>/blobs/<id[:2]>/<id> back up to <root>/secret.txt
	ids := []string{
		"../../../secret.txt",
		"../../../../" + strings.TrimPrefix(secret, "/"),
		secret,
		"..",
		strings.Repeat("A", 64),       // uppercase hex is not what PutBlob writes
		strings.Repeat("a", 63),       // one short
		strings.Repeat("a", 65),       // one long
		strings.Repeat("a", 63) + "/", // a separator inside
		"",
	}
	// Hex ids that are NOT PutBlob's form, each planted as a real file where a path built from it would land, so a
	// check that is only "no dots or slashes" still reads them: a 2-digit id, and an uppercase one.
	for _, id := range []string{"ab", strings.Repeat("A", 64)} {
		p := filepath.Join(root, "store", "blobs", id[:2], id)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("the operator's file"), 0o600); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		b, err := s.GetBlob(id)
		if err == nil || len(b) > 0 {
			t.Errorf("GetBlob(%q) = %q, %v; want an error and no bytes", id, b, err)
		}
		if strings.Contains(string(b), "the operator's file") {
			t.Errorf("GetBlob(%q) read a file outside the store", id)
		}
	}
}

func TestARealBlobIsStillRead(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.PutBlob([]byte("tool output"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.GetBlob(id)
	if err != nil || string(b) != "tool output" {
		t.Fatalf("GetBlob(%q) = %q, %v; want the stored bytes", id, b, err)
	}
}
