package main

import (
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"testing"
)

func TestLocalUNCPath(t *testing.T) {
	const native = `\\server\share\dir\a.txt`
	for _, p := range []string{native, `\\?\UNC\server\share\dir\a.txt`} {
		local := path.Join(path.Dir(localPath(p)), "a.txt")
		if got := nativePath(local); got != native {
			t.Fatalf("joined path %q resolves to %q, want %q", local, got, native)
		}
	}
}

func TestLocalUNCShare(t *testing.T) {
	dir := t.TempDir()
	volume := filepath.VolumeName(dir)
	if volume != "C:" && volume != "c:" {
		t.Skip("temporary directory is outside C:")
	}
	unc := `\\localhost\C$` + dir[len(volume):]
	if _, err := os.Stat(unc); err != nil {
		t.Skipf("administrative share is unavailable: %v", err)
	}
	a := NewApp()
	t.Cleanup(func() { a.shutdown(context.Background()) })
	root := a.LocalPath(unc)
	p := path.Join(root, "a.txt")
	if _, err := a.SaveEditedFile("local", p, "needle", "", "", false); err != nil {
		t.Fatal(err)
	}
	if got, err := a.OpenFileForEdit("local", p); got.Content != "needle" || err != nil {
		t.Fatalf("open = %+v, %v", got, err)
	}
	if got, err := a.ListDir("local", root); got.Path != root || len(got.Entries) != 1 || got.Entries[0].Name != "a.txt" || err != nil {
		t.Fatalf("list = %+v, %v", got, err)
	}
	renamed := path.Join(root, "b.txt")
	if err := a.Rename("local", p, renamed); err != nil {
		t.Fatal(err)
	}
	if exists, err := a.FileExists("local", renamed); !exists || err != nil {
		t.Fatalf("exists = %v, %v", exists, err)
	}
	if got, err := a.FindInFiles("local", FindQuery{Dir: root, Pattern: "needle"}); len(got.Matches) != 1 || got.Matches[0].Path != renamed || err != nil {
		t.Fatalf("find = %+v, %v", got, err)
	}
}

func TestLocalRemoveJunction(t *testing.T) {
	a := NewApp()
	defer a.shutdown(context.Background())
	root, outside := t.TempDir(), t.TempDir()
	keep := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/j", filepath.Join(root, "junction"), outside).CombinedOutput(); err != nil {
		t.Fatalf("create junction: %v: %s", err, out)
	}
	got, err := a.FindInFiles("local", FindQuery{Dir: localPath(root), Pattern: "keep", Recursive: true})
	if err != nil || len(got.Matches) != 0 {
		t.Fatalf("find entered junction: %+v, %v", got, err)
	}
	through := localPath(filepath.Join(root, "junction", "keep.txt"))
	if _, err := a.SaveEditedFile("local", through, "updated", "", "", false); err != nil {
		t.Fatal(err)
	}
	if err := a.Remove("local", []string{localPath(root)}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(keep); err != nil || string(b) != "updated" {
		t.Fatalf("junction target = %q, %v", b, err)
	}
}

func TestLocalWindowsDrives(t *testing.T) {
	a := NewApp()
	defer a.shutdown(context.Background())
	root, err := a.ListDir("local", "/")
	if err != nil || len(root.Entries) == 0 {
		t.Fatalf("drive listing = %+v, %v", root, err)
	}
	volume := filepath.VolumeName(t.TempDir())
	for _, p := range a.LocalPlaces() {
		if p.ID != "drive" || filepath.VolumeName(nativePath(p.Path)) != volume {
			continue
		}
		for _, drivePath := range []string{p.Path, "/" + volume} {
			list, err := a.ListDir("local", drivePath)
			if err != nil || !isDriveRoot(list.Path) {
				t.Fatalf("drive path %s: %+v, %v", drivePath, list, err)
			}
		}
		return
	}
	t.Fatal("LocalPlaces did not return a drive")
}
