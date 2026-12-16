package canvas

import (
	"image/color"

	"github.com/Uzer007-admin/granio/v3"
)

// Declare conformity with CanvasObject interface
var _ granio.CanvasObject = (*Rectangle)(nil)

// Rectangle describes a colored rectangle primitive in a Fyne canvas
type Rectangle struct {
	baseObject

	FillColor   color.Color // The rectangle fill color
	StrokeColor color.Color // The rectangle stroke color
	StrokeWidth float32     // The stroke width of the rectangle
	// The radius of the rectangle corners
	//
	// Since: 2.4
	CornerRadius float32

	// Enforce an aspect ratio for the rectangle, the content will be made shorter or narrower
	// to meet the requested aspect, if set.
	//
	// Since: 2.7
	Aspect float32

	// The radius of the rectangle top-right corner only.
	// Note: Falls back to [Rectangle.CornerRadius] if 0.
	//
	// Since: 2.7
	TopRightCornerRadius float32

	// The radius of the rectangle top-left corner only.
	// Note: Falls back to [Rectangle.CornerRadius] if 0.
	//
	// Since: 2.7
	TopLeftCornerRadius float32

	// The radius of the rectangle bottom-right corner only.
	// Note: Falls back to [Rectangle.CornerRadius] if 0.
	//
	// Since: 2.7
	BottomRightCornerRadius float32

	// The radius of the rectangle bottom-left corner only.
	// Note: Falls back to [Rectangle.CornerRadius] if 0.
	//
	// Since: 2.7
	BottomLeftCornerRadius float32

	// Support shadow configuration
	//
	// Since: 2.8
	Shadow Shadow

	corners    granio.CornerRadii
	hasCorners bool
}

// SetCornerRadii overrides all four corner radii. A nil value restores the
// legacy CornerRadius and per-corner fields. The input is copied.
func (r *Rectangle) SetCornerRadii(corners *granio.CornerRadii) {
	if r.applyCornerRadii(corners) {
		repaint(r)
	}
}

func (r *Rectangle) applyCornerRadii(corners *granio.CornerRadii) bool {
	if corners == nil {
		changed := r.hasCorners
		r.hasCorners, r.corners = false, granio.CornerRadii{}
		return changed
	}
	if r.hasCorners && r.corners == *corners {
		return false
	}
	r.corners, r.hasCorners = *corners, true
	return true
}

// EffectiveCornerRadii resolves the new and legacy corner settings.
func (r *Rectangle) EffectiveCornerRadii(size granio.Size) granio.CornerRadii {
	if r.hasCorners {
		return r.corners.Normalized(size)
	}
	radius := func(value float32) float32 {
		if value == 0 {
			return r.CornerRadius
		}
		return value
	}
	return granio.CornerRadii{
		TopLeft: radius(r.TopLeftCornerRadius), TopRight: radius(r.TopRightCornerRadius),
		BottomRight: radius(r.BottomRightCornerRadius), BottomLeft: radius(r.BottomLeftCornerRadius),
	}
}

// Hide will set this rectangle to not be visible
func (r *Rectangle) Hide() {
	r.baseObject.Hide()

	repaint(r)
}

// Move the rectangle to a new position, relative to its parent / canvas
func (r *Rectangle) Move(pos granio.Position) {
	if r.Position() == pos {
		return
	}

	r.baseObject.Move(pos)

	repaint(r)
}

// Refresh causes this rectangle to be redrawn with its configured state.
func (r *Rectangle) Refresh() {
	Refresh(r)
}

// Resize on a rectangle updates the new size of this object.
// If it has a stroke width this will cause it to Refresh.
// If Aspect is non-zero it may cause the rectangle to be smaller than the requested size.
func (r *Rectangle) Resize(s granio.Size) {
	if s == r.Size() {
		return
	}

	r.baseObject.Resize(s)

	Refresh(r)
}

// NewRectangle returns a new Rectangle instance
func NewRectangle(c color.Color) *Rectangle {
	return &Rectangle{
		FillColor: c,
	}
}
