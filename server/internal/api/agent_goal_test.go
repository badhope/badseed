package api

import "testing"

func TestParseGoalEval(t *testing.T) {
	cases := []struct {
		raw      string
		wantMet  bool
		wantGaps string
	}{
		{`{"met":true,"gaps":""}`, true, ""},
		{"好的：\n```json\n{\"met\":false,\"gaps\":\"还缺少运行测试的证据\"}\n```", false, "还缺少运行测试的证据"},
		{`{"met": false, "gaps": "没创建文件"}`, false, "没创建文件"},
		{`not json but says "met":false somewhere`, false, `not json but says "met":false somewhere`},
		{`模型输出的奇怪内容`, true, ""},
	}
	for _, c := range cases {
		met, gaps := parseGoalEval(c.raw)
		if met != c.wantMet || gaps != c.wantGaps {
			t.Fatalf("parseGoalEval(%q) = (%v,%q), want (%v,%q)", c.raw, met, gaps, c.wantMet, c.wantGaps)
		}
	}
}

func TestCleanSitePath(t *testing.T) {
	ok := map[string]string{"": ".", ".": ".", "/": ".", "site": "site", "dist/app": "dist/app", "./site": "site"}
	for in, want := range ok {
		got, err := cleanSitePath(in)
		if err != nil || got != want {
			t.Fatalf("cleanSitePath(%q) = (%q,%v), want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"../etc", "a/../../b", "/abs", ".badseed/x"} {
		if _, err := cleanSitePath(in); err == nil {
			t.Fatalf("cleanSitePath(%q) should fail", in)
		}
	}
}
