// Package schemedef embeds the builtin declarations that supplement a stored
// root Scheme. These files are also inputs to cmd/schemegen.
package schemedef

import _ "embed"

//go:embed session.yaml
var Session string

//go:embed lifecycle.yaml
var Lifecycle string
