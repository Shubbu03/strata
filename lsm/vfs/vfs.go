package vfs

import (
	"errors"
	"io"
)

var ErrCrossDir = errors.New("vfs: rename across directories")

type FS interface {
	Create(name string) (File, error)
	Open(name string) (File, error)
	Rename(oldName, newName string) error
	Remove(name string) error
	List(dir string) ([]string, error)
	MkdirAll(dir string) error
	SyncDir(dir string) error
}

type File interface {
	io.Writer
	io.ReaderAt
	io.Closer
	Sync() error
	Size() (int64, error)
}
