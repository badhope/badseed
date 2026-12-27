package main

import (
	"context"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	sdk "badseed.local/sdk/badseed"
)

func isCharDevice(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// runTUI 启动全屏交互式终端工作台（Codex 风格：流式任务、工具步骤、审批、斜杠命令、会话恢复）。
func runTUI(ctx context.Context, c *sdk.Client, o tuiOptions) error {
	if !isCharDevice(os.Stdin) || !isCharDevice(os.Stdout) {
		return usageErr("tui 需要在交互式终端中运行（非交互环境请改用 run / watch）")
	}
	_ = ctx
	m := newTUIModel(c, o)
	p := tea.NewProgram(m, tea.WithAltScreen())
	m.program = p
	_, err := p.Run()
	return err
}
