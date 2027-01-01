package vfs

import (
	"io/fs"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

func newDB(t *testing.T) *Mem {
	t.Helper()
	m := NewMem()
	must(t, m.MkdirAll("db"))
	return m
}

func TestCrashKeepsOnlySyncedState(t *testing.T) {
	tests := []struct {
		name              string
		syncFile, syncDir bool
		want              string
		wantErr           error
	}{
		{"nothing synced", false, false, "", fs.ErrNotExist},
		{"file synced, name not", true, false, "", fs.ErrNotExist},
		{"name synced, file not", false, true, "", nil},
		{"both synced", true, true, "data", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newDB(t)
			must(t, writeFile(m, "db/f", "data", tt.syncFile))
			if tt.syncDir {
				must(t, m.SyncDir("db"))
			}
			got, err := readFile(m.Crash(nil), "db/f")
			wantErr(t, err, tt.wantErr)
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCrashUndoesUnsyncedRemoveAndRename(t *testing.T) {
	m := newDB(t)
	must(t, writeFile(m, "db/a", "a", true))
	must(t, writeFile(m, "db/b", "b", true))
	must(t, m.SyncDir("db"))
	must(t, m.Remove("db/a"))
	must(t, m.Rename("db/b", "db/c"))

	after := m.Crash(nil)
	wantFile(t, after, "db/a", "a")
	wantFile(t, after, "db/b", "b")
	_, err := after.Open("db/c")
	wantErr(t, err, fs.ErrNotExist)
}

func TestRandomCrashTearsUnsyncedTail(t *testing.T) {
	m := newDB(t)
	f, err := m.Create("db/f")
	must(t, err)
	_, err = f.Write([]byte("safe"))
	must(t, err)
	must(t, f.Sync())
	must(t, m.SyncDir("db"))
	_, err = f.Write([]byte("risky"))
	must(t, err)

	sizes := map[int]bool{}
	for seed := range uint64(200) {
		got, err := readFile(m.Crash(rand.New(rand.NewPCG(seed, 0))), "db/f")
		must(t, err)
		if !strings.HasPrefix("saferisky", got) || len(got) < len("safe") {
			t.Fatalf("seed %d left %q", seed, got)
		}
		sizes[len(got)] = true
	}
	if len(sizes) != len("risky")+1 {
		t.Fatalf("saw surviving sizes %v, want every length from 4 to 9", sizes)
	}
}

func TestCrashedFilesystemRejectsEverything(t *testing.T) {
	m := newDB(t)
	f, err := m.Create("db/f")
	must(t, err)
	m.Inject(CrashAt(m.Ops() + 1))
	n, err := f.Write([]byte("data"))
	wantErr(t, err, ErrCrashed)
	if n != 2 {
		t.Fatalf("torn write reported %d bytes, want 2", n)
	}
	n, err = f.Write([]byte("data"))
	wantErr(t, err, ErrCrashed)
	if n != 0 {
		t.Fatalf("write after crash reported %d bytes, want 0", n)
	}
	wantErr(t, f.Sync(), ErrCrashed)
	_, err = m.Open("db/f")
	wantErr(t, err, ErrCrashed)
	_, err = m.List("db")
	wantErr(t, err, ErrCrashed)
}

func TestFailedWriteIsPartialAndRecoverable(t *testing.T) {
	m := newDB(t)
	f, err := m.Create("db/f")
	must(t, err)
	m.Inject(FailAt(m.Ops() + 1))
	n, err := f.Write([]byte("abcd"))
	wantErr(t, err, ErrInjected)
	if n != 2 {
		t.Fatalf("failed write reported %d bytes, want 2", n)
	}
	_, err = f.Write([]byte("xy"))
	must(t, err)
	wantFile(t, m, "db/f", "abxy")
}

func TestRetryingFailedSyncDoesNotSaveData(t *testing.T) {
	m := newDB(t)
	f, err := m.Create("db/f")
	must(t, err)
	must(t, m.SyncDir("db"))
	_, err = f.Write([]byte("data"))
	must(t, err)

	failed := false
	m.Inject(func(op Op) error {
		if op.Kind == OpSync && op.Name == "db/f" && !failed {
			failed = true
			return ErrInjected
		}
		return nil
	})
	wantErr(t, f.Sync(), ErrInjected)
	must(t, f.Sync())
	wantFile(t, m.Crash(nil), "db/f", "")
}

func TestRetryingFailedSyncDirDoesNotSaveNames(t *testing.T) {
	m := newDB(t)
	must(t, writeFile(m, "db/f", "data", true))
	m.Inject(FailAt(m.Ops() + 1))
	wantErr(t, m.SyncDir("db"), ErrInjected)
	must(t, m.SyncDir("db"))
	_, err := m.Crash(nil).Open("db/f")
	wantErr(t, err, fs.ErrNotExist)
}

func replaceSafely(fsys FS, data string) error {
	if err := writeFile(fsys, "db/tmp", data, true); err != nil {
		return err
	}
	if err := fsys.Rename("db/tmp", "db/current"); err != nil {
		return err
	}
	return fsys.SyncDir("db")
}

func replaceWithoutFileSync(fsys FS, data string) error {
	if err := writeFile(fsys, "db/tmp", data, false); err != nil {
		return err
	}
	if err := fsys.Rename("db/tmp", "db/current"); err != nil {
		return err
	}
	return fsys.SyncDir("db")
}

func replaceWithoutDirSync(fsys FS, data string) error {
	if err := writeFile(fsys, "db/tmp", data, true); err != nil {
		return err
	}
	return fsys.Rename("db/tmp", "db/current")
}

func replaceSurvivesEveryCrash(t *testing.T, replace func(FS, string) error) bool {
	t.Helper()
	for n := 1; ; n++ {
		m := newDB(t)
		must(t, replaceSafely(m, "old"))
		m.Inject(CrashAt(m.Ops() + n))
		err := replace(m, "new")
		if err != nil {
			wantErr(t, err, ErrCrashed)
		}
		for seed := range uint64(51) {
			var rng *rand.Rand
			if seed > 0 {
				rng = rand.New(rand.NewPCG(seed, 0))
			}
			got, readErr := readFile(m.Crash(rng), "db/current")
			must(t, readErr)
			if got != "new" && (got != "old" || err == nil) {
				return false
			}
		}
		if err == nil {
			return true
		}
	}
}

func TestAtomicReplaceUnderCrashes(t *testing.T) {
	tests := []struct {
		name    string
		replace func(FS, string) error
		want    bool
	}{
		{"safe", replaceSafely, true},
		{"missing file sync", replaceWithoutFileSync, false},
		{"missing dir sync", replaceWithoutDirSync, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := replaceSurvivesEveryCrash(t, tt.replace); got != tt.want {
				t.Fatalf("survives every crash = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMemConcurrentUse(t *testing.T) {
	m := newDB(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := "db/" + string(rune('a'+i))
			for range 50 {
				if err := writeFile(m, name, "data", true); err != nil {
					t.Error(err)
				}
				if _, err := readFile(m, name); err != nil {
					t.Error(err)
				}
				if err := m.Remove(name); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	names, err := m.List("db")
	must(t, err)
	if len(names) != 0 {
		t.Fatalf("left over files %v", names)
	}
}
