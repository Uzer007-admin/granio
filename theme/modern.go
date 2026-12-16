package theme

import (
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/Uzer007-admin/granio/v3"
)

const (
	bodyTextSize         = 14
	captionTextSize      = 12
	headingTextSize      = 28
	subheadingTextSize   = 20
	compactPadding       = 6
	comfortablePadding   = 10
	modernSpacing        = 8
	sRGBThreshold        = 0.04045
	sRGBLinearSlope      = 12.92
	sRGBOffset           = 0.055
	sRGBScale            = 1.055
	sRGBExponent         = 2.4
	redLuminance         = 0.2126
	greenLuminance       = 0.7152
	blueLuminance        = 0.0722
	sRGBChannelShift     = 8
	contrastOffset       = 0.05
	whiteLuminanceOffset = 1.05
)

// Density describes spacing rather than a platform-specific set of controls.
type Density uint8

// Варианты плотности элементов.
const (
	DensityComfortable Density = iota
	DensityCompact
)

// ModernOptions configures a portable, opaque visual profile. TextScale changes
// typography independently of icon size and window/framebuffer scaling.
type ModernOptions struct {
	// TokenVersion zero selects the current token specification.
	TokenVersion uint16
	Density      Density
	TextScale    float32
	Accent       color.Color
	HighContrast bool
	// FollowSystem opts into OS accent and text scale.
	// A nil Accent and zero TextScale follow available OS values; explicit values
	// stay fixed. OS high contrast takes priority even when FollowSystem is false.
	FollowSystem bool
	// FollowSystemPalette включает полную доступную палитру рабочего стола.
	FollowSystemPalette bool
	DisableMotion       bool
	FontPolicy          FontPolicy
}
type modernTheme struct {
	base                 granio.Theme
	options              ModernOptions
	accent, onAccent     color.Color
	textScale            float32
	highContrast         bool
	colors               granio.SystemPreference[granio.SystemColors]
	fonts                [4]granio.Resource
	transparencyDisabled bool
}

// NewModern creates an opt-in theme for all Fyne renderers. It preserves the
// existing Theme contract and uses Fyne's font fallback and vector icon resources.
func NewModern(options ModernOptions) (granio.Theme, error) {
	if options.TokenVersion != 0 && options.TokenVersion != ModernTokenVersion {
		return nil, fmt.Errorf("unsupported modern token version %d", options.TokenVersion)
	}
	if options.FontPolicy > FontSystem {
		return nil, fmt.Errorf("invalid font policy %d", options.FontPolicy)
	}
	if options.Density > DensityCompact {
		return nil, fmt.Errorf("invalid density %d", options.Density)
	}
	if options.TextScale < 0 || options.TextScale > 4 || math.IsNaN(float64(options.TextScale)) || math.IsInf(float64(options.TextScale), 0) {
		return nil, errors.New("text scale must be finite and between 0 and 4")
	}
	t := &modernTheme{base: DefaultTheme(), options: options}
	if options.FontPolicy == FontSystem {
		t.fonts = loadSystemFonts()
	}
	return t.WithSystemAppearance(granio.SystemAppearance{}), nil
}

// WithSystemAppearance returns a theme value without mutating the original.
// Losing a provider or leaving high contrast restores the application's options.
func (t *modernTheme) WithSystemAppearance(snapshot granio.SystemAppearance) granio.Theme {
	next := *t
	next.textScale = t.options.TextScale
	if next.textScale == 0 {
		next.textScale = 1
		if t.options.FollowSystem && snapshot.Available && snapshot.TextScale.Available {
			v := snapshot.TextScale.Value
			if v > 0 && v <= 4 && !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
				next.textScale = v
			}
		}
	}
	accent := t.options.Accent
	if accent == nil {
		accent = modernDefaultAccent
		if t.options.FollowSystem && snapshot.Available && snapshot.Accent.Available {
			accent = snapshot.Accent.Value
		}
	}
	next.accent, next.onAccent = modernAccent(accent)
	next.highContrast = t.options.HighContrast
	next.transparencyDisabled = snapshot.Available && snapshot.Transparency.Available && !snapshot.Transparency.Value
	next.colors = granio.SystemPreference[granio.SystemColors]{}
	if snapshot.Available {
		next.highContrast = next.highContrast || snapshot.HighContrast.Available && snapshot.HighContrast.Value
		if t.options.FollowSystemPalette || snapshot.HighContrast.Available && snapshot.HighContrast.Value {
			next.colors = snapshot.Colors
			if next.colors.Available && !next.highContrast && t.options.Accent != nil {
				// Явный акцент приложения применяется также к выделению и фокусу.
				next.colors.Value.Highlight, _ = color.NRGBAModel.Convert(next.accent).(color.NRGBA)
				next.colors.Value.HighlightText, _ = color.NRGBAModel.Convert(next.onAccent).(color.NRGBA)
			}
		}
	}
	return &next
}

func (t *modernTheme) Font(style granio.TextStyle) granio.Resource {
	if !style.Monospace && !style.Symbol {
		i := 0
		if style.Bold {
			i++
		}
		if style.Italic {
			i += 2
		}
		if font := t.fonts[i]; font != nil {
			return font
		}
	}
	return t.base.Font(style)
}

// HighContrast allows optional effects to follow an explicit application theme.
func (t *modernTheme) HighContrast() bool { return t.highContrast }

func (t *modernTheme) SystemColors() (granio.SystemColors, bool) {
	return t.colors.Value, (t.highContrast || t.options.FollowSystemPalette) && t.colors.Available
}
func (t *modernTheme) Icon(name granio.ThemeIconName) granio.Resource { return t.base.Icon(name) }
func (t *modernTheme) Size(name granio.ThemeSizeName) float32 {
	var size float32
	switch name {
	case SizeNameText:
		size = bodyTextSize
	case SizeNameCaptionText:
		size = captionTextSize
	case SizeNameHeadingText:
		size = headingTextSize
	case SizeNameSubHeadingText:
		size = subheadingTextSize
	case SizeNameLineSpacing:
		size = 4
	}
	if size > 0 {
		return size * t.textScale
	}
	switch name {
	case SizeNameInnerPadding:
		if t.options.Density == DensityCompact {
			return compactPadding
		}
		return comfortablePadding
	case SizeNameInputRadius, SizeNameButtonRadius:
		return 4
	case SizeNamePadding, SizeNameInnerWindowRadius, SizeNameMenuRadius, SizeNamePopupRadius, SizeNameCardRadius:
		return modernSpacing
	case SizeNameInputBorder:
		if t.highContrast {
			return 2
		}
		return 1
	case SizeNameModalBlurRadius:
		if t.highContrast || t.transparencyDisabled {
			return 0
		}
		return t.base.Size(name)
	}
	if size := t.base.Size(name); size > 0 {
		return size
	}
	return bodyTextSize * t.textScale
}

func luminance(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	linear := func(v uint32) float64 {
		x := float64(v) / 0xffff
		if x <= sRGBThreshold {
			return x / sRGBLinearSlope
		}
		return math.Pow((x+sRGBOffset)/sRGBScale, sRGBExponent)
	}
	return redLuminance*linear(r) + greenLuminance*linear(g) + blueLuminance*linear(b)
}

func modernAccent(c color.Color) (background, foreground color.Color) {
	r, g, b, _ := c.RGBA()
	opaque := color.NRGBA{R: uint8((r >> sRGBChannelShift) & 0xff), G: uint8((g >> sRGBChannelShift) & 0xff), B: uint8((b >> sRGBChannelShift) & 0xff), A: 0xff}
	light := (luminance(opaque) + contrastOffset) / contrastOffset
	dark := whiteLuminanceOffset / (luminance(opaque) + contrastOffset)
	if light >= dark {
		return opaque, color.Black
	}
	return opaque, color.White
}

var (
	modernDefaultAccent    = color.NRGBA{R: 0x14, G: 0x57, B: 0xb7, A: 0xff}
	lightWindow            = color.NRGBA{R: 245, G: 246, B: 249, A: 0xff}
	lightSurface           = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	lightInk               = color.NRGBA{R: 28, G: 31, B: 38, A: 0xff}
	lightSecondary         = color.NRGBA{R: 86, G: 91, B: 102, A: 0xff}
	lightBorder            = color.NRGBA{R: 121, G: 127, B: 140, A: 0xff}
	darkWindow             = color.NRGBA{R: 26, G: 29, B: 36, A: 0xff}
	darkSurface            = color.NRGBA{R: 37, G: 41, B: 50, A: 0xff}
	darkInk                = color.NRGBA{R: 243, G: 245, B: 249, A: 0xff}
	darkSecondary          = color.NRGBA{R: 183, G: 189, B: 201, A: 0xff}
	darkBorder             = color.NRGBA{R: 132, G: 142, B: 160, A: 0xff}
	contrastBlack          = color.NRGBA{A: 0xff}
	contrastYellow         = color.NRGBA{R: 0xff, G: 230, B: 0, A: 0xff}
	contrastBlue           = color.NRGBA{R: 0, G: 45, B: 130, A: 0xff}
	darkError              = color.NRGBA{R: 0xff, G: 180, B: 171, A: 0xff}
	darkSuccess            = color.NRGBA{R: 126, G: 224, B: 166, A: 0xff}
	darkWarning            = color.NRGBA{R: 247, G: 213, B: 106, A: 0xff}
	lightError             = color.NRGBA{R: 176, G: 29, B: 35, A: 0xff}
	lightSuccess           = color.NRGBA{R: 19, G: 106, B: 50, A: 0xff}
	lightWarning           = color.NRGBA{R: 133, G: 83, A: 0xff}
	darkLink               = color.NRGBA{R: 125, G: 184, B: 0xff, A: 0xff}
	contrastDarkSelection  = color.NRGBA{R: 100, G: 100, B: 100, A: 0xff}
	contrastLightSelection = color.NRGBA{R: 128, G: 128, B: 128, A: 0xff}
	darkSelection          = color.NRGBA{R: 54, G: 70, B: 95, A: 0xff}
	lightSelection         = color.NRGBA{R: 213, G: 229, B: 252, A: 0xff}
	darkHover              = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 20}
	lightHover             = color.NRGBA{A: 16}
	darkPressed            = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 32}
	lightPressed           = color.NRGBA{A: 25}
)

func (t *modernTheme) statusColor(name granio.ThemeColorName, dark bool, accent, onAccent color.Color) color.Color {
	switch name {
	case ColorNameError, ColorNameSuccess, ColorNameWarning:
		if t.highContrast {
			return accent
		}
		if dark {
			switch name {
			case ColorNameError:
				return darkError
			case ColorNameSuccess:
				return darkSuccess
			default:
				return darkWarning
			}
		}
		switch name {
		case ColorNameError:
			return lightError
		case ColorNameSuccess:
			return lightSuccess
		default:
			return lightWarning
		}
	case ColorNameForegroundOnError, ColorNameForegroundOnSuccess, ColorNameForegroundOnWarning:
		if t.highContrast {
			return onAccent
		}
		if dark {
			return color.Black
		}
		return color.White
	}
	return nil
}

func (t *modernTheme) Color(name granio.ThemeColorName, variant granio.ThemeVariant) color.Color {
	dark := variant == VariantDark
	background, surface, foreground, secondary, border := lightWindow, lightSurface, lightInk, lightSecondary, lightBorder
	if dark {
		background = darkWindow
		surface = darkSurface
		foreground = darkInk
		secondary = darkSecondary
		border = darkBorder
	}
	accent, onAccent := t.accent, t.onAccent
	if t.options.FollowSystemPalette && t.colors.Available {
		c := t.colors.Value
		background, surface, foreground = c.Window, c.ButtonFace, c.WindowText
		secondary = c.GrayText
		if t.options.Accent == nil {
			accent, onAccent = c.Highlight, c.HighlightText
		}
	}
	if t.highContrast {
		if dark {
			background = contrastBlack
			surface = background
			foreground = lightSurface
			accent = contrastYellow
			onAccent = color.Black
		} else {
			background = lightSurface
			surface = background
			foreground = contrastBlack
			accent = contrastBlue
			onAccent = color.White
		}
		secondary, border = foreground, foreground
		if t.colors.Available {
			c := t.colors.Value
			background, surface, foreground = c.Window, c.ButtonFace, c.WindowText
			secondary, border = c.GrayText, c.WindowText
			accent, onAccent = c.Highlight, c.HighlightText
		}
	}
	if status := t.statusColor(name, dark, accent, onAccent); status != nil {
		return status
	}
	switch name {
	case ColorNameBackground:
		return background
	case ColorNameButton, ColorNameHeaderBackground, ColorNameDisabledButton:
		return surface
	case ColorNameInputBackground, ColorNameMenuBackground:
		if t.highContrast && t.colors.Available {
			return background
		}
		return surface
	case ColorNameForeground:
		return foreground
	case ColorNameForegroundOnButton:
		if (t.highContrast || t.options.FollowSystemPalette) && t.colors.Available {
			return t.colors.Value.ButtonText
		}
		return foreground
	case ColorNamePlaceHolder, ColorNameDisabled:
		return secondary
	case ColorNameInputBorder, ColorNameSeparator, ColorNameInnerWindowBorder:
		return border
	case ColorNamePrimary:
		return accent
	case ColorNameForegroundOnPrimary:
		return onAccent
	}
	if interaction := t.interactionColor(name, dark, accent); interaction != nil {
		return interaction
	}
	if c := t.base.Color(name, variant); c != nil {
		return c
	}
	return foreground
}

func (t *modernTheme) interactionColor(name granio.ThemeColorName, dark bool, accent color.Color) color.Color {
	switch name {
	case ColorNameFocus, ColorNameHyperlink:
		if t.highContrast {
			if t.colors.Available && name == ColorNameHyperlink {
				return t.colors.Value.Hotlight
			}
			return accent
		}
		if dark {
			return darkLink
		}
		return modernDefaultAccent
	case ColorNameSelection:
		if t.highContrast {
			if t.colors.Available {
				return t.colors.Value.Highlight
			}
			if dark {
				return contrastDarkSelection
			}
			return contrastLightSelection
		}
		if dark {
			return darkSelection
		}
		return lightSelection
	case ColorNameHover:
		if t.highContrast {
			return color.Transparent
		}
		if dark {
			return darkHover
		}
		return lightHover
	case ColorNamePressed:
		if t.highContrast {
			return color.Transparent
		}
		if dark {
			return darkPressed
		}
		return lightPressed
	case ColorNameShadow, ColorNameOverlayBackground:
		if t.highContrast {
			return color.Transparent
		}
	}
	return nil
}
