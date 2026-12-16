//go:build !mobile && !android && !ios

package async

// IsMainGoroutine returns true if it is called from the main goroutine, false otherwise.
func IsMainGoroutine() bool {
	if thread := lockedThreadID.Load(); thread != 0 {
		return currentThreadID() == thread
	}
	return goroutineID() == mainGoroutineID.Load()
}
