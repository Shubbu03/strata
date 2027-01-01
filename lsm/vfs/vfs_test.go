package vfs

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
)

func forEachFS(t *testing.T, test func(t *testing.T, fsys FS, dir string)) {
	for name, fsys := range map[string]FS{"os": OS(), "mem": NewMem()} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "a", "b")
			must(t, fsys.MkdirAll(dir))
			test(t, fsys, dir)
		})
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantErr(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got error %v, want %v", got, want)
	}
}

func writeFile(fsys FS, name, data string, sync bool) (err error) {
	f, err := fsys.Create(name)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write([]byte(data)); err != nil {
		return err
	}
	if sync {
		return f.Sync()
	}
	return nil
}

func readFile(fsys FS, name string) (string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	size, err := f.Size()
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.NewSectionReader(f, 0, size))
	return string(data), err
}

func wantFile(t *testing.T, fsys FS, name, want string) {
	t.Helper()
	got, err := readFile(fsys, name)
	must(t, err)
	if got != want {
		t.Fatalf("%s contains %q, want %q", name, got, want)
	}
}

func TestReadAndWrite(t *testing.T) {
	forEachFS(t, func(t *testing.T, fsys FS, dir string) {
		name := filepath.Join(dir, "f")
		f, err := fsys.Create(name)
		must(t, err)
		for _, s := range []string{"hello ", "world"} {
			n, err := f.Write([]byte(s))
			must(t, err)
			if n != len(s) {
				t.Fatalf("wrote %d bytes, want %d", n, len(s))
			}
		}
		must(t, f.Sync())

		buf := make([]byte, 5)
		_, err = f.ReadAt(buf, 6)
		must(t, err)
		if string(buf) != "world" {
			t.Fatalf("read %q", buf)
		}
		n, err := f.ReadAt(buf, 9)
		wantErr(t, err, io.EOF)
		if n != 2 {
			t.Fatalf("short read returned %d bytes, want 2", n)
		}
		_, err = f.ReadAt(buf, 100)
		wantErr(t, err, io.EOF)
		if _, err = f.ReadAt(buf, -1); err == nil {
			t.Fatal("negative offset succeeded")
		}

		must(t, f.Close())
		wantErr(t, f.Close(), fs.ErrClosed)
		wantErr(t, f.Sync(), fs.ErrClosed)
		_, err = f.Write(buf)
		wantErr(t, err, fs.ErrClosed)
		wantFile(t, fsys, name, "hello world")
	})
}

func TestNamespace(t *testing.T) {
	forEachFS(t, func(t *testing.T, fsys FS, dir string) {
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		must(t, writeFile(fsys, a, "one", true))
		must(t, writeFile(fsys, b, "two", true))
		_, err := fsys.Create(a)
		wantErr(t, err, fs.ErrExist)

		must(t, fsys.Rename(a, a))
		must(t, fsys.Rename(a, b))
		wantFile(t, fsys, b, "one")
		_, err = fsys.Open(a)
		wantErr(t, err, fs.ErrNotExist)
		wantErr(t, fsys.Rename(a, b), fs.ErrNotExist)
		wantErr(t, fsys.Rename(b, filepath.Join(filepath.Dir(dir), "b")), ErrCrossDir)

		must(t, writeFile(fsys, a, "three", true))
		names, err := fsys.List(dir)
		must(t, err)
		if !slices.Equal(names, []string{"a", "b"}) {
			t.Fatalf("listed %v", names)
		}
		must(t, fsys.Remove(a))
		wantErr(t, fsys.Remove(a), fs.ErrNotExist)
		must(t, fsys.SyncDir(dir))
		must(t, fsys.MkdirAll(dir))
		wantFile(t, fsys, b, "one")
	})
}

func TestMissingDirectory(t *testing.T) {
	forEachFS(t, func(t *testing.T, fsys FS, dir string) {
		gone := filepath.Join(dir, "gone")
		_, err := fsys.Create(filepath.Join(gone, "f"))
		wantErr(t, err, fs.ErrNotExist)
		_, err = fsys.List(gone)
		wantErr(t, err, fs.ErrNotExist)
		wantErr(t, fsys.SyncDir(gone), fs.ErrNotExist)
	})
}

func TestOpenIsReadOnlyAndOutlivesRemove(t *testing.T) {
	forEachFS(t, func(t *testing.T, fsys FS, dir string) {
		name := filepath.Join(dir, "f")
		must(t, writeFile(fsys, name, "data", true))
		f, err := fsys.Open(name)
		must(t, err)
		defer f.Close()
		if _, err := f.Write([]byte("x")); err == nil {
			t.Fatal("wrote through a read-only handle")
		}
		must(t, fsys.Remove(name))
		buf := make([]byte, 4)
		_, err = f.ReadAt(buf, 0)
		must(t, err)
		if string(buf) != "data" {
			t.Fatalf("read %q after remove", buf)
		}
	})
}
