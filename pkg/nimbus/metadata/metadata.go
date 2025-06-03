package metadata

import "github.com/andrewheberle/flarefs/pkg/nimbus"

type Manager interface {
	Children() []*nimbus.Metadata
	Has(name string) (*nimbus.Metadata, bool)
	Update(children []*nimbus.Metadata)
}
