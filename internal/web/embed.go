package web

import "embed"

// Assets contains the embedded HTML templates and static Web UI assets.
//
//go:embed templates/*.html static/*
var assets embed.FS
