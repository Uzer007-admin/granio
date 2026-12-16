//go:build (windows || linux) && !wasm && !test_web_driver

package glfw

import (
	"slices"

	"github.com/Uzer007-admin/granio/v3"
)

func (w *window) deliverDataDrop(position granio.Position, format string, data []byte) {
	if w.onDataDropped != nil && !w.closing && slices.Contains(w.dropFormats, format) {
		w.onDataDropped(position, map[string][]byte{format: data})
	}
}
