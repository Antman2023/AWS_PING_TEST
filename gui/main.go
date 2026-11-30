package main

import (
	"context"
	"embed"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	app := &App{}
	if err := wails.Run(&options.App{
		Title:            "AWS Ping Test",
		Width:            1200,
		Height:           820,
		MinWidth:         720,
		MinHeight:        560,
		BackgroundColour: options.NewRGB(12, 18, 30),
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnShutdown:       func(context.Context) { app.Cancel() },
		Bind:             []interface{}{app},
	}); err != nil {
		log.Fatal(err)
	}
}
