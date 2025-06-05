package metadata

type Manager interface {
	Children() []*Metadata
	Has(name string) (*Metadata, bool)
	Update(children []*Metadata)
}
