package schemelib

// SpecDocument reads the spec section only. Use a typed spec for interpretation,
// and an open map for edits that must preserve unknown extension fields.
type SpecDocument[T any] struct {
	Spec T `json:"spec" yaml:"spec"`
}
