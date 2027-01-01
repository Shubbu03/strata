package vfs

import (
	"errors"
	"io"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

var (
	ErrInjected = errors.New("vfs: injected fault")
	ErrCrashed  = errors.New("vfs: filesystem crashed")
)

type OpKind string

const (
	OpCreate  OpKind = "create"
	OpWrite   OpKind = "write"
	OpSync    OpKind = "sync"
	OpRename  OpKind = "rename"
	OpRemove  OpKind = "remove"
	OpMkdir   OpKind = "mkdir"
	OpSyncDir OpKind = "syncdir"
)

type Op struct {
	Index int
	Kind  OpKind
	Name  string
}

type Fault func(Op) error

func FailAt(n int) Fault {
	return func(op Op) error {
		if op.Index == n {
			return ErrInjected
		}
		return nil
	}
}

func CrashAt(n int) Fault {
	return func(op Op) error {
		if op.Index == n {
			return ErrCrashed
		}
		return nil
	}
}

type Mem struct {
	mu      sync.Mutex
	dirs    map[string]*memDir
	fault   Fault
	ops     int
	crashed bool
}

type dirChange func(entries map[string]*inode)

type memDir struct {
	live       map[string]*inode
	durable    map[string]*inode
	pending    []dirChange
	syncFailed bool
}

type inode struct {
	data       []byte
	synced     int
	syncFailed bool
}

type memFile struct {
	fs       *Mem
	node     *inode
	name     string
	writable bool
	closed   bool
}

func NewMem() *Mem {
	return &Mem{dirs: map[string]*memDir{}}
}

func (m *Mem) Inject(f Fault) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fault = f
}

func (m *Mem) Ops() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ops
}

func (m *Mem) Crash(rng *rand.Rand) *Mem {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crashed = true

	after := NewMem()
	for _, path := range slices.Sorted(maps.Keys(m.dirs)) {
		d := m.dirs[path]
		entries := maps.Clone(d.durable)
		for _, change := range d.pending[:survivors(rng, len(d.pending))] {
			change(entries)
		}
		for _, name := range slices.Sorted(maps.Keys(entries)) {
			n := entries[name]
			size := n.synced + survivors(rng, len(n.data)-n.synced)
			entries[name] = &inode{data: slices.Clone(n.data[:size]), synced: size}
		}
		after.dirs[path] = &memDir{live: entries, durable: maps.Clone(entries)}
	}
	return after
}

func survivors(rng *rand.Rand, n int) int {
	if rng == nil {
		return 0
	}
	return rng.IntN(n + 1)
}

func (m *Mem) begin(kind OpKind, name string) error {
	if m.crashed {
		return ErrCrashed
	}
	m.ops++
	if m.fault == nil {
		return nil
	}
	err := m.fault(Op{Index: m.ops, Kind: kind, Name: name})
	if errors.Is(err, ErrCrashed) {
		m.crashed = true
	}
	return err
}

func (m *Mem) lookup(name string) (*memDir, string, *inode) {
	d := m.dirs[filepath.Dir(name)]
	base := filepath.Base(name)
	if d == nil {
		return nil, base, nil
	}
	return d, base, d.live[base]
}

func (d *memDir) apply(change dirChange) {
	change(d.live)
	d.pending = append(d.pending, change)
}

func (m *Mem) Create(name string) (File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(OpCreate, name); err != nil {
		return nil, pathError("create", name, err)
	}
	d, base, existing := m.lookup(name)
	if d == nil {
		return nil, pathError("create", name, fs.ErrNotExist)
	}
	if existing != nil {
		return nil, pathError("create", name, fs.ErrExist)
	}
	n := &inode{}
	d.apply(func(entries map[string]*inode) { entries[base] = n })
	return &memFile{fs: m, node: n, name: name, writable: true}, nil
}

func (m *Mem) Open(name string) (File, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.crashed {
		return nil, pathError("open", name, ErrCrashed)
	}
	_, _, n := m.lookup(name)
	if n == nil {
		return nil, pathError("open", name, fs.ErrNotExist)
	}
	return &memFile{fs: m, node: n, name: name}, nil
}

func (m *Mem) Rename(oldName, newName string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fail := func(err error) error {
		return &os.LinkError{Op: "rename", Old: oldName, New: newName, Err: err}
	}
	if err := m.begin(OpRename, oldName); err != nil {
		return fail(err)
	}
	if filepath.Dir(oldName) != filepath.Dir(newName) {
		return fail(ErrCrossDir)
	}
	d, from, n := m.lookup(oldName)
	if n == nil {
		return fail(fs.ErrNotExist)
	}
	to := filepath.Base(newName)
	if from == to {
		return nil
	}
	d.apply(func(entries map[string]*inode) {
		entries[to] = n
		delete(entries, from)
	})
	return nil
}

func (m *Mem) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(OpRemove, name); err != nil {
		return pathError("remove", name, err)
	}
	d, base, n := m.lookup(name)
	if n == nil {
		return pathError("remove", name, fs.ErrNotExist)
	}
	d.apply(func(entries map[string]*inode) { delete(entries, base) })
	return nil
}

func (m *Mem) List(dir string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.crashed {
		return nil, pathError("list", dir, ErrCrashed)
	}
	d := m.dirs[filepath.Clean(dir)]
	if d == nil {
		return nil, pathError("list", dir, fs.ErrNotExist)
	}
	return slices.Sorted(maps.Keys(d.live)), nil
}

func (m *Mem) MkdirAll(dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(OpMkdir, dir); err != nil {
		return pathError("mkdir", dir, err)
	}
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		if m.dirs[path] == nil {
			m.dirs[path] = &memDir{live: map[string]*inode{}, durable: map[string]*inode{}}
		}
		if path == filepath.Dir(path) {
			return nil
		}
	}
}

func (m *Mem) SyncDir(dir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.begin(OpSyncDir, dir)
	d := m.dirs[filepath.Clean(dir)]
	if d == nil && err == nil {
		err = fs.ErrNotExist
	}
	if err != nil {
		if d != nil {
			d.syncFailed = true
		}
		return pathError("syncdir", dir, err)
	}
	if d.syncFailed {
		return nil
	}
	for _, change := range d.pending {
		change(d.durable)
	}
	d.pending = nil
	return nil
}

func (f *memFile) Write(p []byte) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if f.closed {
		return 0, pathError("write", f.name, fs.ErrClosed)
	}
	if !f.writable {
		return 0, pathError("write", f.name, fs.ErrPermission)
	}
	wasCrashed := f.fs.crashed
	if err := f.fs.begin(OpWrite, f.name); err != nil {
		n := 0
		if !wasCrashed {
			n = len(p) / 2
			f.node.data = append(f.node.data, p[:n]...)
		}
		return n, pathError("write", f.name, err)
	}
	f.node.data = append(f.node.data, p...)
	return len(p), nil
}

func (f *memFile) Sync() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if f.closed {
		return pathError("sync", f.name, fs.ErrClosed)
	}
	if err := f.fs.begin(OpSync, f.name); err != nil {
		f.node.syncFailed = true
		return pathError("sync", f.name, err)
	}
	if !f.node.syncFailed {
		f.node.synced = len(f.node.data)
	}
	return nil
}

func (f *memFile) ReadAt(p []byte, off int64) (int, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if err := f.readable(); err != nil {
		return 0, pathError("read", f.name, err)
	}
	if off < 0 {
		return 0, pathError("read", f.name, fs.ErrInvalid)
	}
	if off >= int64(len(f.node.data)) {
		return 0, io.EOF
	}
	n := copy(p, f.node.data[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (f *memFile) Size() (int64, error) {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if err := f.readable(); err != nil {
		return 0, pathError("size", f.name, err)
	}
	return int64(len(f.node.data)), nil
}

func (f *memFile) Close() error {
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	if f.closed {
		return pathError("close", f.name, fs.ErrClosed)
	}
	f.closed = true
	return nil
}

func (f *memFile) readable() error {
	if f.closed {
		return fs.ErrClosed
	}
	if f.fs.crashed {
		return ErrCrashed
	}
	return nil
}

func pathError(op, name string, err error) error {
	return &fs.PathError{Op: op, Path: name, Err: err}
}
