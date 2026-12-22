//go:build !embed_webui

package webui

import (
	"embed"
	"io/fs"
)

//go:embed fallback/*
var fallbackFS embed.FS

func FS() fs.FS {
	sub, err := fs.Sub(fallbackFS, "fallback")
	if err != nil {
		return fallbackFS
	}
	return sub
}

func IsEmbedded() bool {
	return false
}
