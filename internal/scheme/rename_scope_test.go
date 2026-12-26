package scheme

import "testing"

func TestRenameRuntimeSystemUpdatesDynamicBindings(t *testing.T) {
	s := &Scheme{}
	s.RegisterStorageSystem("old-service")
	if _, err := s.BindScopeSystem(ScopeDecl{Name: "old-service", System: "old-service"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BindScopeSystem(ScopeDecl{Name: "child", Parent: "old-service", System: "old-service"}); err != nil {
		t.Fatal(err)
	}
	s.RenameRuntimeSystem("old-service", "new-service")
	if owner, ok := s.ScopeSystem("old-service"); ok || owner != "" {
		t.Fatalf("old binding remains: %q %v", owner, ok)
	}
	if owner, ok := s.ScopeSystem("new-service"); !ok || owner != "new-service" {
		t.Fatalf("new binding absent: %q %v", owner, ok)
	}
	if child, ok := s.LookupScope("child"); !ok || child.Parent != "new-service" || child.System != "new-service" {
		t.Fatalf("child binding stale: %+v %v", child, ok)
	}
}

func TestRenameBlocksRootSchemeDeclaration(t *testing.T) {
	s := &Scheme{Spec: SpecBody{Scopes: []ScopeDecl{{Name: "child", Parent: "old-service"}}}}
	if blockers := s.RenameDeclarationBlockers("old-service", "new-service"); len(blockers) != 1 {
		t.Fatalf("root declaration parent should block rename: %v", blockers)
	}
	s.RenameRuntimeSystem("old-service", "new-service")
	if s.Spec.Scopes[0].Parent != "old-service" {
		t.Fatal("runtime rename mutated root Scheme declaration")
	}
}
