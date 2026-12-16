//go:build !linux && !wasm && !test_web_driver

package glfw

import "errors"

var errClipboardFormat = errors.New("clipboard representation is unavailable")
