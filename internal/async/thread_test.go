//go:build !mobile && !android && !ios

package async

import (
	"runtime"
	"testing"
)

func TestLockedMainThread(t *testing.T) {
	oldID, thread := mainGoroutineID.Load(), lockedThreadID.Load()
	LockMainThread()
	defer func() {
		mainGoroutineID.Store(oldID)
		lockedThreadID.Store(thread)
		runtime.UnlockOSThread()
	}()
	if !IsMainGoroutine() {
		t.Fatal("locked caller not recognised")
	}
	result := make(chan bool)
	go func() { result <- IsMainGoroutine() }()
	if <-result {
		t.Fatal("worker mistaken for the event loop")
	}
	SetMainGoroutine()
	if lockedThreadID.Load() != 0 || !IsMainGoroutine() {
		t.Fatal("manual registration must restore goroutine check")
	}
}
