//go:build !windows && !linux

package async

func currentThreadID() uint32 { return 0 }
