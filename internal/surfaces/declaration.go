package surfaces

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// DeclaredSurface is one entry of ConnectorOps spec.surfaces: the explicit
// capability mark that lets cored open this kind of surface through the connector.
type DeclaredSurface struct {
	Kind         string   `yaml:"kind" json:"kind"`
	Adapter      string   `yaml:"adapter" json:"adapter"`
	Entry        string   `yaml:"entry" json:"entry"`
	Capabilities []string `yaml:"capabilities" json:"capabilities,omitempty"`
	Persistent   bool     `yaml:"persistent" json:"persistent,omitempty"`
	Targets      []string `yaml:"targets" json:"targets,omitempty"`
	Requires     []string `yaml:"requires" json:"requires,omitempty"`
	Description  string   `yaml:"description" json:"description,omitempty"`
}

// Declaration is the parsed surface capability declaration of a ConnectorOps.
type Declaration struct {
	Connector          string            `yaml:"-" json:"-"`
	TrustLevel         string            `yaml:"trustLevel" json:"trustLevel,omitempty"`
	Surfaces           []DeclaredSurface `yaml:"surfaces" json:"surfaces,omitempty"`
	ReverseHostEnabled bool              `yaml:"-" json:"reverseHostEnabled,omitempty"`
}

type declaredDoc struct {
	Spec struct {
		TrustLevel string `yaml:"trustLevel"`
		Surfaces   []struct {
			Kind         string   `yaml:"kind"`
			Adapter      string   `yaml:"adapter"`
			Entry        string   `yaml:"entry"`
			Capabilities []string `yaml:"capabilities"`
			Persistent   bool     `yaml:"persistent"`
			Targets      []string `yaml:"targets"`
			Requires     []string `yaml:"requires"`
			Description  string   `yaml:"description"`
		} `yaml:"surfaces"`
		ReverseHost struct {
			Enabled bool `yaml:"enabled"`
		} `yaml:"reverseHost"`
		Config map[string]any `yaml:"config"`
	} `yaml:"spec"`
}

// ParseDeclaration parses spec.surfaces / spec.reverseHost from a ConnectorOps
// document. Legacy config.terminalOp is accepted as a terminal/pty declaration
// so existing agent connectors remain usable during migration.
func ParseDeclaration(connector string, raw []byte) (Declaration, error) {
	var doc declaredDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return Declaration{}, fmt.Errorf("ConnectorOps %s 声明不可解析: %w", connector, err)
	}
	decl := Declaration{Connector: strings.TrimSpace(connector), TrustLevel: strings.TrimSpace(doc.Spec.TrustLevel)}
	if decl.TrustLevel == "" {
		decl.TrustLevel = "external"
	}
	switch decl.TrustLevel {
	case "trusted", "external":
	default:
		return Declaration{}, fmt.Errorf("ConnectorOps %s trustLevel=%q 不在 trusted|external", connector, decl.TrustLevel)
	}
	seen := map[string]bool{}
	for i, row := range doc.Spec.Surfaces {
		item := DeclaredSurface{
			Kind: strings.TrimSpace(row.Kind), Adapter: strings.TrimSpace(row.Adapter),
			Entry: strings.TrimSpace(row.Entry), Persistent: row.Persistent,
			Targets: append([]string(nil), row.Targets...), Requires: append([]string(nil), row.Requires...),
			Description: strings.TrimSpace(row.Description),
		}
		if !KindAllowed(item.Kind) {
			return Declaration{}, fmt.Errorf("ConnectorOps %s surfaces[%d] kind=%q 不在标准枚举", connector, i, item.Kind)
		}
		if item.Adapter == "" {
			return Declaration{}, fmt.Errorf("ConnectorOps %s surfaces[%d] 缺 adapter", connector, i)
		}
		if seen[item.Kind+"|"+item.Adapter] {
			return Declaration{}, fmt.Errorf("ConnectorOps %s surfaces[%d] 重复 %s/%s", connector, i, item.Kind, item.Adapter)
		}
		seen[item.Kind+"|"+item.Adapter] = true
		for _, cap := range row.Capabilities {
			if !CapabilityAllowed(cap) {
				return Declaration{}, fmt.Errorf("ConnectorOps %s surfaces[%d] capability=%q 不在标准枚举", connector, i, cap)
			}
		}
		for _, target := range item.Targets {
			switch target {
			case "loopback", "workdir", "declared":
			default:
				return Declaration{}, fmt.Errorf("ConnectorOps %s surfaces[%d] target=%q 不在 loopback|workdir|declared", connector, i, target)
			}
		}
		item.Capabilities = append([]string(nil), row.Capabilities...)
		if len(item.Capabilities) == 0 {
			item.Capabilities = DefaultCapabilities(item.Kind)
		}
		decl.Surfaces = append(decl.Surfaces, item)
	}
	decl.ReverseHostEnabled = doc.Spec.ReverseHost.Enabled
	if terminalOp, _ := doc.Spec.Config["terminalOp"].(string); strings.TrimSpace(terminalOp) != "" {
		if !seen[KindTerminal+"|pty"] {
			decl.Surfaces = append(decl.Surfaces, DeclaredSurface{
				Kind: KindTerminal, Adapter: "pty", Entry: strings.TrimSpace(terminalOp),
				Capabilities: DefaultCapabilities(KindTerminal), Persistent: true,
				Description: "legacy terminalOp",
			})
			seen[KindTerminal+"|pty"] = true
		}
	}
	return decl, nil
}

// Supports reports whether the declaration marks kind (and optional adapter)
// as supported. An empty adapter matches any declared adapter for the kind.
func (d Declaration) Supports(kind, adapter string) bool {
	kind, adapter = strings.TrimSpace(kind), strings.TrimSpace(adapter)
	for _, s := range d.Surfaces {
		if s.Kind != kind {
			continue
		}
		if adapter == "" || s.Adapter == adapter || s.Entry == adapter {
			return true
		}
	}
	return false
}

// Find returns the declared surface for kind/adapter. Empty adapter selects the
// first declaration of the kind.
func (d Declaration) Find(kind, adapter string) (DeclaredSurface, bool) {
	kind, adapter = strings.TrimSpace(kind), strings.TrimSpace(adapter)
	for _, s := range d.Surfaces {
		if s.Kind != kind {
			continue
		}
		if adapter == "" || s.Adapter == adapter || s.Entry == adapter {
			return s, true
		}
	}
	return DeclaredSurface{}, false
}

// LoadDeclarationFile loads a raw ConnectorOps YAML file. It exists for tests
// and for tooling; runtime lookups read repository objects instead.
func LoadDeclarationFile(connector, path string) (Declaration, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Declaration{}, err
	}
	if connector == "" {
		connector = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return ParseDeclaration(connector, raw)
}
