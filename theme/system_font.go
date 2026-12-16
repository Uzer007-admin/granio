package theme

// FontPolicy задаёт источник шрифтов темы.
type FontPolicy uint8

// Источники шрифтов темы.
const (
	FontBundled FontPolicy = iota
	// FontSystem loads installed Windows UI faces in memory, without distributing
	// their files. Other platforms and missing styles keep the bundled fallback.
	FontSystem
)
