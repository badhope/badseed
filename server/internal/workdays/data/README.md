# 中国法定节假日数据

- 来源：[NateScarlet/holiday-cn](https://github.com/NateScarlet/holiday-cn)（MIT，见 `LICENSE.holiday-cn`）。
- 同步版本：`v0.0.0-20261011060733-62a7973b9148`（模块时间 2026-10-11）。
- 文件：`2025.json`、`2026.json` 为国务院办公厅年度节假日安排；周末调休上班日以 `isOffDay: false` 标记。
- 用途：`internal/workdays` 在进程内读取并嵌入，不联网更新；未覆盖年份回退到周一至周五。
