// Package packs holds the description of every app Croft knows.
package packs

import "embed"

// FS holds one folder per app, each with a pack.yaml, and the usenet services
// and scrapers that Croft knows.
//
//go:embed */pack.yaml usenet.yaml scrapers.yaml
var FS embed.FS
