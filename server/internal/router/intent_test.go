package router

import "testing"

func TestParseIntentHighPrecision(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		opt       IntentOptions
		primary   string
		task      Task
		needWeb   bool
		needFiles bool
		autoWeb   bool
		autoFiles bool
		ambiguous bool
		query     string
	}{
		{name: "slash web", text: "/web 今天深圳天气", primary: "search", task: Fast, needWeb: true, autoWeb: false, query: "今天深圳天气"},
		{name: "slash kb", text: "/kb 我的简历里写了什么", primary: "kb", task: Fast, needFiles: true, autoFiles: false, query: "我的简历里写了什么"},
		{name: "slash code bug", text: "/code 修一下登录接口报错", primary: "code", task: Smart, query: "修一下登录接口报错"},
		{name: "slash think", text: "/think 为什么这个方案更好", primary: "analyze", task: Smart, query: "为什么这个方案更好"},
		{name: "auto web weather", text: "帮我查一下今天深圳天气", primary: "search", task: Fast, needWeb: true, autoWeb: true, query: "今天深圳天气"},
		{name: "auto web latest", text: "最新的新能源汽车销量排行", primary: "search", task: Fast, needWeb: true, autoWeb: true},
		{name: "auto web url", text: "https://example.com 这个页面讲了什么", primary: "search", task: Fast, needWeb: true, autoWeb: true},
		{name: "no false web on mood", text: "今天心情不好，陪我聊聊", primary: "chat", task: Fast, needWeb: false, autoWeb: false},
		{name: "kb my paper", text: "我的论文里关于实验方法写了什么", primary: "kb", task: Fast, needFiles: true, autoFiles: true},
		{name: "kb after upload", text: "之前上传的合同里违约责任怎么写的", primary: "kb", task: Fast, needFiles: true, autoFiles: true},
		{name: "kb beats search verb", text: "帮我查一下我的资料里报销标准", primary: "kb", task: Fast, needFiles: true, autoFiles: true, needWeb: false},
		{name: "code python script", text: "写一个 Python 脚本读取 CSV 并去重", primary: "code", task: Smart},
		{name: "write weekly report", text: "帮我写一篇周报，总结本周工作", primary: "write", task: Smart},
		{name: "translate", text: "把这句话翻译成英文：我们明天见面", primary: "translate", task: Smart},
		{name: "analyze compare", text: "对比一下 Redis 和 Memcached 的优缺点", primary: "analyze", task: Smart},
		{name: "reminder", text: "10 分钟后提醒我关火", primary: "reminder", task: Fast},
		{name: "image attachment", text: "这张图里写了什么", opt: IntentOptions{HasImages: true}, primary: "vision", task: Vision},
		{name: "file attachment", text: "帮我总结这份文档", opt: IntentOptions{HasFiles: true}, primary: "kb", task: Smart, needFiles: true, autoFiles: true},
		{name: "ambiguous", text: "帮我弄一下", primary: "clarify", task: Fast, ambiguous: true},
		{name: "pronoun ambiguous", text: "这个怎么处理一下", primary: "clarify", task: Fast, ambiguous: true},
		{name: "web explicit off", text: "帮我查一下今天天气", opt: IntentOptions{WebExplicit: true, WebOn: false}, primary: "search", task: Fast, needWeb: false, autoWeb: false},
		{name: "kb explicit off", text: "我的资料里写了什么", opt: IntentOptions{FilesExplicit: true, FilesOn: false}, primary: "kb", task: Fast, needFiles: false, autoFiles: false},
		{name: "slash overrides web off", text: "/web 今天天气", opt: IntentOptions{WebExplicit: true, WebOn: false}, primary: "search", task: Fast, needWeb: true},
		{name: "force code", text: "解释一下这段逻辑", opt: IntentOptions{Force: "code"}, primary: "code", task: Smart},
		{name: "long text smart", text: string(make([]rune, 260)), primary: "chat", task: Smart},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseIntent(c.text, c.opt)
			if c.primary != "" && got.Primary != c.primary {
				t.Fatalf("primary=%q want %q (got=%+v)", got.Primary, c.primary, got)
			}
			if c.task != "" && got.Task != c.task {
				t.Fatalf("task=%q want %q (primary=%q)", got.Task, c.task, got.Primary)
			}
			if g, want := got.NeedWeb, c.needWeb; g != want {
				t.Fatalf("NeedWeb=%v want %v", g, want)
			}
			if g, want := got.NeedFiles, c.needFiles; g != want {
				t.Fatalf("NeedFiles=%v want %v", g, want)
			}
			if g, want := got.AutoWeb, c.autoWeb; g != want {
				t.Fatalf("AutoWeb=%v want %v", g, want)
			}
			if g, want := got.AutoFiles, c.autoFiles; g != want {
				t.Fatalf("AutoFiles=%v want %v", g, want)
			}
			if g, want := got.Ambiguous, c.ambiguous; g != want {
				t.Fatalf("Ambiguous=%v want %v", g, want)
			}
			if c.query != "" && got.Query != c.query {
				t.Fatalf("query=%q want %q", got.Query, c.query)
			}
		})
	}
}
