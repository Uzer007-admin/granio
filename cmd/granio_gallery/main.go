// Галерея Granio проверяет оформление, ввод и виртуализированные компоненты
// теми же средствами, которые используются в приложениях.
package main

import (
	"errors"
	"flag"
	"fmt"
	"image/png"
	"os"
	"time"

	"github.com/Uzer007-admin/granio/v3"
	"github.com/Uzer007-admin/granio/v3/app"
	"github.com/Uzer007-admin/granio/v3/container"
	"github.com/Uzer007-admin/granio/v3/driver/desktop"
	"github.com/Uzer007-admin/granio/v3/theme"
	"github.com/Uzer007-admin/granio/v3/widget"
)

const (
	modernProfile = "modern"
)

const (
	largeScale         = 1.5
	extraLargeScale    = 2.25
	indexWidth         = 80
	nameWidth          = 310
	descriptionWidth   = 440
	galleryWidth       = 1060
	galleryHeight      = 760
	captureDelayMillis = 700
)

const (
	legacyProfile    = "legacy"
	materialsPage    = "materials"
	systemThemeLabel = "Системный"
)

func main() {
	fps := flag.Int("fps", 0, "частота кадров (0 — частота дисплея)")
	backdrop := flag.String("backdrop", "opaque", "материал окна: opaque, transparent, system-blur, mica, mica-alt, acrylic")
	smoke := flag.Bool("smoke", false, "снять кадр и штатно завершить работу")
	capturePath := flag.String("capture-path", "", "сохранить кадр PNG при проверке -smoke")
	appearanceReport := flag.String("appearance-report", "", "сохранить диагностику темы и оконного backend при -smoke")
	profile := flag.String("profile", modernProfile, "профиль оформления: legacy, modern, materials")
	textScaleFlag := flag.Float64("text-scale", 0, "независимый масштаб текста (0 — системный)")
	compact := flag.Bool("compact", false, "компактные отступы")
	fontPolicy := flag.String("font-policy", "bundled", "политика шрифтов: bundled, system")
	systemPalette := flag.Bool("system-palette", false, "использовать полную системную палитру при её доступности")
	sample := flag.String("sample", "", "открыть пример: widgets, data-grid, collections, typography, system, materials")
	references := flag.String("references-dir", "", "экспортировать воспроизводимые непрозрачные эталоны v1 и завершить работу")
	workspace := flag.Bool("workspace", false, "открыть демонстрационную рабочую область")
	renderer := flag.String("renderer", "", "режим отрисовки: auto, opengl, software")
	flag.Parse()
	if *sample != "" {
		found := false
		for _, item := range gallerySamples(nil) {
			if item.id == *sample {
				found = true
				break
			}
		}
		if !found {
			fmt.Fprintln(os.Stderr, "Неизвестный пример; допустимо: widgets, data-grid, collections, typography, system, materials")
			os.Exit(2)
		}
	}
	initialBackdrop, err := galleryBackdrop(*backdrop)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	id := "io.granio.visual-gallery"
	if *workspace && *smoke {
		id = ""
	}
	a := app.NewWithID(id)
	if err := configureGalleryRenderer(a, *renderer, *workspace && !*smoke); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if *workspace {
		if err := runWorkspace(a, *fps, *smoke, *capturePath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *references != "" {
		if err := exportGalleryReferences(a, *references); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *profile != legacyProfile && *profile != modernProfile && *profile != materialsPage {
		fmt.Fprintln(os.Stderr, "профиль должен быть legacy, modern или materials")
		os.Exit(2)
	}
	if *fontPolicy != "system" && *fontPolicy != "bundled" {
		fmt.Fprintln(os.Stderr, "политика шрифтов должна быть bundled или system")
		os.Exit(2)
	}
	var beforeLoop granio.SystemAppearance
	a.Lifecycle().SetOnStarted(func() { beforeLoop = galleryAppearance(a.Settings()) })
	w := a.NewWindow("Галерея компонентов Granio")
	if scalable, ok := w.(desktop.ScalableWindow); ok {
		if err := scalable.SetScalePolicy(desktop.ScaleExact); err != nil {
			panic(err)
		}
	}
	if driver, ok := a.Driver().(desktop.FrameRateDriver); ok {
		if err := driver.SetFrameRate(*fps); err != nil {
			panic(err)
		}
	}
	entry, status, controls, selectedProfile := galleryControls(a, w, *systemPalette, *textScaleFlag, *compact, *fontPolicy, *profile)
	rows := galleryRows()
	visuals := galleryWindowVisuals(w, initialBackdrop)
	tabs := container.NewAppTabs(container.NewTabItem("Элементы", container.NewBorder(controls, nil, nil, nil, rows)), container.NewTabItem("Материалы окна", visuals), container.NewTabItem("Каталог", galleryCatalogue(w, *sample)), container.NewTabItem("Коллекции", galleryCollections()), container.NewTabItem("Материалы содержимого", galleryInAppMaterials(w)))
	if *sample != "" {
		tabs.SelectIndex(2)
	} else if initialBackdrop != desktop.BackdropOpaque {
		tabs.SelectIndex(1)
	} else if selectedProfile == materialsPage {
		tabs.SelectIndex(4)
	}
	w.SetContent(tabs)
	w.Resize(granio.NewSize(galleryWidth, galleryHeight))
	if drop, ok := w.(desktop.DataDropWindow); ok {
		_ = drop.SetOnDataDropped([]string{granio.MIMETextURIList, granio.MIMETextHTML, granio.MIMETextPlain, granio.MIMEImagePNG}, func(_ granio.Position, data map[string][]byte) {
			for mime, value := range data {
				status.SetText(fmt.Sprintf("Получено %s: %d байт", mime, len(value)))
			}
		})
	}
	if !*smoke {
		w.ShowAndRun()
		return
	}
	err = runGalleryCapture(a, w, entry, *sample, *capturePath, *appearanceReport, &beforeLoop)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func galleryRows() *widget.Table {
	rows := widget.NewTable(func() (int, int) { return galleryRowCount, 3 }, func() granio.CanvasObject { return widget.NewLabel("") }, func(id widget.TableCellID, object granio.CanvasObject) {
		text := fmt.Sprintf("%d", id.Row+1)
		if id.Col == 1 {
			text = "Файл с длинным русским названием"
		}
		if id.Col == 2 {
			text = fmt.Sprintf("/данные/каталог_%05d/日本語.txt", id.Row)
		}
		object.(*widget.Label).SetText(text)
	})
	rows.SelectionMode = widget.SelectionMultiple
	rows.SetColumnWidth(0, indexWidth)
	rows.SetColumnWidth(1, nameWidth)
	rows.SetColumnWidth(2, descriptionWidth)
	return rows
}

func galleryControls(a granio.App, w granio.Window, systemPalette bool, textScaleFlag float64, compact bool, fontPolicy, profile string) (*widget.Entry, *widget.Label, *granio.Container, string) {
	options := theme.ModernOptions{FollowSystem: true, FollowSystemPalette: systemPalette, TextScale: float32(textScaleFlag)}
	if compact {
		options.Density = theme.DensityCompact
	}
	if fontPolicy == "system" {
		options.FontPolicy = theme.FontSystem
	}
	selectedProfile := profile
	apply := func() {
		if selectedProfile == legacyProfile {
			a.Settings().SetTheme(theme.DefaultTheme())
			return
		}
		if err := desktop.ApplyModernProfile(a, w, options); err != nil {
			panic(err)
		}
	}
	apply()
	entry := widget.NewMultiLineEntry()
	entry.SetText("Русский текст · English · 日本語 · 한글 · 😀\nПроверьте ввод, выделение, композицию и Undo.")
	entry.SetMinRowsVisible(3)
	password := widget.NewPasswordEntry()
	password.SetPlaceHolder("Пароль: текст скрыт от native surrounding text")
	status := widget.NewLabel("Готово")
	entry.OnChanged = func(text string) {
		status.SetText(fmt.Sprintf("Подтверждённый текст: %d символов", len([]rune(text))))
	}
	contrast := widget.NewCheck("Повышенная контрастность", func(value bool) { options.HighContrast = value; apply() })
	palette := widget.NewCheck("Палитра системы", func(value bool) { options.FollowSystemPalette = value; apply() })
	palette.SetChecked(options.FollowSystemPalette)
	density := widget.NewCheck("Компактные отступы", func(value bool) {
		options.Density = theme.DensityComfortable
		if value {
			options.Density = theme.DensityCompact
		}
		apply()
	})
	density.SetChecked(compact)
	textScale := widget.NewSelect([]string{systemThemeLabel, "100%", "150%", "200%", "225%"}, func(value string) {
		switch value {
		case systemThemeLabel:
			options.TextScale = 0
		case "100%":
			options.TextScale = 1
		case "150%":
			options.TextScale = largeScale
		case "200%":
			options.TextScale = 2
		case "225%":
			options.TextScale = extraLargeScale
		}
		apply()
	})
	if textScaleFlag == 0 {
		textScale.SetSelected(systemThemeLabel)
	}
	profiles := widget.NewSelect([]string{legacyProfile, modernProfile, materialsPage}, func(value string) { selectedProfile = value; apply() })
	profiles.SetSelected(selectedProfile)
	fonts := widget.NewCheck("Шрифт системы", func(value bool) {
		options.FontPolicy = theme.FontBundled
		if value {
			options.FontPolicy = theme.FontSystem
		}
		apply()
	})
	fonts.SetChecked(options.FontPolicy == theme.FontSystem)
	motion := widget.NewCheck("Анимации", func(value bool) { options.DisableMotion = !value; apply() })
	motion.SetChecked(true)
	readonly := widget.NewCheck("Только чтение", entry.SetReadOnly)
	form := widget.NewForm(widget.NewFormItem("Текст и IME", entry), widget.NewFormItem("Пароль", password))
	controls := container.NewVBox(form, container.NewHBox(profiles, contrast, density, widget.NewLabel("Размер текста"), textScale), container.NewHBox(fonts, motion, readonly, palette), gallerySystemAppearance(a.Settings()), status)
	return entry, status, controls, selectedProfile
}

func runGalleryCapture(a granio.App, w granio.Window, entry *widget.Entry, sample, capturePath, appearanceReport string, beforeLoop *granio.SystemAppearance) error {
	done := make(chan error, 1)
	timer := time.AfterFunc(captureDelayMillis*time.Millisecond, func() {
		granio.Do(func() {
			done <- saveGalleryCapture(a, w, entry, sample, capturePath, appearanceReport, *beforeLoop)
			w.Close()
			a.Quit()
		})
	})
	defer timer.Stop()
	w.ShowAndRun()
	select {
	case err := <-done:
		return err
	default:
		return errors.New("окно закрыто до получения кадра")
	}
}

func saveGalleryCapture(a granio.App, w granio.Window, entry *widget.Entry, sample, capturePath, appearanceReport string, beforeLoop granio.SystemAppearance) error {
	frame := w.Canvas().Capture()
	if frame == nil || frame.Bounds().Empty() {
		return errors.New("получен пустой кадр")
	}
	fmt.Printf("Кадр галереи: %v; символов: %d; таблица: %d×3; пример: %s\n", frame.Bounds(), len([]rune(entry.Text)), galleryRowCount, sample)
	if capturePath != "" {
		file, err := os.Create(capturePath)
		if err != nil {
			return err
		}
		if err := errors.Join(png.Encode(file, frame), file.Close()); err != nil {
			return err
		}
	}
	if appearanceReport != "" {
		return writeGalleryAppearanceReport(appearanceReport, beforeLoop, a.Settings(), w)
	}
	return nil
}
