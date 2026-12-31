package agenteval

import (
	"os"
	"testing"
)

const testBaselinePath = "../../../docs/eval/golden-baseline.json"

// TestGoldenEvalBaseline 在 CI 中以确定性假模型运行完整黄金集，并与仓库基线比较。
func TestGoldenEvalBaseline(t *testing.T) {
	if testing.Short() {
		t.Skip("skip golden eval in short mode")
	}
	sum, err := Run(Options{})
	if err != nil {
		t.Fatalf("golden eval run failed: %v", err)
	}
	for _, c := range sum.Cases {
		if !c.Passed {
			t.Logf("case %s failed: %s (status=%s rounds=%d tools=%d/%d)", c.ID, c.Reason, c.Status, c.Rounds, c.ToolSuccess, c.ToolCalls)
		}
	}
	if os.Getenv("UPDATE_GOLDEN_BASELINE") == "1" {
		if err := WriteBaseline(testBaselinePath, sum); err != nil {
			t.Fatalf("write baseline: %v", err)
		}
		t.Logf("baseline updated at %s (pass_rate=%.2f tool_success_rate=%.2f avg_rounds=%.2f)", testBaselinePath, sum.PassRate, sum.ToolSuccessRate, sum.AvgRounds)
		return
	}
	base, err := ReadBaseline(testBaselinePath)
	if err != nil {
		t.Fatalf("read baseline %s: %v（可运行 UPDATE_GOLDEN_BASELINE=1 go test ./internal/agenteval 重新生成）", testBaselinePath, err)
	}
	if diffs := CompareBaseline(sum, base); len(diffs) > 0 {
		t.Fatalf("golden eval regression:\n- %v\nregenerate baseline with UPDATE_GOLDEN_BASELINE=1 if intentional", diffs)
	}
	if sum.Passed != sum.Total || sum.Total != 13 {
		t.Fatalf("expected all 13 deterministic golden cases to pass, got %d/%d: %v", sum.Passed, sum.Total, sum.FailureReasons)
	}
}

func TestRunRealRequiresConfig(t *testing.T) {
	if _, err := Run(Options{Real: true}); err == nil {
		t.Fatal("real mode without base-url/model must fail clearly")
	}
}
