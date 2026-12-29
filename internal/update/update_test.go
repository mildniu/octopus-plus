package update

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPlusRelease(t *testing.T) {
	if releasesAPI != "https://api.github.com/repos/mildniu/octopus-plus/releases" {
		t.Fatal(releasesAPI)
	}
	for _, c := range []struct {
		current, latest string
		want            bool
	}{
		{"dev", "v0.8.48-plus.1", true},
		{"v0.8.48-plus.9", "v0.8.48-plus.10", true},
		{"v0.8.48-plus.9", "v0.8.49-plus.1", true},
		{"v0.8.48-plus.1", "v0.8.48-plus.1", false},
		{"v0.8.49-plus.1", "v0.8.48-plus.9", false},
		{"v0.8.48-plus.1", "v0.8.49", false},
	} {
		if newer(c.current, c.latest) != c.want {
			t.Errorf("%+v", c)
		}
	}
}

func TestArchiveInstall(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "octopus")
	if err := os.WriteFile(target, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../octopus", "README.md", "octopus"} {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte("new")); err != nil {
			t.Fatal(err)
		}
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		data := buf.Bytes()
		a := releaseAsset{Size: int64(len(data)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))}
		if a.verify(data) != nil || a.verify(append([]byte{1}, data[1:]...)) == nil {
			t.Fatal("asset verification failed")
		}
		err = installArchive(data, target, "octopus")
		if (err == nil) != (name == "octopus") {
			t.Fatalf("%s: %v", name, err)
		}
		want := "old"
		if name == "octopus" {
			want = "new"
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != want {
			t.Fatalf("%q %v", got, err)
		}
	}
}
