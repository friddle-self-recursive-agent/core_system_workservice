package schemelib

import (
	"bytes"
	"encoding/json"

	"gopkg.in/yaml.v3"
)

// ProviderRemoteRefs accepts the original single-machine mapping and the
// ordered list emitted by inventory imports. A singleton uses the original shape.
type ProviderRemoteRefs []ProviderSpecRemote

func (r *ProviderRemoteRefs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		var one ProviderSpecRemote
		if err := n.Decode(&one); err != nil {
			return err
		}
		*r = ProviderRemoteRefs{one}
		return nil
	}
	return n.Decode((*[]ProviderSpecRemote)(r))
}
func (r ProviderRemoteRefs) MarshalYAML() (any, error) {
	if len(r) == 1 {
		return r[0], nil
	}
	return []ProviderSpecRemote(r), nil
}
func (r *ProviderRemoteRefs) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		var one ProviderSpecRemote
		if err := json.Unmarshal(data, &one); err != nil {
			return err
		}
		*r = ProviderRemoteRefs{one}
		return nil
	}
	return json.Unmarshal(data, (*[]ProviderSpecRemote)(r))
}
func (r ProviderRemoteRefs) MarshalJSON() ([]byte, error) {
	v, _ := r.MarshalYAML()
	return json.Marshal(v)
}
