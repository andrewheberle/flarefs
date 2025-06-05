package metadata

const (
	FILE_ATTR_OFFLINE        = 0x00001000
	FILE_ATTR_RECALL_ON_OPEN = 0x00040000
)

func DirFlags() uint32 {
	// return FILE_ATTR_OFFLINE | FILE_ATTR_RECALL_ON_OPEN
	return 0
}

func FileFlags() uint32 {
	// return FILE_ATTR_OFFLINE | FILE_ATTR_RECALL_ON_OPEN
	return 0
}
