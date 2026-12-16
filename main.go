//go:debug tlsrsakex=1
//go:debug tls3des=1
package main

import (
	"embed"
	"log"
	"os"
	"runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

//go:embed build/appicon.png
var icon []byte

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// WebKitGTK pinta con la GPU (DMABUF); desactivarlo manda todo el pintado a la CPU y las animaciones
	// bajan de 60 a ~25 fps. Solo se desactiva en X11, donde con NVIDIA puede dejar la ventana en blanco;
	// en Wayland no hace falta. Si ya definiste la variable ("0" = GPU, "1" = CPU), se respeta tu valor.
	if runtime.GOOS == "linux" && os.Getenv("WEBKIT_DISABLE_DMABUF_RENDERER") == "" {
		onX11 := os.Getenv("GDK_BACKEND") == "x11" || os.Getenv("WAYLAND_DISPLAY") == ""
		if onX11 {
			os.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1")
		}
	}

	app, err := NewApp()
	if err != nil {
		log.Fatal(err)
	}

	err = wails.Run(&options.App{
		Title:     "Plutón SQL",
		Width:     1280,
		Height:    800,
		MinWidth:  900,
		MinHeight: 600,
		// En Linux (sobre todo en compositores de mosaico como niri) la ventana puede no traer
		// barra de título ni botón de cerrar, así que la app dibuja la suya (TitleBar.svelte).
		Frameless: runtime.GOOS == "linux",
		// En Linux, con 0 Wails fija el máximo al tamaño del monitor donde arrancó
		// y la ventana no crece al moverla a otro más grande.
		MaxWidth:         16384,
		MaxHeight:        16384,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 8, G: 7, B: 15, A: 1},
		// ProgramName es el app_id en Wayland: debe coincidir con el .desktop (pluton-sql.desktop) para que
		// el lanzador y la barra de tareas muestren el icono y agrupen la ventana.
		Linux:         &linux.Options{Icon: icon, ProgramName: "pluton-sql"},
		OnStartup:     app.startup,
		OnShutdown:    app.shutdown,
		OnBeforeClose: app.beforeClose,
		Bind: []interface{}{
			app.Connections,
			app.Workspaces,
			app.Schema,
			app.Query,
			app.Data,
			app.Structure,
			app.SchemaEdit,
			app.History,
			app.Saved,
			app.Export,
			app.Import,
			app.Script,
			app.Dialogs,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
