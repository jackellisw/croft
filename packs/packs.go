// Package packs holds the description of every app Croft knows.
package packs

import "embed"

// FS holds one folder per app, each with a pack.yaml.
//
//go:embed */pack.yaml
var FS embed.FS
