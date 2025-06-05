package registry

import (
	"errors"

	"github.com/andrewheberle/flarefs/pkg/nimbus/metadata"
)

var (
	ErrExists         = errors.New("path already exists")
	ErrNotFound       = errors.New("path not found")
	ErrParentNotFound = errors.New("parent path not found")
	ErrFileExists     = errors.New("path already exists as a file")
)

type Registry interface {
	Get(path string) (self metadata.Manager, err error)
	Create(path string) error
	Delete(path string) error
}
