package widget

import (
	"strconv"
	"unicode/utf8"

	"github.com/Uzer007-admin/granio/v3"
)

const (
	actionFocus           = "focus"
	actionToggle          = "toggle"
	actionSelect          = "select"
	actionAddSelection    = "add-selection"
	actionRemoveSelection = "remove-selection"
)

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (e *Entry) AccessibilityLabel() string { return e.PlaceHolder }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*Entry) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleInput }

// AccessibilityValue возвращает доступное для чтения текстовое значение.
func (e *Entry) AccessibilityValue() string {
	if e.Password {
		return ""
	}
	return e.Text
}

// AccessibilityState сообщает текущее состояние элемента.
func (e *Entry) AccessibilityState() granio.AccessibleState {
	return granio.AccessibleState{Disabled: e.Disabled(), Focused: e.focused, Sensitive: e.Password, ReadOnly: e.Disabled() || e.ReadOnly}
}

// AccessibilityTextSelection возвращает смещение курсора и границы выделения.
func (e *Entry) AccessibilityTextSelection() (cursor, start, end int) {
	state := e.TextInputState()
	return state.Cursor, state.SelectionStart, state.SelectionEnd
}

// AccessibilitySetText заменяет текст по запросу службы специальных возможностей.
func (e *Entry) AccessibilitySetText(value string) bool {
	if e.Disabled() || e.ReadOnly {
		return false
	}
	e.CancelComposition()
	e.AccessibilitySetSelection(0, utf8.RuneCountInString(e.Text))
	if value == "" {
		e.TypedKey(&granio.KeyEvent{Name: granio.KeyBackspace})
	} else {
		e.TypedText(value)
	}
	return true
}

// AccessibilitySetSelection применяет выделение по запросу службы специальных возможностей.
func (e *Entry) AccessibilitySetSelection(start, end int) bool {
	if e.Disabled() || start < 0 || end < start || end > utf8.RuneCountInString(e.Text) {
		return false
	}
	e.CancelComposition()
	e.syncSelectable()
	e.sel.selectRow, e.sel.selectColumn = e.rowColFromTextPos(start)
	e.CursorRow, e.CursorColumn = e.rowColFromTextPos(end)
	e.sel.selecting = start != end
	e.syncSelectable()
	e.Refresh()
	return true
}

// AccessibilityActions перечисляет действия, доступные через системный интерфейс.
func (*Entry) AccessibilityActions() []string { return []string{actionFocus} }

// AccessibilityPerformAction выполняет именованное действие и сообщает об успехе.
func (e *Entry) AccessibilityPerformAction(action string) bool {
	if action != actionFocus || e.Disabled() {
		return false
	}
	e.requestFocus()
	return true
}

// AccessibilityActions перечисляет действия, доступные через системный интерфейс.
func (*Button) AccessibilityActions() []string { return []string{"click", actionFocus} }

// AccessibilityPerformAction выполняет именованное действие и сообщает об успехе.
func (b *Button) AccessibilityPerformAction(action string) bool {
	if b.Disabled() {
		return false
	}
	if action == "click" {
		b.Tapped(&granio.PointEvent{})
		return true
	}
	if action == actionFocus {
		if canvas := granio.CurrentApp().Driver().CanvasForObject(b); canvas != nil {
			canvas.Focus(b)
			return true
		}
	}
	return false
}

// AccessibilityState сообщает текущее состояние элемента.
func (b *Button) AccessibilityState() granio.AccessibleState {
	return granio.AccessibleState{Disabled: b.Disabled(), Focused: b.focused}
}

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (c *Check) AccessibilityLabel() string { return c.Text }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*Check) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleCheck }

// AccessibilityState сообщает текущее состояние элемента.
func (c *Check) AccessibilityState() granio.AccessibleState {
	return granio.AccessibleState{Disabled: c.Disabled(), Checked: c.Checked}
}

// AccessibilityActions перечисляет действия, доступные через системный интерфейс.
func (*Check) AccessibilityActions() []string { return []string{actionToggle, actionFocus} }

// AccessibilityPerformAction выполняет именованное действие и сообщает об успехе.
func (c *Check) AccessibilityPerformAction(action string) bool {
	if c.Disabled() {
		return false
	}
	if action == actionToggle {
		c.SetChecked(!c.Checked)
		return true
	}
	if action == actionFocus {
		if canvas := granio.CurrentApp().Driver().CanvasForObject(c); canvas != nil {
			canvas.Focus(c)
			return true
		}
	}
	return false
}

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (*List) AccessibilityLabel() string { return "" }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*List) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleList }

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (*Tree) AccessibilityLabel() string { return "" }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*Tree) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleTree }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*TreeTable) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleTable }

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (*Table) AccessibilityLabel() string { return "" }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*Table) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleTable }

func (n *treeNode) AccessibilityLabel() string {
	if accessible, ok := n.content.(granio.Accessible); ok {
		return accessible.AccessibilityLabel()
	}
	return n.uid
}
func (*treeNode) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleTreeItem }
func (n *treeNode) AccessibilityState() granio.AccessibleState {
	return granio.AccessibleState{Selected: n.tree.isSelected(n.uid), Expanded: n.isBranch && n.tree.IsBranchOpen(n.uid)}
}

func (n *treeNode) AccessibilityActions() []string {
	if n.isBranch {
		return []string{actionSelect, actionAddSelection, actionRemoveSelection, actionToggle}
	}
	return []string{actionSelect, actionAddSelection, actionRemoveSelection}
}

func (n *treeNode) AccessibilityPerformAction(action string) bool {
	if action == actionSelect {
		n.tree.SetSelection([]TreeNodeID{n.uid})
		return true
	}
	if action == actionAddSelection {
		n.tree.Select(n.uid)
		return true
	}
	if action == actionRemoveSelection {
		n.tree.Unselect(n.uid)
		return true
	}
	if action == actionToggle && n.isBranch {
		n.tree.ToggleBranch(n.uid)
		return true
	}
	return false
}

func (li *listItem) AccessibilityLabel() string {
	if accessible, ok := li.child.(granio.Accessible); ok {
		return accessible.AccessibilityLabel()
	}
	return ""
}
func (*listItem) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleListItem }
func (li *listItem) AccessibilityState() granio.AccessibleState {
	return granio.AccessibleState{Selected: li.selected}
}

func (*listItem) AccessibilityActions() []string {
	return []string{actionSelect, actionAddSelection, actionRemoveSelection}
}

func (li *listItem) AccessibilityPerformAction(action string) bool {
	if action != actionSelect && action != actionAddSelection && action != actionRemoveSelection {
		return false
	}
	if li.collection != nil {
		return li.collection.AccessibilitySelectIndex(li.index, action != actionRemoveSelection, action == actionAddSelection)
	}
	if action == actionSelect {
		li.Tapped(&granio.PointEvent{})
		return true
	}
	return false
}

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (*Slider) AccessibilityLabel() string { return "" }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*Slider) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleSlider }

// AccessibilityValue возвращает доступное для чтения текстовое значение.
func (s *Slider) AccessibilityValue() string { return strconv.FormatFloat(s.Value, 'g', -1, 64) }

// AccessibilityLabel возвращает подпись для программы экранного доступа.
func (*ProgressBar) AccessibilityLabel() string { return "" }

// AccessibilityRole сообщает тип элемента службе специальных возможностей.
func (*ProgressBar) AccessibilityRole() granio.AccessibleRole { return granio.AccessibleRoleProgress }

// AccessibilityValue возвращает доступное для чтения текстовое значение.
func (p *ProgressBar) AccessibilityValue() string { return strconv.FormatFloat(p.Value, 'g', -1, 64) }
