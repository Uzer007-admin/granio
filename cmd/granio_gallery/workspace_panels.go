package main

import (
	"fmt"
	"image/color"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/canvas"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/Uzer007-admin/granio/v3/dialog"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/widget"
)

const (
	brandSize            = 17
	minSidebarWidth      = 172
	maxSidebarWidth      = 370
	panelMinHeight       = 240
	brandLeft            = 17
	brandTop             = 13
	brandWidth           = 67
	brandHeight          = 27
	filterLeft           = 66
	filterWidth          = 31
	panelToolSide        = 28
	bellRight            = 74
	sidebarToolsTop      = 11
	panelToolWidth       = 29
	sidebarToolHeight    = 30
	settingsRight        = 42
	newDialogLeft        = 12
	newDialogTop         = 52
	panelActionSize      = 34
	sidebarRuleTop       = 90
	historyTop           = 93
	scrollInset          = 10
	feedSpacing          = 21
	compactFlowGap       = 10
	minChatWidth         = 320
	minChatHeight        = 365
	maxReadingWidth      = 770
	maxEditorShare       = 0.6
	editorMargin         = 17
	fileChipRadius       = 16
	previewMaxWidth      = 540
	previewMargin        = 48
	previewMaxHeight     = 575
	minDocumentWidth     = 210
	maxDocumentWidth     = 610
	documentInset        = 9
	documentToolsTop     = 10
	tabToolsSpace        = 83
	panelToolHeight      = 32
	addTabRight          = 70
	documentToggleRight  = 38
	documentDividerTop   = 51
	fileChipTop          = 60
	fileChipWidth        = 70
	fileTitleTop         = 66
	fileTitleHeight      = 23
	fullCaptionThreshold = 270
	openCaptionWidth     = 104
	fileToolTop          = 59
	fileToolPitch        = 39
	minFileToolX         = 84
	documentScrollLeft   = 7
	documentScrollTop    = 101
	documentScrollInset  = 103
	flowGap              = 12
	looseFlowGap         = 14
)

func (v *workspaceView) selectProject(index int) {
	if index < 0 || index >= len(v.threads) || index == v.project {
		return
	}
	if v.project >= 0 {
		v.threads[v.project].draft = v.entry.Text
	}
	v.stopMessageMotion()
	v.project = index
	v.title.SetText(workspaceThreadName(index))
	v.history.Select(index)
	v.feed.replace(v.conversationItems())
	v.composerGlass.InvalidateBackdrop()
	draft := v.threads[index].draft
	if draft != v.entry.Text {
		v.entry.SetText(draft)
	} else {
		v.draftChanged(draft)
	}
	v.relayoutConversation()
	v.feedScroll.RefreshContentSize()
	if len(v.threads[index].messages) > 0 {
		v.feedScroll.ScrollToBottom()
	} else {
		v.feedScroll.ScrollToTop()
	}
}

func workspaceThreadName(index int) string { return fmt.Sprintf("Диалог %d", index+1) }

func (v *workspaceView) newConversation() {
	if v.preview {
		return
	}
	v.threads = append(v.threads, workspaceThread{})
	v.history.Refresh()
	v.selectProject(len(v.threads) - 1)
	v.history.ScrollTo(len(v.threads) - 1)
	v.focusComposer()
}

func (v *workspaceView) sidebar() granio.CanvasObject {
	title := workspaceCanvasText("Granio", workspaceText, brandSize, true)
	var filter *widget.Button
	filter = workspaceButton("", "Навигация по панелям", "chevron", workspaceMuted, func() {
		v.menu(filter, granio.NewMenuItem("Скрыть навигацию", func() { v.setSidebar(false) }),
			granio.NewMenuItem("Открыть материалы", func() { v.setDocuments(true) }))
	})
	bell := workspaceButton("", "Журнал", "bell", workspaceSubtle, func() { v.selectDocument(0); v.setDocuments(true) })
	settings := workspaceButton("", "Оформление", "settings", workspaceSubtle, v.showAppearance)
	v.newDialog = workspaceButton("Новый диалог", "", "edit", workspaceText, v.newConversation)
	v.newDialog.Alignment = widget.ButtonAlignLeading
	v.history = widget.NewList(func() int { return len(v.threads) }, func() granio.CanvasObject {
		label := widget.NewLabel("")
		label.Truncation = granio.TextTruncateEllipsis
		return label
	}, func(id widget.ListItemID, object granio.CanvasObject) {
		object.(*widget.Label).SetText(workspaceThreadName(id))
	})
	v.history.HideSeparators = true
	v.history.OnSelected = v.selectProject
	bg := v.newMaterial(workspacePanels, workspaceSidebar, nil, false)
	divider, rule := canvas.NewRectangle(workspaceBorder), canvas.NewRectangle(workspaceBorder)
	grip := newWorkspaceGrip(func(delta float32) {
		v.sidebarPane.SetPanelWidth(max(minSidebarWidth, min(maxSidebarWidth, v.sidebarPane.PanelWidth()+delta)))
	})
	return workspaceArrange(granio.NewSize(0, panelMinHeight), func(s granio.Size) {
		workspacePlace(bg, 0, 0, s.Width, s.Height)
		workspacePlace(title, brandLeft, brandTop, brandWidth, brandHeight)
		workspacePlace(filter, filterLeft, brandTop, filterWidth, panelToolSide)
		workspacePlace(bell, s.Width-bellRight, sidebarToolsTop, panelToolWidth, sidebarToolHeight)
		workspacePlace(settings, s.Width-settingsRight, sidebarToolsTop, panelToolWidth, sidebarToolHeight)
		workspacePlace(v.newDialog, newDialogLeft, newDialogTop, s.Width-(newDialogLeft*2), panelActionSize)
		workspacePlace(rule, 0, sidebarRuleTop, s.Width, 1)
		workspacePlace(v.history, 5, historyTop, s.Width-scrollInset, s.Height-100)
		workspacePlace(divider, s.Width-1, 0, 1, s.Height)
		workspacePlace(grip, s.Width-5, workspaceHeaderHeight, 5, s.Height-workspaceHeaderHeight)
	}, bg, title, filter, bell, settings, v.newDialog, rule, v.history, divider, grip)
}

func (v *workspaceView) conversation() granio.CanvasObject {
	header := v.centerHeader()
	editor := v.composer()
	v.feed = newWorkspaceFlow(feedSpacing, compactFlowGap)
	v.feedScroll = container.NewVScroll(v.feed)
	v.feedScroll.OnScrolled = func(granio.Position) { v.composerGlass.InvalidateBackdrop() }
	v.conversationView = workspaceArrange(granio.NewSize(minChatWidth, minChatHeight), func(s granio.Size) {
		readingWidth := min(maxReadingWidth, s.Width)
		readingLeft := (s.Width - readingWidth) / 2
		editorWidth := readingWidth - (editorMargin * 2)
		limit := min(workspaceComposeMax, max(workspaceComposeMin, (s.Height-workspaceHeaderHeight-100)*maxEditorShare))
		if width := editorWidth - (2 * contentInset); v.entry.Size().Width != width || v.composeMaxHeight != limit {
			v.entry.Resize(granio.NewSize(width, v.entry.Size().Height))
			v.composeMaxHeight = limit
			v.setComposerHeight(v.desiredComposerHeight(), false)
		}
		editorBottom := s.Height - workspaceComposeBottom
		editorY := editorBottom - v.composeHeight
		usageY := editorY - workspaceUsageGap - workspaceUsageSize
		workspacePlace(header, 0, 0, s.Width, workspaceHeaderHeight)
		oldViewport := v.feedScroll.Size()
		follow := v.feedScroll.Offset.Y > 0 && v.feedScroll.Offset.Y+oldViewport.Height >= v.feed.Size().Height-1
		// Let content scroll under the glass and leave enough room to read the
		// last message above both controls when the scroll reaches the end.
		inset := editorBottom - usageY + 4
		insetChanged := v.feed.bottomInset != inset
		v.feed.bottomInset = inset
		workspacePlace(v.feedScroll, readingLeft, workspaceHeaderHeight, readingWidth, editorBottom-workspaceHeaderHeight)
		sizeChanged := oldViewport != v.feedScroll.Size()
		if insetChanged && !sizeChanged {
			v.feedScroll.RefreshContentSize()
		}
		if follow && (insetChanged || sizeChanged) {
			v.feedScroll.ScrollToBottom()
		}
		workspacePlace(v.usage.control, (s.Width-workspaceUsageSize)/2, usageY, workspaceUsageSize, workspaceUsageSize)
		workspacePlace(editor, readingLeft+editorMargin, editorY, editorWidth, v.composeHeight)
	}, header, v.feedScroll, v.usage.control, editor)
	return v.conversationView
}

func (v *workspaceView) conversationItems() []granio.CanvasObject {
	messages := v.threads[v.project].messages
	items := make([]granio.CanvasObject, 0, len(messages))
	clear(v.messageSurfaces)
	v.messageSurfaces = v.messageSurfaces[:0]
	for _, text := range messages {
		message, _ := v.workspaceMessage(text)
		items = append(items, message)
	}
	return items
}

func (v *workspaceView) documents() granio.CanvasObject {
	bg := v.newMaterial(workspacePanels, workspaceBase, nil, false)
	tabs := v.documentTabs()
	add := workspaceButton("", "Открыть README", "plus", workspaceMuted, func() { v.selectDocument(2) })
	toggle := workspaceButton("", "Свернуть документы", "right", workspaceText, func() { v.setDocuments(false) })
	v.docName = workspaceCanvasText("", workspaceText, workspaceTextSize, true)
	v.docName.Alignment = granio.TextAlignCenter
	fileChip := workspaceSurface(workspaceBorder, fileChipRadius)
	copyIcon := workspaceButton("", "Показать отчёт", "copy", workspaceText, func() { v.selectDocument(1) })
	open := workspaceButton("Открыть", "", "open", workspaceText, func() {
		preview := dialog.NewCustom(workspaceDocNames[v.doc], "Закрыть", container.NewVScroll(workspaceDocument(v.doc)), v.w)
		preview.Resize(granio.NewSize(min(previewMaxWidth, v.w.Canvas().Size().Width-previewMargin), min(previewMaxHeight, v.w.Canvas().Size().Height-previewMargin)))
		preview.Show()
	})
	var more *widget.Button
	more = workspaceButton("", "Действия с документом", "overflow", workspaceText, func() {
		v.menu(more, granio.NewMenuItem("К началу", v.docScroll.ScrollToTop),
			granio.NewMenuItem("Перенести панель на другую сторону", v.moveDocuments),
			granio.NewMenuItem("Свернуть документы", func() { v.setDocuments(false) }))
	})
	round := v.theme
	round.round = true
	copyIcon.Selected, more.Selected, open.Selected = true, true, true
	copyControl := container.NewThemeOverride(copyIcon, round)
	moreControl := container.NewThemeOverride(more, round)
	openControl := container.NewThemeOverride(open, round)
	v.docScroll = container.NewVScroll(workspaceDocument(0))
	firstRule, secondRule, divider := canvas.NewRectangle(workspaceBorder), canvas.NewRectangle(workspaceBorder), canvas.NewRectangle(workspaceBorder)
	grip := newWorkspaceGrip(func(delta float32) {
		if v.documentPane.Side() == container.PanelLeading {
			delta = -delta
		}
		v.documentPane.SetPanelWidth(max(minDocumentWidth, min(maxDocumentWidth, v.documentPane.PanelWidth()-delta)))
	})
	v.documentContent = workspaceArrange(granio.NewSize(0, panelMinHeight), func(s granio.Size) {
		workspacePlace(bg, 0, 0, s.Width, s.Height)
		workspacePlace(tabs, documentInset, documentToolsTop, max(0, s.Width-tabToolsSpace), panelToolHeight)
		workspacePlace(add, s.Width-addTabRight, documentToolsTop, panelToolSide, panelToolHeight)
		workspacePlace(toggle, s.Width-documentToggleRight, documentToolsTop, panelToolWidth, panelToolHeight)
		workspacePlace(firstRule, 0, documentDividerTop, s.Width, 1)
		workspacePlace(fileChip, documentInset, fileChipTop, fileChipWidth, panelActionSize)
		workspacePlace(v.docName, documentInset, fileTitleTop, fileChipWidth, fileTitleHeight)
		openWidth := float32(panelActionSize)
		caption := ""
		if s.Width >= fullCaptionThreshold {
			openWidth, caption = openCaptionWidth, "Открыть"
		}
		if open.Text != caption {
			open.SetText(caption)
		}
		openX := s.Width - documentInset - openWidth
		workspacePlace(openControl, openX, fileToolTop, openWidth, panelActionSize)
		workspacePlace(moreControl, openX-fileToolPitch, fileToolTop, panelActionSize, panelActionSize)
		workspacePlace(copyControl, openX-(2*fileToolPitch), fileToolTop, panelActionSize, panelActionSize)
		workspaceShow(moreControl, openX-fileToolPitch >= minFileToolX)
		workspaceShow(copyControl, openX-(2*fileToolPitch) >= minFileToolX)
		workspacePlace(secondRule, 0, 100, s.Width, 1)
		workspacePlace(v.docScroll, documentScrollLeft, documentScrollTop, s.Width-scrollInset, s.Height-documentScrollInset)
		edge, handle := float32(0), float32(0)
		if v.documentPane != nil && v.documentPane.Side() == container.PanelLeading {
			edge, handle = s.Width-1, s.Width-5
		}
		workspacePlace(divider, edge, 0, 1, s.Height)
		workspacePlace(grip, handle, workspaceHeaderHeight, 5, s.Height-workspaceHeaderHeight)
	}, bg, tabs, add, toggle, fileChip, v.docName, copyControl, moreControl, openControl, v.docScroll, firstRule, secondRule, divider, grip)
	return v.documentContent
}

func (v *workspaceView) moveDocuments() {
	side := container.PanelLeading
	if v.documentPane.Side() == container.PanelLeading {
		side = container.PanelTrailing
	}
	v.documentPane.SetSide(side)
	v.documentContent.Layout.Layout(v.documentContent.Objects, v.documentContent.Size())
}

func (v *workspaceView) selectDocument(index int) {
	if index < 0 || index >= len(workspaceDocNames) {
		return
	}
	if v.doc != index {
		v.doc = index
		v.docScroll.Content = workspaceDocument(index)
		v.docScroll.Refresh()
		v.docScroll.ScrollToTop()
		v.moveTabHighlight(index)
	}
	v.docName.Text = workspaceDocNames[index]
	v.docName.Refresh()
	for i, b := range v.docTabs {
		b.SetSelected(i == index)
	}
}

func workspaceDocument(index int) *workspaceFlow {
	switch index {
	case 1:
		return newWorkspaceFlow(flowGap, flowGap,
			workspaceParagraph("Отчёт о компонентах"),
			workspaceDocumentRow("Навигация", "Панель с историей можно свернуть и снова открыть. Текущая заметка сохраняет выделение."),
			workspaceDocumentRow("Документы", "Перетащите вкладку, чтобы изменить порядок. Ширина панели задаётся разделителем."),
			workspaceDocumentRow("Клавиатура", "Enter отправляет сообщение. Shift+Enter добавляет новую строку."))
	case 2:
		return newWorkspaceFlow(looseFlowGap, flowGap,
			workspaceParagraph("Рабочая область Granio"),
			workspaceParagraph("В панели навигации можно открыть отдельную переписку. При переключении сохраняются сообщения и черновики."),
			workspaceParagraph("Потяните разделители, чтобы изменить ширину панелей. Поле ввода растёт до предельной высоты, затем прокручивается внутри."))
	default:
		return newWorkspaceFlow(compactFlowGap, compactFlowGap,
			workspaceDocumentRow("Сборка", "Первый кадр отображает панели, шрифты и контурные иконки в тёмной теме."),
			workspaceDocumentRow("Масштабирование", "При изменении размеров окна заголовок и поле ввода остаются на месте. Боковые панели сдвигаются, а внутри сохраняются отступы и высота строк. Вкладки остаются доступны после восстановления размера."),
			workspaceParagraph("Обновления размера применяются по кадрам. Контрольный снимок включает полную рабочую область, навигацию и открытые вкладки. Для повторной проверки доступны журнал и короткий отчёт."),
			workspaceParagraph("Проверки ввода\nФокус возвращается в черновик. Кнопки окна поддерживают сворачивание, разворачивание и восстановление."),
			workspaceParagraph("Система учитывает настройку сокращённого движения. Прокрутка доступна для журнала и списка заметок."))
	}
}

type workspaceGrip struct {
	widget.BaseWidget
	line   *canvas.Rectangle
	resize func(float32)
}

func newWorkspaceGrip(resize func(float32)) *workspaceGrip {
	g := &workspaceGrip{line: canvas.NewRectangle(color.Transparent), resize: resize}
	g.ExtendBaseWidget(g)
	return g
}

func (g *workspaceGrip) CreateRenderer() granio.WidgetRenderer {
	return widget.NewSimpleRenderer(g.line)
}
func (*workspaceGrip) Cursor() desktop.Cursor         { return desktop.HResizeCursor }
func (g *workspaceGrip) Dragged(e *granio.DragEvent)  { g.resize(e.Dragged.DX) }
func (*workspaceGrip) DragEnd()                       {}
func (*workspaceGrip) MouseMoved(*desktop.MouseEvent) {}
func (g *workspaceGrip) MouseIn(*desktop.MouseEvent) {
	g.line.FillColor = activeGripColor
	g.line.Refresh()
}

func (g *workspaceGrip) MouseOut() {
	g.line.FillColor = color.Transparent
	g.line.Refresh()
}
