package manager

import "github.com/andrewheberle/flarefs/pkg/nimbus"

type MetadataManager interface {
	Children() []*nimbus.Metadata
	Has(name string) (*nimbus.Metadata, bool)
	Update(children []*nimbus.Metadata)
}
