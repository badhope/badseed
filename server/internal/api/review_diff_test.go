package api

import "testing"

func TestSplitGitDiffByFileWithSpacesAndRename(t *testing.T) {
	full := "diff --git \"a/docs/说明 文档.md\" \"b/docs/说明 文档.md\"\nnew file mode 100644\n--- /dev/null\n+++ \"b/docs/说明 文档.md\"\n@@ -0,0 +1,2 @@\n+# 标题\n+正文\n" +
		"diff --git a/old.go b/new.go\nsimilarity index 100%\nrename from old.go\nrename to new.go\n" +
		"diff --git a/README.md b/README.md\ndeleted file mode 100644\n--- a/README.md\n+++ /dev/null\n@@ -1 +0,0 @@\n-old\n"
	files := splitGitDiffByFile(full)
	if len(files) != 3 {
		t.Fatalf("应拆出 3 个文件，实际 %d: %+v", len(files), files)
	}
	if files[0].Path != "docs/说明 文档.md" || files[0].Status != "added" {
		t.Fatalf("带空格路径新增文件解析错误: %+v", files[0])
	}
	if files[1].Path != "new.go" || files[1].Status != "renamed" {
		t.Fatalf("重命名解析错误: %+v", files[1])
	}
	if files[2].Path != "README.md" || files[2].Status != "deleted" {
		t.Fatalf("删除文件解析错误: %+v", files[2])
	}
	added, add, del := parseUnifiedAddedLines(files[0].Diff)
	if add != 2 || del != 0 || len(added) != 2 || added[0].no != 1 || added[1].no != 2 || added[1].text != "正文" {
		t.Fatalf("新增行解析错误: added=%+v add=%d del=%d", added, add, del)
	}
}

func TestParseUnifiedAddedLinesTaskDiff(t *testing.T) {
	// 任务快照 diff（workspace.formatTaskDiff）不带 diff --git 头，也必须能正确解析行号。
	diff := "--- a/main.go\n+++ b/main.go\n@@ -10,2 +10,3 @@\n context\n-old\n+new\n+extra\n"
	added, add, del := parseUnifiedAddedLines(diff)
	if add != 2 || del != 1 || len(added) != 2 {
		t.Fatalf("统计错误: added=%+v add=%d del=%d", added, add, del)
	}
	if added[0].no != 11 || added[0].text != "new" || added[1].no != 12 || added[1].text != "extra" {
		t.Fatalf("行号/内容错误: %+v", added)
	}
}
