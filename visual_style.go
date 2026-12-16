package granio

import (
	"image/color"
	"math"
	"time"
)

// TextRole is a semantic size/style. Default preserves explicit SizeName and
// TextStyle; it does not reinterpret a low-level canvas.Text's explicit size.
type TextRole uint8

// Роли типографики.
const (
	TextRoleDefault TextRole = iota
	TextRoleBody
	TextRoleCaption
	TextRoleEmphasis
	TextRoleSubtitle
	TextRoleTitle
	TextRoleCode
)

// TypographyStyle задаёт размер и начертание текста.
type TypographyStyle struct {
	Size, LineSpacing float32
	Style             TextStyle
	Font              Resource
}

// TypographyTheme предоставляет параметры текста для каждой роли.
type TypographyTheme interface {
	Theme
	Typography(TextRole) TypographyStyle
}

// MotionRole определяет назначение анимации.
type MotionRole uint8

// Виды анимированных переходов.
const (
	MotionHover MotionRole = iota
	MotionPressed
	MotionSurface
	MotionNavigation
)

// MotionSpec описывает параметры одного перехода.
type MotionSpec struct {
	Duration time.Duration
	Curve    AnimationCurve
	Disabled bool
}

// MotionTheme задаёт переходы для разных действий пользователя.
type MotionTheme interface {
	Theme
	Motion(MotionRole) MotionSpec
}

// VisualState is composable: readonly, error and focus may coexist. Disabled
// suppresses hover/pressed; error and keyboard focus retain separate outlines.
type VisualState uint16

// Независимые признаки состояния элемента.
const (
	VisualHovered VisualState = 1 << iota
	VisualPressed
	VisualFocused
	VisualDisabled
	VisualReadOnly
	VisualSelected
	VisualError
	VisualInactive
)

// ComponentKind определяет тип оформляемого элемента.
type ComponentKind uint8

// Типы оформляемых элементов.
const (
	ComponentButton ComponentKind = iota
	ComponentInput
	ComponentChoice
	ComponentContent
	ComponentCard
	ComponentPopup
	ComponentSelection
)

// ComponentStyle задаёт оформление элемента с учётом его состояния.
type ComponentStyle struct {
	Background, Foreground, Border, Focus          color.Color
	Radius, BorderWidth, FocusWidth, MinimumHeight float32
}

// ComponentTheme предоставляет оформление элементов по типу и состоянию.
type ComponentTheme interface {
	Theme
	ComponentStyle(ComponentKind, VisualState, ThemeVariant) ComponentStyle
}

// CornerRadii specifies four independent radii in logical units.
// Zero makes that corner square.
type CornerRadii struct {
	TopLeft, TopRight, BottomRight, BottomLeft float32
}

// Normalized fits the radii to the drawable rectangle.
func (r CornerRadii) Normalized(size Size) CornerRadii {
	limit := max(0, min(size.Width, size.Height)*0.5)
	clamp := func(radius float32) float32 {
		if radius < 0 || math.IsNaN(float64(radius)) || math.IsInf(float64(radius), 0) {
			return 0
		}
		return min(radius, limit)
	}
	return CornerRadii{clamp(r.TopLeft), clamp(r.TopRight), clamp(r.BottomRight), clamp(r.BottomLeft)}
}

// CornerTheme optionally overrides the shape of individual widget groups.
type CornerTheme interface {
	Theme
	CornerRadii(ComponentKind, ThemeVariant) (CornerRadii, bool)
}

// ControlOpticsTheme can supply independent tint transparency [0,1] and blur
// radius [0,50] for the backgrounds of buttons and entries.
type ControlOpticsTheme interface {
	Theme
	ControlOptics(ComponentKind, ThemeVariant) (transparency, blurRadius float32, explicit bool)
}

// SurfaceRole определяет назначение поверхности.
type SurfaceRole uint8

// Назначение поверхностей.
const (
	SurfaceWindow SurfaceRole = iota
	SurfaceContent
	SurfaceCard
	SurfacePopup
)

// MaterialStyle describes in-canvas materials only. A native window backdrop
// continues to use desktop.WindowVisuals, independently of these tokens.
type MaterialStyle struct {
	BlurRadius, Noise, TintOpacity, CornerRadius float32
	Tint, Fallback                               color.Color
	Opaque                                       bool
}

// MaterialTheme задаёт свойства материалов для разных поверхностей.
type MaterialTheme interface {
	Theme
	MaterialStyle(SurfaceRole, ThemeVariant) MaterialStyle
}

// ThemeChangeAware is optional for widgets that preserve transient state while
// Fyne reflows their owned renderer objects. The returned completion runs after
// the child traversal, layout and Refresh, on the same UI goroutine.
type ThemeChangeAware interface {
	BeginThemeChange() func()
}
