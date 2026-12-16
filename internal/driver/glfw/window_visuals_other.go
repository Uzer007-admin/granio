//go:build !windows && !linux && !wasm && !test_web_driver

package glfw

import (
	"time"

	"github.com/Uzer007-admin/granio/v3/driver/desktop"
)

func windowVisualAlphaFormat() bool { return false }
func (*window) applyNativeWindowBackdrop(o desktop.VisualOptions, _ uint64, caps *desktop.VisualCapabilities) (desktop.VisualFallbackReason, bool, uint32) {
	caps.OSKnown = true
	caps.OSBackdrops = 1 << desktop.BackdropOpaque
	if o.Backdrop == desktop.BackdropOpaque {
		return desktop.VisualReasonNone, false, 0
	}
	return desktop.VisualUnsupportedOS, false, 0
}
func (*window) clearNativeWindowBackdrop() (uint32, error) { return 0, nil }
func (w *window) refreshVisualPolicy() time.Time           { return w.visuals.policyNext }
