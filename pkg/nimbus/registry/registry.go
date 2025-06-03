package registry

import "github.com/andrewheberle/flarefs/pkg/nimbus/metadata"

type Registry interface {
	Get(path string) (metadata.Manager, error)
	Create(path string) error
	Delete(path string) error
}
