package version

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestSemanticVersion(t *testing.T) {
	re := regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	if !re.MatchString(Version) {
		t.Fatalf("版本号必须是严格语义化版本 MAJOR.MINOR.PATCH：%q", Version)
	}
}

func TestWebPackageVersionMatchesServer(t *testing.T) {
	raw, err := os.ReadFile("../../../web/package.json")
	if err != nil {
		t.Skipf("读取前端 package.json 失败：%v", err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatalf("解析 package.json 失败：%v", err)
	}
	if pkg.Version != Version {
		t.Fatalf("前端 package.json 版本 %q 与服务端 %q 不一致", pkg.Version, Version)
	}
}
