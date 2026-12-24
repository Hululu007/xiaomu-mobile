package main

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

// Share the transparent 192px mark with both system launch screens.
//
//go:embed resources/launch.png
var logoPNG []byte

var (
	logoOnce sync.Once
	logoSrc  ui.ImageSource
)

// logoImage decodes the embedded logo once; nil if decoding fails
// (the header then shows the wordmark alone).
func logoImage() ui.ImageSource {
	logoOnce.Do(func() {
		if src, err := ui.DecodeImage(logoPNG); err == nil {
			logoSrc = src
		}
	})
	return logoSrc
}
