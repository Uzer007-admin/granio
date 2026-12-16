package glfw

import (
	"context"
	"fmt"
	_ "image/png" // for the icon
	"math"
	"reflect"
	"runtime"
	"slices"
	"time"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/internal"
	"github.com/Uzer007-admin/granio/v3/internal/app"
	"github.com/Uzer007-admin/granio/v3/internal/async"
	"github.com/Uzer007-admin/granio/v3/internal/build"
	"github.com/Uzer007-admin/granio/v3/internal/cache"
	"github.com/Uzer007-admin/granio/v3/internal/driver"
	"github.com/Uzer007-admin/granio/v3/internal/driver/common"
	"github.com/Uzer007-admin/granio/v3/internal/goos"
	"github.com/Uzer007-admin/granio/v3/internal/scale"
)

const (
	dragMoveThreshold = 2 // how far can we move before it is a drag
	windowIconSize    = 256
)

func (w *window) Title() string {
	return w.title
}

func (w *window) SetTitle(title string) {
	w.title = title

	w.runOnMainWhenCreated(func() {
		w.view().SetTitle(title)
	})
}

func (w *window) FullScreen() bool {
	return w.fullScreen || w.fullScreenSecondary
}

// minSizeOnScreen gets the padded minimum size of a window content in screen pixels
func (w *window) minSizeOnScreen() (width, height int) {
	// get minimum size of content inside the window
	return w.screenSize(w.canvas.MinSize())
}

// screenSize computes the actual output size of the given content size in screen pixels.
// The result is limited to a size that the graphics driver can allocate a framebuffer for.
func (w *window) screenSize(canvasSize granio.Size) (width, height int) {
	maxTexture := 0
	if p := w.canvas.Painter(); p != nil {
		maxTexture = p.MaxTextureSize()
	}
	if limit := w.presentationMaxTextureSize(); limit > 0 && (maxTexture == 0 || limit < maxTexture) {
		maxTexture = limit
	}
	limit := maxWindowSize(maxTexture, w.canvas.texScale)
	width, height = scale.ToScreenCoordinate(w.canvas, canvasSize.Width), scale.ToScreenCoordinate(w.canvas, canvasSize.Height)
	if width > limit || height > limit {
		w.warnSizeLimit()
	}
	return min(width, limit), min(height, limit)
}

func (w *window) warnSizeLimit() {
	w.sizeLimitWarning.Do(func() {
		granio.LogError("Window content is wider or taller than the maximum supported size and has been clamped; consider wrapping, truncation, or scrolling", nil)
	})
}

// maxWindowSize returns the largest window dimension, in screen pixels, that can be drawn.
// Until the GL driver reports its maximum texture size we assume a size that desktop GPUs support,
// and X11 cannot address drawables larger than 32767 pixels.
func maxWindowSize(maxTextureSize int, texScale float32) int {
	const defaultMaxTextureSize, maxDrawableSize = 16384, 32767

	limit := defaultMaxTextureSize
	if maxTextureSize > 0 {
		limit = min(maxTextureSize, maxDrawableSize)
	}
	if texScale > 0 {
		return int(float32(limit) / texScale)
	}
	return limit
}

func (w *window) Resize(size granio.Size) {
	w.canvas.Resize(size)
	// we cannot perform this until window is prepared as we don't know its scale!
	bigEnough := internal.MaxSizes(size, w.canvas.canvasSize(w.canvas.Content().MinSize()))
	w.runOnMainWhenCreated(func() {
		width, height := w.screenSize(bigEnough)
		if w.fixedSize || !w.visible { // fixed size ignores future `resized` and if not visible we may not get the event
			w.shouldWidth, w.shouldHeight = width, height
			w.width, w.height = width, height
		}

		w.requestedWidth, w.requestedHeight = width, height
		if runtime.GOOS != goos.JavaScript {
			w.setViewportSize(width, height)
			w.processResized(width, height)
		}
	})
}

func (w *window) setViewportSize(width, height int) {
	if !w.changeTitleBarBounds(width, height, false) {
		w.viewport.SetSize(width, height)
	}
}

func (w *window) setViewportPosition(x, y int) {
	if !w.changeTitleBarBounds(x, y, true) {
		w.viewport.SetPos(x, y)
	}
}

func (w *window) FixedSize() bool {
	return w.fixedSize
}

func (w *window) SetFixedSize(fixed bool) {
	w.fixedSize = fixed
	w.runOnMainWhenCreated(func() {
		w.fitContent()
		if !w.centered {
			w.processResized(w.width, w.height)
		}
	})
}

func (w *window) Padded() bool {
	return w.canvas.padded
}

func (w *window) SetPadded(padded bool) {
	w.canvas.SetPadded(padded)

	w.runOnMainWhenCreated(w.fitContent)
}

func (w *window) Icon() granio.Resource {
	if w.icon == nil {
		return granio.CurrentApp().Icon()
	}

	return w.icon
}

func (w *window) MainMenu() *granio.MainMenu {
	return w.mainmenu
}

func (w *window) SetMainMenu(menu *granio.MainMenu) {
	w.mainmenu = menu
	w.runOnMainWhenCreated(func() {
		w.canvas.buildMenu(w, menu)
	})
}

func (w *window) SetOnClosed(closed func()) {
	w.onClosed = closed
}

func (w *window) SetCloseIntercept(callback func()) {
	w.onCloseIntercepted = callback
}

func (w *window) calculatedScale() float32 {
	return calculateScaleWithPolicy(w.scalePolicy, userScale(), granio.CurrentDevice().SystemScaleForWindow(w), w.detectScale())
}

func (w *window) SetScalePolicy(policy desktop.ScalePolicy) error {
	if policy > desktop.ScaleExact {
		return fmt.Errorf("unknown scale policy %d", policy)
	}
	if w.closing {
		return fmt.Errorf("window is closed")
	}
	if w.scalePolicy == policy {
		return nil
	}
	w.scalePolicy = policy
	if w.viewport != nil {
		w.canvas.scale = w.calculatedScale()
		w.canvas.SetDirty()
		w.RescaleContext()
	}
	return nil
}

func (w *window) ScaleInfo() desktop.WindowScaleInfo {
	system := float32(1)
	if w.viewport != nil {
		system = granio.CurrentDevice().SystemScaleForWindow(w)
		if system == scaleAuto {
			system = w.detectScale()
		}
	}
	if !validScale(system) {
		system = 1
	}
	user := userScale()
	if !validScale(user) {
		user = 1
	}
	framebuffer := w.canvas.texScale
	if !validScale(framebuffer) {
		framebuffer = 1
	}
	return desktop.WindowScaleInfo{Policy: w.scalePolicy, SystemScale: system, UserScale: user,
		EffectiveScale: calculateScaleWithPolicy(w.scalePolicy, user, system, system), FramebufferScale: framebuffer}
}

func (w *window) detectTextureScale() float32 {
	view := w.view()
	winWidth, _ := view.GetSize()
	texWidth, _ := view.GetFramebufferSize()
	if winWidth <= 0 || texWidth <= 0 {
		return 1
	}
	return float32(texWidth) / float32(winWidth)
}

func (w *window) Show() {
	async.EnsureMain(func() {
		if w.windowClosed() {
			return
		}
		if w.view() != nil {
			w.doShowAgain()
			return
		}

		if !w.created {
			w.created = true
			w.create()
		}

		if w.view() == nil {
			return
		}

		view := w.view()
		view.SetTitle(w.title)

		if !build.IsWayland && w.centered {
			w.doCenterOnScreen() // lastly center if that was requested
		}
		if !w.prepareVisualFirstFrame() || w.closing {
			return
		}
		w.preparePresentationFirstFrame()
		view.Show()
		w.visible = true

		// save coordinates
		if !build.IsWayland {
			w.xpos, w.ypos = view.GetPos()
		}

		if w.fullScreenSecondary {
			w.doSetFullScreen2(true)
		} else {
			if w.fullScreen { // this does not work if called before viewport.Show()
				w.doSetFullScreen(true)
			}
		}

		// show top canvas element
		if content := w.canvas.Content(); content != nil || w.visuals.active.Load() {
			w.RunWithContext(func() {
				// This paint already includes changes made while creating and
				// showing the window. Preserve any refresh made during Paint.
				if w.softwareRendering() && !w.visuals.active.Load() {
					w.canvas.CheckDirtyAndClear()
				}
				w.driver.repaintWindow(w)
			})
			// Update accessibility tree
			w.updateAccessibility()
		}
	})
}

func (w *window) Hide() {
	async.EnsureMain(func() {
		if w.closing || w.viewport == nil {
			return
		}

		w.visible = false
		w.viewport.Hide()
	})
}

func (w *window) Close() {
	async.EnsureMain(func() {
		if !w.closeWindowVisuals() {
			return
		}

		// trigger callbacks - early so window still exists
		if fn := w.onClosed; fn != nil {
			w.onClosed = nil // avoid possibility of calling twice
			fn()
		}
		if w.viewport == nil {
			w.pending = nil
			w.closing = true
			return
		}

		// Clean up accessibility resources
		w.cleanupAccessibilityForWindow()
		w.cleanupDataDrop()

		w.closing = true
		w.cleanupIBus()
		w.viewport.SetShouldClose(true)

		// Texture deletion requires this window's GL/WebGL context, including
		// after Capture has restored or detached the caller's previous context.
		func() {
			// Public RunWithContext rejects a closing window; cleanup still owns
			// the live native viewport until processWindowEvents destroys it.
			restore := w.activateContext()
			defer restore()
			cache.RangeTexturesFor(w.canvas, w.canvas.Painter().Free)
			if painter, ok := w.canvas.Painter().(interface{ ReleaseMaterials() }); ok {
				painter.ReleaseMaterials()
			}
		}()
		w.canvas.WalkTrees(nil, func(node *common.RenderCacheNode, _ granio.Position) {
			if wid, ok := node.Obj().(granio.Widget); ok {
				cache.DestroyRenderer(wid)
			}
		})
	})
}

func (w *window) ShowAndRun() {
	w.Show()
	granio.CurrentApp().Run()
}

// Clipboard returns the system clipboard
func (*window) Clipboard() granio.Clipboard {
	return NewClipboard()
}

func (w *window) Content() granio.CanvasObject {
	return w.canvas.Content()
}

func (w *window) SetContent(content granio.CanvasObject) {
	w.canvas.SetContent(content)

	async.EnsureMain(func() {
		w.RunWithContext(w.RescaleContext)
		// Update accessibility tree when content changes
		w.updateAccessibility()
	})
}

func (w *window) Canvas() granio.Canvas {
	return w.canvas
}

func (w *window) processClosed() {
	if w.onCloseIntercepted != nil {
		w.onCloseIntercepted()
		return
	}

	w.Close()
}

// destroy this window and, if it's the last window quit the app
func (w *window) destroy(d *gLDriver) {
	cache.CleanCanvas(w.canvas)
	// Applications may keep a closed Window. Its CPU framebuffer, glyph
	// runs and GL scratch slices no longer have a drawable to belong to.
	w.canvas.SetPainter(nil)
	w.frame.free()

	if w.master {
		d.Quit()
	} else if runtime.GOOS == goos.Darwin {
		d.focusPreviousWindow()
	}
}

func (w *window) drainPendingEvents() {
	for _, fn := range w.pending {
		fn()
	}
	w.pending = nil
}

func (w *window) processMoved(x, y int) {
	if !w.fullScreen { // don't save the move to top left when changing to fullscreen
		// save coordinates
		w.xpos, w.ypos = x, y
	}

	if w.canvas.detectedScale == w.detectScale() {
		return
	}

	w.canvas.detectedScale = w.detectScale()
	w.canvas.reloadScale()
}

func (w *window) processResized(width, height int) {
	// A zero native size suspends the drawable (for example WM_SIZE when
	// minimized). It is not a new layout size: keep the last usable geometry
	// for capture, DPI changes and restoring the window.
	if width <= 0 || height <= 0 {
		return
	}
	canvasSize := w.computeCanvasSize(width, height)
	if !w.fullScreen {
		w.width = scale.ToScreenCoordinate(w.canvas, canvasSize.Width)
		w.height = scale.ToScreenCoordinate(w.canvas, canvasSize.Height)
	}

	if !w.visible { // don't redraw if hidden
		w.canvas.Resize(canvasSize)
		return
	}

	if w.fixedSize {
		w.canvas.Resize(canvasSize)
		w.fitContent()
		return
	}

	w.RunWithContext(func() {
		w.platformResize(canvasSize)
	})
}

func (w *window) processFrameSized(width, height int) {
	if width == 0 || height == 0 || runtime.GOOS != goos.Darwin {
		return
	}

	winWidth, _ := w.view().GetSize()
	if winWidth <= 0 {
		return
	}
	newTexScale := float32(width) / float32(winWidth) // This will be > 1.0 on a HiDPI screen
	if !validScale(newTexScale) {
		return
	}
	if w.canvas.texScale != newTexScale {
		w.canvas.texScale = newTexScale
		w.canvas.Refresh(w.canvas.Content()) // reset graphics to apply texture scale
	}
}

func (w *window) processRefresh() {
	refreshWindow(w)
}

func (*window) findObjectAtPositionMatching(c *glCanvas, mouse granio.Position, matches func(object granio.CanvasObject) bool) (granio.CanvasObject, granio.Position, int) {
	return driver.FindObjectAtPositionMatching(mouse, matches, c.Overlays().Top(), c.menu, c.Content())
}

func (w *window) processMouseMoved(xpos float64, ypos float64) {
	previousPos := w.mousePos
	w.mousePos = granio.NewPos(scale.ToFyneCoordinate(w.canvas, int(xpos)), scale.ToFyneCoordinate(w.canvas, int(ypos)))
	mousePos := w.mousePos
	mouseButton := w.mouseButton
	mouseDragPos := w.mouseDragPos
	mouseOver := w.mouseOver

	cursor := desktop.Cursor(desktop.DefaultCursor)

	obj, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object granio.CanvasObject) bool {
		if cursorable, ok := object.(desktop.Cursorable); ok {
			cursor = cursorable.Cursor()
		}

		_, hover := object.(desktop.Hoverable)
		return hover
	})

	if cursor == nil {
		cursor = desktop.DefaultCursor
	}
	// Cursor implementations can contain slices or other non-comparable data.
	if !reflect.ValueOf(cursor).Comparable() || w.cursor != cursor {
		// cursor has changed, store new cursor and apply change via glfw
		rawCursor, isCustomCursor := fyneToNativeCursor(cursor)
		w.cursor = cursor

		if view := w.view(); view != nil { // not yet visible? linux weirdness
			if rawCursor == nil {
				view.SetInputMode(CursorMode, CursorHidden)
			} else {
				view.SetInputMode(CursorMode, CursorNormal)
				w.SetCursor(rawCursor)
			}
		}
		w.setCustomCursor(rawCursor, isCustomCursor)
	}

	if w.mouseButton != 0 && w.mouseButton != desktop.MouseButtonSecondary && !w.mouseDragStarted {
		obj, pos, _ := w.findObjectAtPositionMatching(w.canvas, previousPos, func(object granio.CanvasObject) bool {
			_, ok := object.(granio.Draggable)
			return ok
		})

		deltaX := mousePos.X - mouseDragPos.X
		deltaY := mousePos.Y - mouseDragPos.Y
		overThreshold := math.Abs(float64(deltaX)) >= dragMoveThreshold || math.Abs(float64(deltaY)) >= dragMoveThreshold

		if wid, ok := obj.(granio.Draggable); ok && overThreshold {
			w.mouseDragged = wid
			w.mouseDraggedOffset = previousPos.Subtract(pos)
			w.mouseDraggedObjStart = obj.Position()
			w.mouseDragStarted = true
		}
	}

	if obj != nil && !w.objIsDragged(obj) {
		ev := &desktop.MouseEvent{Button: mouseButton}
		ev.AbsolutePosition = mousePos
		ev.Position = pos

		if hovered, ok := obj.(desktop.Hoverable); ok {
			if hovered == mouseOver {
				hovered.MouseMoved(ev)
			} else {
				w.mouseOut()
				w.mouseIn(hovered, ev)
			}
		} else if mouseOver != nil {
			isChild := false
			driver.WalkCompleteObjectTree(mouseOver.(granio.CanvasObject),
				func(co granio.CanvasObject, _, _ granio.Position, _ granio.Size) bool {
					if co == obj {
						isChild = true
						return true
					}
					return false
				}, nil)
			if !isChild {
				w.mouseOut()
			}
		}
	} else if mouseOver != nil && !w.objIsDragged(mouseOver) {
		w.mouseOut()
	}

	mouseDragged := w.mouseDragged
	mouseDragPos = w.mouseDragPos
	if mouseDragged != nil && w.mouseButton != desktop.MouseButtonSecondary {
		if w.mouseButton > 0 {
			draggedObjDelta := w.mouseDraggedObjStart.Subtract(mouseDragged.(granio.CanvasObject).Position())
			ev := &granio.DragEvent{}
			ev.AbsolutePosition = mousePos
			ev.Position = mousePos.Subtract(w.mouseDraggedOffset).Add(draggedObjDelta)
			ev.Dragged = granio.NewDelta(mousePos.X-mouseDragPos.X, mousePos.Y-mouseDragPos.Y)
			wd := mouseDragged
			wd.Dragged(ev)
		}

		w.mouseDragStarted = true
		w.mouseDragPos = mousePos
	}
}

func (w *window) objIsDragged(obj any) bool {
	if w.mouseDragged != nil && obj != nil {
		draggedObj, _ := obj.(granio.Draggable)
		return draggedObj == w.mouseDragged
	}
	return false
}

func (w *window) mouseIn(obj desktop.Hoverable, ev *desktop.MouseEvent) {
	if obj != nil {
		obj.MouseIn(ev)
	}
	w.mouseOver = obj
}

func (w *window) mouseOut() {
	mouseOver := w.mouseOver
	if mouseOver != nil {
		mouseOver.MouseOut()
		w.mouseOver = nil
	}
}

func (w *window) processMouseClicked(button desktop.MouseButton, action action, modifiers granio.KeyModifier) {
	w.ensurePositionProcessed()

	w.mouseDragPos = w.mousePos
	mousePos := w.mousePos
	mouseDragStarted := w.mouseDragStarted
	if mousePos.IsZero() { // window may not be focused (darwin mostly) and so position callbacks not happening
		xpos, ypos := w.view().GetCursorPos()
		w.mousePos = granio.NewPos(scale.ToFyneCoordinate(w.canvas, int(xpos)), scale.ToFyneCoordinate(w.canvas, int(ypos)))
		mousePos = w.mousePos
	}

	co, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object granio.CanvasObject) bool {
		switch object.(type) {
		case granio.Tappable, granio.SecondaryTappable, granio.DoubleTappable, granio.Focusable, desktop.Mouseable:
			return true
		case granio.Draggable:
			if mouseDragStarted {
				return true
			}
		}

		return false
	})
	ev := &granio.PointEvent{
		Position:         pos,
		AbsolutePosition: mousePos,
	}

	coMouse := co
	if wid, ok := co.(desktop.Mouseable); ok {
		mev := &desktop.MouseEvent{
			Button:   button,
			Modifier: modifiers,
		}
		mev.Position = ev.Position
		mev.AbsolutePosition = mousePos
		w.mouseClickedHandleMouseable(mev, action, wid)
	}

	focused := w.canvas.Focused()
	if wid, ok := co.(granio.Focusable); !ok || wid != focused {
		ignore := false
		if focusedObj, ok := focused.(granio.CanvasObject); ok {
			found, _, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object granio.CanvasObject) bool {
				return object == focusedObj
			})
			ignore = found != nil
		}

		if !ignore { // if the currently focused widget is under the mouse then ignore this tap unfocus
			w.canvas.Unfocus()
		}
	}

	switch action {
	case press:
		w.mouseButton |= button
	case release:
		w.mouseButton &= ^button
	}

	mouseDragged := w.mouseDragged
	mouseDragStarted = w.mouseDragStarted
	mouseOver := w.mouseOver
	shouldMouseOut := w.objIsDragged(mouseOver) && !w.objIsDragged(coMouse)
	mousePressed := w.mousePressed

	if action == release && mouseDragged != nil {
		if mouseDragStarted {
			mouseDragged.DragEnd()
			w.mouseDragStarted = false
		}
		if shouldMouseOut {
			w.mouseOut()
		}
		w.mouseDragged = nil
	}

	_, tap := co.(granio.Tappable)
	secondary, altTap := co.(granio.SecondaryTappable)
	if tap || altTap {
		switch action {
		case press:
			w.mousePressed = co
		case release:
			if co == mousePressed && button == desktop.MouseButtonSecondary && altTap {
				prevOverlay := w.canvas.Overlays().Top()
				secondary.TappedSecondary(ev)

				// if the secondary tap dismissed an overlay (rather than opening a new
				// one on top), forward the event to the widget underneath
				if prevOverlay != nil && !slices.Contains(w.canvas.Overlays().List(), prevOverlay) {
					co2, pos2, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object granio.CanvasObject) bool {
						_, ok := object.(granio.SecondaryTappable)
						return ok
					})
					if sec2, ok := co2.(granio.SecondaryTappable); ok {
						ev2 := &granio.PointEvent{Position: pos2, AbsolutePosition: mousePos}
						sec2.TappedSecondary(ev2)
					}
				}
			}
		}
	}

	// Check for double click/tap on left mouse button
	if action == release && button == desktop.MouseButtonPrimary && !mouseDragStarted {
		w.mouseClickedHandleTapDoubleTap(co, ev)
	}
}

func (w *window) ensurePositionProcessed() {
	if !w.mousePosUpdateProcessed {
		w.processMouseMoved(w.newMousePosX, w.newMousePosY)
		w.mousePosUpdateProcessed = true
	}
}

func (w *window) mouseClickedHandleMouseable(mev *desktop.MouseEvent, action action, wid desktop.Mouseable) {
	switch action {
	case press:
		wid.MouseDown(mev)
	case release:
		mouseDragged := w.mouseDragged
		mouseDraggedOffset := w.mouseDraggedOffset
		if mouseDragged == nil {
			wid.MouseUp(mev)
		} else {
			if dragged, ok := mouseDragged.(desktop.Mouseable); ok {
				mev.Position = mev.AbsolutePosition.Subtract(mouseDraggedOffset)
				dragged.MouseUp(mev)
			} else {
				wid.MouseUp(mev)
			}
		}
	}
}

func (w *window) mouseClickedHandleTapDoubleTap(co granio.CanvasObject, ev *granio.PointEvent) {
	_, doubleTap := co.(granio.DoubleTappable)
	if doubleTap {
		w.mouseClickCount++
		w.mouseLastClick = co

		mouseCancelFunc := w.mouseCancelFunc
		if mouseCancelFunc != nil {
			mouseCancelFunc()
			return
		}

		go w.waitForDoubleTap(co, ev)
	} else {
		if wid, ok := co.(granio.Tappable); ok && co == w.mousePressed {
			wid.Tapped(ev)
		}
		w.mousePressed = nil
	}
}

func (w *window) waitForDoubleTap(co granio.CanvasObject, ev *granio.PointEvent) {
	ctx, mouseCancelFunc := context.WithDeadline(context.TODO(), time.Now().Add(w.driver.DoubleTapDelay()))
	defer runOnMain(mouseCancelFunc)
	runOnMain(func() {
		w.mouseCancelFunc = mouseCancelFunc
	})

	<-ctx.Done()

	runOnMain(func() {
		w.waitForDoubleTapEnded(co, ev)
	})
}

func (w *window) waitForDoubleTapEnded(co granio.CanvasObject, ev *granio.PointEvent) {
	if w.mouseClickCount == 2 && w.mouseLastClick == co {
		if wid, ok := co.(granio.DoubleTappable); ok {
			wid.DoubleTapped(ev)
		}
	} else if co == w.mousePressed {
		if wid, ok := co.(granio.Tappable); ok {
			wid.Tapped(ev)
		}
	}

	w.mouseClickCount = 0
	w.mousePressed = nil
	w.mouseCancelFunc = nil
	w.mouseLastClick = nil
}

func (w *window) processMouseScrolled(xoff float64, yoff float64) {
	mousePos := w.mousePos
	co, pos, _ := w.findObjectAtPositionMatching(w.canvas, mousePos, func(object granio.CanvasObject) bool {
		_, ok := object.(granio.Scrollable)
		return ok
	})
	if wid, ok := co.(granio.Scrollable); ok {
		if math.Abs(xoff) >= common.ScrollAccelerateCutoff {
			xoff *= common.ScrollAccelerateRate
		}
		if math.Abs(yoff) >= common.ScrollAccelerateCutoff {
			yoff *= common.ScrollAccelerateRate
		}

		ev := &granio.ScrollEvent{}
		ev.Scrolled = granio.NewDelta(float32(xoff)*common.ScrollSpeed, float32(yoff)*common.ScrollSpeed)
		ev.Position = pos
		ev.AbsolutePosition = mousePos
		wid.Scrolled(ev)
	}
}

func (w *window) capturesTab(modifier granio.KeyModifier) bool {
	if ent, ok := w.canvas.Focused().(granio.Tabbable); ok && ent.AcceptsTab() {
		return true
	}

	switch modifier {
	case 0:
		w.canvas.FocusNext()
	case granio.KeyModifierShift:
		w.canvas.FocusPrevious()
	}

	return false
}

func (w *window) processKeyPressed(keyName granio.KeyName, keyASCII granio.KeyName, scancode int, action action, keyDesktopModifier granio.KeyModifier) {
	if input, ok := w.canvas.Focused().(desktop.TextInput); ok && input.CompositionActive() && action != release {
		// The native input method owns candidate navigation and confirmation.
		// Its commit/cancel callback decides when ordinary key handling resumes.
		return
	}
	keyEvent := &granio.KeyEvent{Name: keyName, Physical: granio.HardwareKey{ScanCode: scancode}, Repeat: action == repeat}

	pendingMenuToggle := w.menuTogglePending
	w.menuTogglePending = desktop.KeyNone
	pendingMenuDeactivation := w.menuDeactivationPending
	w.menuDeactivationPending = desktop.KeyNone
	switch action {
	case release:
		if action == release && keyName != "" {
			switch keyName {
			case pendingMenuToggle:
				w.canvas.ToggleMenu()
			case pendingMenuDeactivation:
				if w.canvas.DismissMenu() {
					return
				}
			}
		}

		if focused := w.canvas.Focused(); focused != nil {
			if keyable, ok := focused.(desktop.Keyable); ok {
				keyable.KeyUp(keyEvent)
			}
		} else if w.canvas.onKeyUp != nil {
			w.canvas.onKeyUp(keyEvent)
		}
		return // ignore key up in other core events
	case press:
		switch keyName {
		case desktop.KeyAltLeft, desktop.KeyAltRight:
			// compensate for GLFW modifiers bug https://github.com/glfw/glfw/issues/1630
			if (runtime.GOOS == goos.Linux && keyDesktopModifier == 0) || (runtime.GOOS != goos.Linux && keyDesktopModifier == granio.KeyModifierAlt) {
				w.menuTogglePending = keyName
			}
		case granio.KeyEscape:
			w.menuDeactivationPending = keyName
		}
		if focused := w.canvas.Focused(); focused != nil {
			if keyable, ok := focused.(desktop.Keyable); ok {
				keyable.KeyDown(keyEvent)
			}
		} else if w.canvas.onKeyDown != nil {
			w.canvas.onKeyDown(keyEvent)
		}
	default:
		// key repeat triggers KeyDown and falls through to TypedKey and TypedShortcut
		if focused := w.canvas.Focused(); focused != nil {
			if keyable, ok := focused.(desktop.Keyable); ok {
				keyable.KeyDown(keyEvent)
			}
		} else if w.canvas.onKeyDown != nil {
			w.canvas.onKeyDown(keyEvent)
		}
	}

	modifierOtherThanShift := (keyDesktopModifier & granio.KeyModifierControl) |
		(keyDesktopModifier & granio.KeyModifierAlt) |
		(keyDesktopModifier & granio.KeyModifierSuper)
	if (keyName == granio.KeyTab && modifierOtherThanShift == 0 && !w.capturesTab(keyDesktopModifier)) ||
		w.triggersShortcut(keyName, keyASCII, keyDesktopModifier) {
		return
	}

	// No shortcut detected, pass down to TypedKey
	if keyName == granio.KeyEscape && keyDesktopModifier == 0 {
		if composing, ok := w.canvas.Focused().(interface {
			CompositionActive() bool
			CancelComposition()
		}); ok && composing.CompositionActive() {
			composing.CancelComposition()
			return
		}
		if overlay, ok := w.canvas.Overlays().Top().(interface{ HandleEscape() bool }); ok && overlay.HandleEscape() {
			w.menuDeactivationPending = desktop.KeyNone
			return
		}
	}
	if focused := w.canvas.Focused(); focused != nil {
		focused.TypedKey(keyEvent)
	} else if w.canvas.onTypedKey != nil {
		w.canvas.onTypedKey(keyEvent)
	}
}

// charInput defines the character with modifiers callback which is called when a
// Unicode character is input.
//
// Characters do not map 1:1 to physical keys, as a key may produce zero, one or more characters.
func (w *window) processCharInput(char rune) {
	if focused := w.canvas.Focused(); focused != nil {
		focused.TypedRune(char)
	} else if w.canvas.onTypedRune != nil {
		w.canvas.onTypedRune(char)
	}
}

func (w *window) processFocused(focus bool) {
	defer w.updateInputMethod()
	defer w.updateAccessibility()
	if focus {
		if curWindow == nil {
			if f := granio.CurrentApp().Lifecycle().(*app.Lifecycle).OnEnteredForeground(); f != nil {
				f()
			}
		}
		curWindow = w
		w.canvas.FocusGained()

		if build.HasNativeMenu {
			setupNativeMenu(w, w.mainmenu)
		}

		if build.IsWayland {
			w.frame.markReady()
			w.canvas.SetDirty()
		}
	} else {
		w.canvas.FocusLost()
		w.mousePos = granio.Position{}
		// Avoid triggering menu on Alt+Tab: glfw sends a fake "alt key released" event immediately after
		// unfocusing the window, and it should be ignored.
		w.menuTogglePending = desktop.KeyNone
		w.menuDeactivationPending = desktop.KeyNone

		// check whether another window was focused or not
		if curWindow != w {
			return
		}

		curWindow = nil
		if f := granio.CurrentApp().Lifecycle().(*app.Lifecycle).OnExitedForeground(); f != nil {
			f()
		}
	}
}

func (w *window) triggersShortcut(localizedKeyName granio.KeyName, key granio.KeyName, modifier granio.KeyModifier) bool {
	ctrlMod := granio.KeyModifierControl
	if isMacOSRuntime() {
		ctrlMod = granio.KeyModifierSuper
	}
	// User pressing physical keys Ctrl+V while using a Russian (or any non-ASCII) keyboard layout
	// is reported as a granio.KeyUnknown key with Control modifier. We should still consider this
	// as a "Paste" shortcut.
	// See https://github.com/fyne-io/fyne/pull/2587 for discussion.
	keyName := localizedKeyName
	resemblesShortcut := (modifier&(granio.KeyModifierControl|granio.KeyModifierSuper) != 0)
	if (localizedKeyName == granio.KeyUnknown) && resemblesShortcut && key != granio.KeyUnknown {
		keyName = key
	}

	var shortcut granio.Shortcut
	if modifier == ctrlMod {
		switch keyName {
		case granio.KeyZ: // detect undo shortcut
			shortcut = &granio.ShortcutUndo{}
		case granio.KeyY: // detect redo shortcut
			shortcut = &granio.ShortcutRedo{}
		case granio.KeyV: // detect paste shortcut
			shortcut = &granio.ShortcutPaste{
				Clipboard: NewClipboard(),
			}
		case granio.KeyC: // detect copy shortcut
			shortcut = &granio.ShortcutCopy{
				Clipboard: NewClipboard(),
			}
		case granio.KeyInsert: // detect copy shortcut (alternative
			shortcut = &granio.ShortcutCopy{
				Clipboard: NewClipboard(),
				Secondary: true,
			}
		case granio.KeyX: // detect cut shortcut
			shortcut = &granio.ShortcutCut{
				Clipboard: NewClipboard(),
			}
		case granio.KeyA: // detect selectAll shortcut
			shortcut = &granio.ShortcutSelectAll{}
		}
	}

	if modifier == granio.KeyModifierShift {
		switch keyName {
		case granio.KeyInsert: // detect paste shortcut (alternative)
			shortcut = &granio.ShortcutPaste{
				Clipboard: NewClipboard(),
				Secondary: true,
			}
		case granio.KeyDelete: // detect cut shortcut (alternative)
			shortcut = &granio.ShortcutCut{
				Clipboard: NewClipboard(),
				Secondary: true,
			}
		}
	}

	if shortcut == nil && modifier != 0 && !isKeyModifier(keyName) && modifier != granio.KeyModifierShift {
		shortcut = &desktop.CustomShortcut{
			KeyName:  keyName,
			Modifier: modifier,
		}
	}

	if shortcut != nil {
		if w.triggerMainMenuShortcut(shortcut) {
			return true
		}
		if focused, ok := w.canvas.Focused().(granio.Shortcutable); ok {
			shouldRunShortcut := true
			type selectableText interface {
				granio.Disableable
				SelectedText() string
			}
			if selectableTextWid, ok := focused.(selectableText); ok && selectableTextWid.Disabled() {
				shouldRunShortcut = shortcut.ShortcutName() == "Copy"
			}
			if shouldRunShortcut {
				focused.TypedShortcut(shortcut)
			}
			return shouldRunShortcut
		}
		w.canvas.TypedShortcut(shortcut)
		return true
	}

	return false
}

func (w *window) triggerMenuShortcut(sh granio.Shortcut, m *granio.Menu) bool {
	for _, i := range m.Items {
		if i.Shortcut != nil && i.Shortcut.ShortcutName() == sh.ShortcutName() {
			if f := i.Action; f != nil {
				f()
				return true
			}
		}

		if i.ChildMenu != nil && w.triggerMenuShortcut(sh, i.ChildMenu) {
			return true
		}
	}

	return false
}

func (w *window) triggerMainMenuShortcut(sh granio.Shortcut) bool {
	if w.mainmenu == nil {
		return false
	}

	for _, m := range w.mainmenu.Items {
		if w.triggerMenuShortcut(sh, m) {
			return true
		}
	}

	return false
}

func (w *window) RunWithContext(f func()) {
	if w.isClosing() {
		return
	}
	// A nested native callback must not detach the surrounding deferred frame.
	w.bindFrameContext()
	restore := w.activateContext()
	defer restore()
	f()
}

func (*window) Context() any {
	return nil
}

func (w *window) runOnMainWhenCreated(fn func()) {
	if w.view() != nil {
		async.EnsureMain(fn)
		return
	}

	w.pending = append(w.pending, fn)
}

func (w *window) doShowAgain() {
	if w.isClosing() {
		return
	}

	view := w.view()
	if !build.IsWayland {
		w.setViewportPosition(w.xpos, w.ypos)
	}
	if !w.prepareVisualFirstFrame() || w.closing {
		return
	}
	w.preparePresentationFirstFrame()
	view.Show()
	w.visible = true

	if w.fullScreenSecondary {
		w.doSetFullScreen2(true)
	} else {
		if w.fullScreen {
			w.doSetFullScreen(true)
		}
	}

	w.RunWithContext(func() {
		w.driver.repaintWindow(w)
	})
}

func (w *window) isClosing() bool {
	return w.closing || w.viewport == nil
}

func (w *window) toggleVisible() {
	if w.visible {
		w.Hide()
	} else {
		w.Show()
	}
}

func isKeyModifier(keyName granio.KeyName) bool {
	return keyName == desktop.KeyShiftLeft || keyName == desktop.KeyShiftRight ||
		keyName == desktop.KeyControlLeft || keyName == desktop.KeyControlRight ||
		keyName == desktop.KeyAltLeft || keyName == desktop.KeyAltRight ||
		keyName == desktop.KeySuperLeft || keyName == desktop.KeySuperRight
}
