package contextidx

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// Existing design references may be pinned by a running plan. A mount only
// projects ownership for browsing and indexing. Never rewrite the object key.
const DesignGroupMountsEnv = "CORED_DESIGN_GROUP_MOUNTS"

var groupName = regexp.MustCompile("^[a-z0-9][a-z0-9_.-]{0,111}$")

func ValidateDesignGroupMounts() error {
	seen := map[string]bool{}
	for _, line := range strings.Fields(os.Getenv(DesignGroupMountsEnv)) {
		dir, group, ok := strings.Cut(line, "=")
		parts := strings.Split(dir, "/")
		if !ok || len(parts) < 5 || parts[1] != "systems" || parts[3] != "docs" ||
			!fs.ValidPath(dir) || strings.Contains(dir, "\\") || !groupName.MatchString(group) || seen[dir] {
			return fmt.Errorf("%s 需要唯一的 仓库/systems/原归属/docs/子目录=系统组", DesignGroupMountsEnv)
		}
		seen[dir] = true
	}
	return nil
}

// Only an exact repository and directory boundary may match. An independently
// declared service in a descendant document retains its own ownership.
func DescribeRepoDesignDoc(repo, path string, body []byte) DesignDescription {
	d := DescribeDesignDoc(path, body)
	if d.System == "" || repo == "" || !strings.HasPrefix(path, "systems/"+d.System+"/docs/") {
		return d
	}
	longest := 0
	for _, line := range strings.Fields(os.Getenv(DesignGroupMountsEnv)) {
		dir, group, ok := strings.Cut(line, "=")
		if ok && len(dir) > longest && strings.HasPrefix(repo+"/"+path, dir+"/") {
			d.StorageSystem, d.SystemGroup = d.System, group
			longest = len(dir)
		}
	}
	if d.StorageSystem != "" {
		d.System = ""
	}
	return d
}
