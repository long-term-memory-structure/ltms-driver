package ident

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The test process's own uid, and a uid that is certainly not it. The accepted
// case cannot be built by chowning anything — an unprivileged test cannot give
// a file away — so it is built the other way round: the file stays this
// process's and the PRINCIPAL names somebody else.
func selfUID(t *testing.T) uint32 {
	t.Helper()
	return uint32(os.Getuid())
}

func principalWithUID(uid uint32) Principal {
	return Principal{
		Authority: AuthorityLocal,
		Name:      "driver-uspcs",
		ID:        strconv.FormatUint(uint64(uid), 10) + ":" + strconv.FormatUint(uint64(uid), 10),
	}
}

// The accepted case, first, and it is written first ON PURPOSE. Every other arm
// of this test is a NEGATIVE, and a function that refused everything would
// satisfy all of them — a suite made entirely of refusals is green over an
// implementation that never accepts anything.
func TestOwnershipAcceptsAFileTheSubstrateCanNeitherWriteNorReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.md")
	if err := os.WriteFile(path, []byte("the disposition"), 0o644); err != nil {
		t.Fatalf("writing the override: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod the directory: %v", err)
	}

	p := principalWithUID(selfUID(t) + 1) // a substrate that is NOT the file's owner
	if err := VerifyOwnedBySameAuthority(path, p); err != nil {
		t.Fatalf("VerifyOwnedBySameAuthority refused a file the substrate cannot touch: %v", err)
	}
}

// ★ THE ARM THE FUNCTION EXISTS FOR: the file is the substrate's own. A set the
// substrate can widen is a set the substrate issued, and a disposition the
// substrate can write is a disposition the substrate wrote.
func TestOwnershipRefusesAFileTheSubstrateOwns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.md")
	if err := os.WriteFile(path, []byte("whatever I like"), 0o644); err != nil {
		t.Fatalf("writing the override: %v", err)
	}

	err := VerifyOwnedBySameAuthority(path, principalWithUID(selfUID(t)))
	if !errors.Is(err, ErrNotOwnedBySameAuthority) {
		t.Fatalf("error = %v, want ErrNotOwnedBySameAuthority", err)
	}
	if !strings.Contains(err.Error(), "the account this substrate runs as") {
		t.Errorf("the refusal does not say WHY: %v", err)
	}
}

// ⚠ THE DIRECTORY ARM. A file the substrate cannot write is still replaceable
// if it can rename the directory the file sits in, so the parent is held to the
// same rule. This is the arm easiest to leave out and the one that makes the
// other arms worth anything.
func TestOwnershipRefusesAReplaceableDirectory(t *testing.T) {
	other := principalWithUID(selfUID(t) + 1)

	t.Run("a world-writable directory", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "main.md")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("writing: %v", err)
		}
		if err := os.Chmod(dir, 0o777); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		err := VerifyOwnedBySameAuthority(path, other)
		if !errors.Is(err, ErrNotOwnedBySameAuthority) {
			t.Fatalf("error = %v, want ErrNotOwnedBySameAuthority", err)
		}
		if !strings.Contains(err.Error(), "rename the directory") {
			t.Errorf("the refusal does not name the mechanism: %v", err)
		}
	})

	t.Run("a directory the substrate owns", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "main.md")
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("writing: %v", err)
		}
		// The file is somebody else's as far as the principal is concerned;
		// the DIRECTORY is this process's, which is enough.
		if err := VerifyOwnedBySameAuthority(path, principalWithUID(selfUID(t))); !errors.Is(err, ErrNotOwnedBySameAuthority) {
			t.Fatalf("error = %v, want ErrNotOwnedBySameAuthority", err)
		}
	})
}

func TestOwnershipRefusesWhatTheOwnerDidNotSolelyAssert(t *testing.T) {
	other := principalWithUID(selfUID(t) + 1)

	// ⚠ `says` is not decoration. The symlink arm read GREEN under mutation
	// with the symlink branch DELETED, because os.Lstat already makes a symlink
	// fail the regular-file arm: two guards, one observable refusal, so the
	// test could not tell which one fired — the masking shape this suite is
	// written against. The message is what actually differs, and an operator
	// told "the mode of what it points at says nothing about who may re-point
	// it" is told something the generic refusal does not say. So the message is
	// asserted, and the mutation goes red.
	for _, c := range []struct {
		name  string
		build func(t *testing.T, dir string) string
		want  error
		says  string
	}{
		{
			"a group-writable file",
			func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "main.md")
				if err := os.WriteFile(p, []byte("x"), 0o664); err != nil {
					t.Fatal(err)
				}
				// ⚠ CHMOD AFTER THE WRITE. os.WriteFile's mode passes through
				// the process umask, so the permissive bits this case exists to
				// produce were being masked off and the case was asserting a
				// refusal over a file that was already 0644. Found by running
				// it: both arms returned nil.
				if err := os.Chmod(p, 0o664); err != nil {
					t.Fatal(err)
				}
				return p
			},
			ErrNotOwnedBySameAuthority,
			"writable beyond its owner",
		},
		{
			"a world-writable file",
			func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "main.md")
				if err := os.WriteFile(p, []byte("x"), 0o666); err != nil {
					t.Fatal(err)
				}
				// ⚠ CHMOD AFTER THE WRITE. os.WriteFile's mode passes through
				// the process umask, so the permissive bits this case exists to
				// produce were being masked off and the case was asserting a
				// refusal over a file that was already 0644. Found by running
				// it: both arms returned nil.
				if err := os.Chmod(p, 0o666); err != nil {
					t.Fatal(err)
				}
				return p
			},
			ErrNotOwnedBySameAuthority,
			"writable beyond its owner",
		},
		{
			"a symlink, whose target's mode says nothing about who may re-point it",
			func(t *testing.T, dir string) string {
				target := filepath.Join(dir, "real.md")
				if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(dir, "main.md")
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
				return p
			},
			ErrNotOwnedBySameAuthority,
			"is a symlink",
		},
		{
			"a directory where a file belongs",
			func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "main.md")
				if err := os.Mkdir(p, 0o755); err != nil {
					t.Fatal(err)
				}
				return p
			},
			ErrNotOwnedBySameAuthority,
			"not a regular file",
		},
		{
			"a path that is not there at all",
			func(t *testing.T, dir string) string { return filepath.Join(dir, "absent.md") },
			ErrNotOwnedBySameAuthority,
			"no such file",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := c.build(t, dir)
			err := VerifyOwnedBySameAuthority(path, other)
			if !errors.Is(err, c.want) {
				t.Fatalf("error = %v, want %v", err, c.want)
			}
			if !strings.Contains(err.Error(), c.says) {
				t.Errorf("the refusal does not say %q, so it does not distinguish this case from any other: %v", c.says, err)
			}
		})
	}
}

// ⚠ IT REFUSES WHERE IT CANNOT MEASURE. A nil error on any of these would be a
// verification reported and never performed, over exactly the file the check
// exists to guard.
func TestOwnershipRefusesWhereItCannotMeasure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.md")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("writing: %v", err)
	}

	for _, c := range []struct {
		name string
		p    Principal
	}{
		{"an AD principal, whose id is a SID and not a uid", Principal{Authority: AuthorityAD, ID: "S-1-5-21-1"}},
		{"a principal with no authority", Principal{ID: "1000:1000"}},
		{"an authority nobody has", Principal{Authority: AuthorityKind(200), ID: "1000:1000"}},
		{"an id in no known form", Principal{Authority: AuthorityLocal, ID: "driver-uspcs"}},
		{"an id whose first field is not a number", Principal{Authority: AuthorityLocal, ID: "uspcs:uspcs"}},
		{"an empty id", Principal{Authority: AuthorityLocal}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := VerifyOwnedBySameAuthority(path, c.p); !errors.Is(err, ErrOwnershipUnverifiable) {
				t.Fatalf("error = %v, want ErrOwnershipUnverifiable", err)
			}
		})
	}
}
