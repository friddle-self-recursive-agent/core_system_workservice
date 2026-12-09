// yaml.go —— render 包内部 yaml 解析小面（gopkg.in/yaml.v3 → map 词形）。
package render

import (
	"bytes"
	"fmt"

	"gopkg.in/yaml.v3"
)

func unmarshalYAML(content []byte) (map[string]any, error) {
	var doc map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(content))
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("render: yaml 解析失败: %w", err)
	}
	return doc, nil
}
