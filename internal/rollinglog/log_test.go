package rollinglog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBoundedRotation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "client.log")
	w, e := Open(p, 8)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	for _, s := range []string{"11111111", "22222222", "3333"} {
		if _, e = w.Write([]byte(s)); e != nil {
			t.Fatal(e)
		}
	}
	a, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p + ".1")
	if e != nil {
		t.Fatal(e)
	}
	if string(a) != "3333" || string(b) != "22222222" {
		t.Fatal("unexpected rotated files", string(a), string(b))
	}
}
