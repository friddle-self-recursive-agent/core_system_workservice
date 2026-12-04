package apply

import (
	"strings"
	"testing"
)

const probeDoc = `---
apiVersion: core/v1
kind: ConnectorOps
metadata:
  name: require-probe
  scope: global
spec:
  workservice: chrome-driverless
  mode: cli
  requires:
    - {type: cli, name: docker.io, version: ">=24", scope: host}
    - {type: connectOps, name: chrome-driverless, level: must}
---
# 探针
`

func TestSpecOfRaw_Frontmatter(t *testing.T) {
	spec := specOfRaw([]byte(probeDoc))
	if spec == nil {
		t.Fatal("frontmatter 形态的 spec 解析为空——requires 闸门会静默失效")
	}
	if _, ok := spec["requires"]; !ok {
		t.Fatalf("spec 里没有 requires: %+v", spec)
	}
}

func TestRequiresGate_RejectsBareConnectOpsName(t *testing.T) {
	err := admitRequires(specOfRaw([]byte(probeDoc)))
	if err == nil {
		t.Fatal("connectOps 裸名 + 缺 docker 应被拒")
	}
	if !strings.Contains(err.Error(), "github. 前缀") {
		t.Fatalf("应报 github. 前缀，got %v", err)
	}
}

func TestRequiresGate_AllowsDocWithoutRequires(t *testing.T) {
	doc := `---
apiVersion: core/v1
kind: ConnectorOps
metadata: {name: x, scope: global}
spec: {workservice: demo, mode: http}
---
`
	if err := admitRequires(specOfRaw([]byte(doc))); err != nil {
		t.Fatalf("无 requires 不该被拦，got %v", err)
	}
}
