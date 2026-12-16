//go:build !ci && !wasm && !test_web_driver && !android && !ios && !mobile && (linux || openbsd || freebsd || netbsd || (windows && cgo)) && !tinygo && !noos && !tamago

package app

import (
	"context"

	"github.com/Uzer007-admin/granio/v3"
)

func (s *settings) queueSystemAppearance(ctx context.Context, snapshot granio.SystemAppearance) {
	// Native callbacks publish values only. The UI reads the newest value once,
	// even if hundreds of OS events arrive while a layout is being performed.
	if previous := s.appearance.Load(); previous != nil && snapshot.Generation <= previous.Generation {
		snapshot.Generation = previous.Generation + 1
	}
	s.appearance.Store(&snapshot)
	app := granio.CurrentApp()
	if app == nil || app.Settings() != s {
		return
	}
	s.dispatchLatestAppearance(ctx, func(apply func()) {
		granio.Do(func() {
			app := granio.CurrentApp()
			if app == nil || app.Settings() != s {
				s.appearanceQueued.Store(false)
				return
			}
			apply()
		})
	})
}
