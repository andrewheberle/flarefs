package nimbus

const (
	FILE_ATTR_OFFLINE        = 0x00001000
	FILE_ATTR_RECALL_ON_OPEN = 0x00040000
)

func dirFlags() uint32 {
	return FILE_ATTR_OFFLINE | FILE_ATTR_RECALL_ON_OPEN
}

func fileFlags() uint32 {
	return FILE_ATTR_OFFLINE | FILE_ATTR_RECALL_ON_OPEN
}
