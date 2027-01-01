package api

import "testing"

func TestPluginCompatibleSemver(t *testing.T) {
	cases := []struct {
		constraint, current string
		want                bool
	}{
		{">=1.0.0", "1.46.0", true},
		{">=1.46.1", "1.46.0", false},
		{"=1.46.0", "v1.46.0", true},
		{"<1.46.0", "1.46.0", false},
		{"<1.47.0-beta.1", "1.47.0-beta.0", true},
		{">1.0.0-beta.1", "1.0.0", true},
		{">1.0.0", "1.0.0-beta.1", false},
		{">=abc", "1.46.0", false},
		{"*", "1.0.0", true},
		{">=1.0.0 <2.0.0", "1.47.2", true},
		{">=1.0.0 <1.40.0", "1.47.2", false},
		{"1.47.0", "1.47.2", true}, // 兼容旧写法：裸版本号表示最低版本
		{"1.48.0", "1.47.2", false},
		{"^1.40.0", "1.47.2", true},
		{"~1.40.0", "1.47.2", false},
		{">=1.0.0 || <0.5.0", "1.47.2", true},
		{">=abc", "1.47.2", false},
	}
	for _, c := range cases {
		got, reason := pluginCompatible(c.constraint, c.current)
		if got != c.want {
			t.Errorf("pluginCompatible(%q,%q)=%v reason=%q, want %v", c.constraint, c.current, got, reason, c.want)
		}
	}
	if compareVersions("1.47.0-beta.2", "1.47.0-beta.10") >= 0 {
		t.Fatal("预发布版本应按数字序比较")
	}
	if compareVersions("1.0.0+build.1", "1.0.0+build.2") != 0 {
		t.Fatal("build 元数据不应影响语义化版本比较")
	}
}
