// Package granio определяет основные интерфейсы и компоненты приложений Granio.
// These can all be created, manipulated and tested without rendering (for speed).
// Your main package should use the app package to create an application with
// a default driver that will render your UI.
//
// A simple application may look like this:
//
//	package main
//
//	import "github.com/Uzer007-admin/granio/v3/app"
//	import "github.com/Uzer007-admin/granio/v3/container"
//	import "github.com/Uzer007-admin/granio/v3/widget"
//
//	func main() {
//		a := app.New()
//		w := a.NewWindow("Hello")
//
//		hello := widget.NewLabel("Hello Fyne!")
//		w.SetContent(container.NewVBox(
//			hello,
//			widget.NewButton("Hi!", func() {
//				hello.SetText("Welcome :)")
//			}),
//		))
//
//		w.ShowAndRun()
//	}
package granio // import "github.com/Uzer007-admin/granio/v3"
