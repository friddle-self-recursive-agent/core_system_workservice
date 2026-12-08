// default_connectors_test.go —— issue #346：新装一套环境默认注册第三方 connectops-ldap。
package setup

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type fakeSecretWriter struct {
	mu   sync.Mutex
	data map[string]string
}

func (f *fakeSecretWriter) Set(name, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.data == nil {
		f.data = map[string]string{}
	}
	f.data[name] = value
	return nil
}

type recordingApplier struct {
	mu   sync.Mutex
	objs []*repository.Object
}

func (r *recordingApplier) Apply(_ context.Context, o *repository.Object, _ apply.Options) (*apply.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.objs = append(r.objs, o)
	return &apply.Result{}, nil
}

// 验收 1：新装环境 Apply 完成后，connectops-ldap 默认落库为 ConnectorOps 在册可用。
func TestApplySeedsDefaultThirdPartyLDAPConnector346(t *testing.T) {
	root := t.TempDir()
	sec := &fakeSecretWriter{}
	ap := &recordingApplier{}
	svc := New(filepath.Join(root, "setup.json"), filepath.Join(root, "scheme.yaml"), sec, ap)

	st, err := svc.Apply(
		context.Background(),
		ProviderCfg{BaseURL: "https://api.example.com/v1", APIKey: "sk-test-1234", Model: "gpt-test"},
		"团队内部", "小团队",
		[]Component{{Name: "cored", Image: SelfImageRepo + ":latest", Ports: []int{36711}}},
		RollbackPolicyAuto,
	)
	if err != nil {
		t.Fatalf("Apply 应成功: %v", err)
	}
	if len(st.DefaultConnectors) == 0 || st.DefaultConnectors[0] != "connectops-ldap" {
		t.Fatalf("State.DefaultConnectors 应含 connectops-ldap: %+v", st.DefaultConnectors)
	}
	var ldapObj *repository.Object
	for _, o := range ap.objs {
		if o != nil && o.Kind == "ConnectorOps" && o.Name == "connectops-ldap" {
			ldapObj = o
			break
		}
	}
	if ldapObj == nil {
		t.Fatalf("Apply 应默认落库 ConnectorOps/connectops-ldap，实际落库对象数=%d", len(ap.objs))
	}
	body := string(ldapObj.Content)
	for _, want := range []string{
		"source: third-party",
		"binary: /usr/local/bin/ldap-cli",
		"user-auth",
		"stand-user-system",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("connectops-ldap 声明对象缺 %q:\n%s", want, body)
		}
	}
}
