//go:build (android || ios || mobile || ((gles || arm || arm64) && !darwin) || (darwin && granio_angle)) && !wasm && !test_web_driver

package gl

func allocateAlphaAtlas(c context, size int) uint32 {
	const alpha = 0x1906 // GL_ALPHA is a filterable coverage texture in GLES 2.
	c.TexImage2D(texture2D, 0, size, size, alpha, unsignedByte, make([]byte, size*size))
	if c.GetError() != 0 {
		return 0
	}
	return alpha
}
