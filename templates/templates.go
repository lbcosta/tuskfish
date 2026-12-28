// Package templates embeds the files tuskfish copies into other projects and
// the images it builds. None of them is an instruction for this repository.
package templates

import "embed"

// Files holds docker/ (image contexts) and project/ (files for `tuskfish init`).
//
//go:embed docker project
var Files embed.FS
