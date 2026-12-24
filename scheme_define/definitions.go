// Package schemedef embeds the builtin declarations that supplement a stored
// root Scheme. These files are also inputs to cmd/schemegen.
package schemedef

import (
	"bytes"
	_ "embed"
	"gopkg.in/yaml.v3"
)

//go:embed session.yaml
var Session string

//go:embed lifecycle.yaml
var Lifecycle string

//go:embed overlays.yaml
var overlays []byte

type Fields map[string]map[string]any
type Overlays struct {
	Documents     Fields
	Lifecycle     Fields
	Compatibility Fields
}

func LoadOverlays() (Overlays, error) {
	var o Overlays
	dec := yaml.NewDecoder(bytes.NewReader(overlays))
	dec.KnownFields(true)
	err := dec.Decode(&o)
	return o, err
}
