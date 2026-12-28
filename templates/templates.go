// Package templates embeds the files tuskfish copies into other projects and
// the images it builds. None of them is an instruction for this repository.
package templates

import "embed"

// Files holds docker/ (image contexts), project/ (files for `tuskfish init`),
// plugin/ (the conversation skills) and prompts/ (texts shared by requests).
//
//go:embed docker project plugin prompts
var Files embed.FS
