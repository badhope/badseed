package shquote

import (
	"os/exec"
	"strings"
	"testing"
)

func TestQuoteRoundTrip(t *testing.T) {
	cases := []string{"plain", "a b", "it's", "line1\nline2", "$HOME `id` \"x\"", "中文路径", ""}
	for _, s := range cases {
		q := Quote(s)
		out, err := exec.Command("sh", "-c", "printf '%s' "+q).Output()
		if err != nil {
			t.Fatalf("sh 执行转义结果失败 (%q -> %q): %v", s, q, err)
		}
		if string(out) != s {
			t.Fatalf("Quote(%q) = %q，shell 展开得到 %q", s, q, string(out))
		}
	}
	if got := Join("git", "commit", "-m", "a b"); !strings.Contains(got, "commit") || !strings.Contains(got, `'a b'`) {
		t.Fatalf("Join 结果异常: %q", got)
	}
}
