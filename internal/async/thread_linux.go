package async

import (
	"math"

	"golang.org/x/sys/unix"
)

func currentThreadID() uint32 {
	id := unix.Gettid()
	if id < 0 || uint64(id) > math.MaxUint32 {
		return 0
	}
	return uint32(id)
}
